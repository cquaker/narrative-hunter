// server 包路由测试文件
// 测试 HTTP 路由处理器的功能和边界情况
package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"narrative-hunter/internal/database"
	"narrative-hunter/internal/fetcher"
)

// TestHandler 测试欢迎页面处理器
// 验证 HelloWorldHandler 能够返回正确的 JSON 响应
func TestHandler(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(http.HandlerFunc(s.HelloWorldHandler))
	defer server.Close()
	resp, err := http.Get(server.URL)
	if err != nil {
		t.Fatalf("error making request to server. Err: %v", err)
	}
	defer resp.Body.Close()

	// 断言检查
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status OK; got %v", resp.Status)
	}
	expected := "{\"message\":\"Hello World\"}"
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("error reading response body. Err: %v", err)
	}
	if expected != string(body) {
		t.Errorf("expected response body to be %v; got %v", expected, string(body))
	}
}

// roundTripFunc 模拟 HTTP RoundTripper 的函数类型
// 用于在测试中模拟 HTTP 请求和响应
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip 实现 RoundTripper 接口
func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestHotTokensHandler(t *testing.T) {
	expected := `{"data":[{"token_id":"ham-eth"},{"tokenId":"fox","chain":"solana"}]}`
	db := &stubDB{}
	s := &Server{
		db: db,
		fetcher: fetcher.NewClient(&http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet {
					t.Fatalf("expected method GET; got %s", req.Method)
				}
				if req.URL.Host != "mayeas023.com" {
					t.Fatalf("unexpected host: %s", req.URL.Host)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(expected)),
					Header:     make(http.Header),
				}, nil
			}),
		}),
	}

	req := httptest.NewRequest(http.MethodGet, "/token/hot", nil)
	rr := httptest.NewRecorder()

	s.hotTokensHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	if body := rr.Body.String(); body != expected {
		t.Fatalf("expected body %s, got %s", expected, body)
	}

	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %s", ct)
	}

	expectedTokens := []database.TokenIdentity{
		{TokenID: "ham", Chain: "eth"},
		{TokenID: "fox", Chain: "solana"},
	}

	if !reflect.DeepEqual(db.tokens, expectedTokens) {
		t.Fatalf("expected tokens %+v, got %+v", expectedTokens, db.tokens)
	}
}

func TestHotTokensHandlerStoreError(t *testing.T) {
	expected := `{"data":[{"token_id":"ham-eth"}]}`
	db := &stubDB{storeTokensErr: errors.New("write fail")}
	s := &Server{
		db: db,
		fetcher: fetcher.NewClient(&http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(expected)),
					Header:     make(http.Header),
				}, nil
			}),
		}),
	}

	req := httptest.NewRequest(http.MethodGet, "/token/hot", nil)
	rr := httptest.NewRecorder()

	s.hotTokensHandler(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", rr.Code)
	}
}

func TestTokenSummaryHandler_UsesCache(t *testing.T) {
	cached := &database.TokenSummaryPayload{
		Status:     0,
		Msg:        "ok",
		Headline:   "cached",
		Summary:    "cached summary",
		RawPayload: []byte(`{"code":0,"msg":"ok","data":{"narrative":"cached summary","source":"cached"}}`),
	}
	db := &stubDB{
		summary:      cached,
		summaryFound: true,
	}
	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			t.Fatalf("unexpected upstream request")
			return nil, nil
		}),
	})

	s := &Server{
		db:      db,
		fetcher: client,
	}

	req := newTokenRequest("foo-eth")
	rr := httptest.NewRecorder()

	s.tokenSummaryHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	if body := rr.Body.String(); body != string(cached.RawPayload) {
		t.Fatalf("expected body %s, got %s", string(cached.RawPayload), body)
	}

	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %s", ct)
	}

	if len(db.storedSummaries) != 0 {
		t.Fatalf("expected no new summaries stored, got %d", len(db.storedSummaries))
	}

	expectedArgs := []summaryCall{{tokenID: "foo", chain: "eth"}}
	if !reflect.DeepEqual(db.summaryCalls, expectedArgs) {
		t.Fatalf("expected summary calls %+v, got %+v", expectedArgs, db.summaryCalls)
	}
}

func TestTokenSummaryHandler_FetchWhenCacheMissing(t *testing.T) {
	upstream := `{"status":0,"msg":"ok","data":{"summary":"legacy summary","headline":"legacy headline"}}`
	db := &stubDB{}
	var getCalls, postCalls int
	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.Method {
			case http.MethodGet:
				getCalls++
				if req.URL.Host != "api.eskegs.com" {
					t.Fatalf("unexpected host %s", req.URL.Host)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(upstream)),
					Header:     make(http.Header),
				}, nil
			case http.MethodPost:
				postCalls++
				t.Fatalf("unexpected POST request")
				return nil, nil
			default:
				t.Fatalf("unexpected method %s", req.Method)
				return nil, nil
			}
		}),
	})

	s := &Server{
		db:      db,
		fetcher: client,
	}

	req := newTokenRequest("foo-eth")
	rr := httptest.NewRecorder()

	s.tokenSummaryHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	if body := rr.Body.String(); body != upstream {
		t.Fatalf("expected body %s, got %s", upstream, body)
	}

	if len(db.storedSummaries) != 1 {
		t.Fatalf("expected 1 stored summary, got %d", len(db.storedSummaries))
	}

	stored := db.storedSummaries[0]
	if stored.tokenID != "foo" || stored.chain != "eth" {
		t.Fatalf("unexpected stored summary args: %+v", stored)
	}
	if string(stored.payload.RawPayload) != upstream {
		t.Fatalf("expected stored payload %s, got %s", upstream, string(stored.payload.RawPayload))
	}
	if stored.payload.Summary != "legacy summary" {
		t.Fatalf("expected stored summary legacy summary, got %s", stored.payload.Summary)
	}
	if stored.payload.Headline != "legacy headline" {
		t.Fatalf("expected stored headline legacy headline, got %s", stored.payload.Headline)
	}
	if getCalls != 1 {
		t.Fatalf("expected 1 summary request, got %d", getCalls)
	}
	if postCalls != 0 {
		t.Fatalf("expected no narrative requests, got %d", postCalls)
	}
}

func TestTokenSummaryHandler_FallbackToNarrativeWhenSummaryEmpty(t *testing.T) {
	summary := `{"status":0,"msg":"ok","data":{"summary":"","headline":""}}`
	narrative := `{"code":0,"msg":"ok","data":{"narrative":"fresh narrative","source":"self-ai"}}`
	db := &stubDB{}
	var postCalls, getCalls int
	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.Method {
			case http.MethodPost:
				postCalls++
				if req.URL.Host != "plugin.chaininsight.vip" {
					t.Fatalf("unexpected host %s", req.URL.Host)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatalf("failed to read request body: %v", err)
				}
				expectedBody := `{"contractAddress":"foo","chain":"ethereum"}`
				if string(body) != expectedBody {
					t.Fatalf("unexpected request body: %s", string(body))
				}
				if ct := req.Header.Get("Content-Type"); ct != "application/json" {
					t.Fatalf("expected Content-Type application/json, got %s", ct)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(narrative)),
					Header:     make(http.Header),
				}, nil
			case http.MethodGet:
				getCalls++
				if req.URL.Host != "api.eskegs.com" {
					t.Fatalf("unexpected host %s", req.URL.Host)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(summary)),
					Header:     make(http.Header),
				}, nil
			default:
				t.Fatalf("unexpected method %s", req.Method)
			}
			return nil, nil
		}),
	})

	s := &Server{
		db:      db,
		fetcher: client,
	}

	req := newTokenRequest("foo-eth")
	rr := httptest.NewRecorder()

	s.tokenSummaryHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	if body := rr.Body.String(); body != narrative {
		t.Fatalf("expected body %s, got %s", narrative, body)
	}

	if len(db.storedSummaries) != 1 {
		t.Fatalf("expected 1 stored summary, got %d", len(db.storedSummaries))
	}

	if postCalls != 1 {
		t.Fatalf("expected narrative channel to be called")
	}
	if getCalls != 1 {
		t.Fatalf("expected summary channel to be called exactly once")
	}

	stored := db.storedSummaries[0]
	if stored.payload.Summary != "fresh narrative" {
		t.Fatalf("expected stored summary fresh narrative, got %s", stored.payload.Summary)
	}
	if stored.payload.Headline != "self-ai" {
		t.Fatalf("expected stored headline self-ai, got %s", stored.payload.Headline)
	}
}

func TestTokenSummaryHandler_FallbackWhenSummaryRequestFails(t *testing.T) {
	narrative := `{"code":0,"msg":"fresh","data":{"narrative":"updated narrative","source":"chaininsight"}}`
	db := &stubDB{}
	var postCalls, getCalls int
	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.Method {
			case http.MethodPost:
				postCalls++
				if req.URL.Host != "plugin.chaininsight.vip" {
					t.Fatalf("unexpected host %s", req.URL.Host)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(narrative)),
					Header:     make(http.Header),
				}, nil
			case http.MethodGet:
				getCalls++
				if req.URL.Host != "api.eskegs.com" {
					t.Fatalf("unexpected host %s", req.URL.Host)
				}
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Body:       io.NopCloser(strings.NewReader("bad gateway")),
					Header:     make(http.Header),
				}, nil
			default:
				t.Fatalf("unexpected method %s", req.Method)
			}
			return nil, nil
		}),
	})

	s := &Server{
		db:      db,
		fetcher: client,
	}

	req := newTokenRequest("foo-eth")
	rr := httptest.NewRecorder()

	s.tokenSummaryHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	if body := rr.Body.String(); body != narrative {
		t.Fatalf("expected body %s, got %s", narrative, body)
	}

	if len(db.storedSummaries) != 1 {
		t.Fatalf("expected 1 stored summary, got %d", len(db.storedSummaries))
	}

	if getCalls != 1 {
		t.Fatalf("expected 1 summary request, got %d", getCalls)
	}
	if postCalls != 1 {
		t.Fatalf("expected 1 narrative request, got %d", postCalls)
	}

	stored := db.storedSummaries[0]
	if stored.payload.Summary != "updated narrative" {
		t.Fatalf("expected stored summary updated narrative, got %s", stored.payload.Summary)
	}
	if stored.payload.Headline != "chaininsight" {
		t.Fatalf("expected stored headline chaininsight, got %s", stored.payload.Headline)
	}
}

// stubDB 数据库存根实现
// 用于测试中模拟数据库操作
type stubDB struct {
	tokens          []database.TokenIdentity
	storeTokensErr  error
	summary         *database.TokenSummaryPayload
	summaryFound    bool
	summaryErr      error
	summaryCalls    []summaryCall
	storedSummaries []storedSummary
	storeSummaryErr error
}

func (s *stubDB) Health() map[string]string { return nil }

func (s *stubDB) StoreTokens(ctx context.Context, tokens []database.TokenIdentity) error {
	s.tokens = append([]database.TokenIdentity(nil), tokens...)
	return s.storeTokensErr
}

func (s *stubDB) Close() error { return nil }

func (s *stubDB) StoreTokenSummary(ctx context.Context, tokenID, chain string, payload database.TokenSummaryPayload) error {
	if s.storeSummaryErr != nil {
		return s.storeSummaryErr
	}
	s.storedSummaries = append(s.storedSummaries, storedSummary{
		tokenID: tokenID,
		chain:   chain,
		payload: payload,
	})
	return nil
}

func (s *stubDB) LatestTokenSummary(ctx context.Context, tokenID, chain string) (*database.TokenSummaryPayload, bool, error) {
	s.summaryCalls = append(s.summaryCalls, summaryCall{tokenID: tokenID, chain: chain})
	if s.summaryErr != nil {
		return nil, false, s.summaryErr
	}
	if !s.summaryFound || s.summary == nil {
		return nil, false, nil
	}
	payload := *s.summary
	return &payload, true, nil
}

func (s *stubDB) TokensWithEmptySummary(ctx context.Context, since time.Time) ([]database.TokenIdentity, error) {
	return nil, nil
}

type summaryCall struct {
	tokenID string
	chain   string
}

type storedSummary struct {
	tokenID string
	chain   string
	payload database.TokenSummaryPayload
}

// newTokenRequest 创建代币请求的辅助函数
// 用于测试中创建带有路由上下文的 HTTP 请求
func newTokenRequest(token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/token/"+token, nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("tokenID", token)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}
