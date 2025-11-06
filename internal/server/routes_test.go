// server 包路由测试文件
// 测试 HTTP 路由处理器的功能和边界情况
package server

import (
	"context"
	"encoding/json"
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

	expectedBody := `{"code":0,"msg":"ok","narrative":"cached summary"}`
	if body := rr.Body.String(); body != expectedBody {
		t.Fatalf("expected body %s, got %s", expectedBody, body)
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

	expectedBody := `{"code":0,"msg":"ok","narrative":"legacy summary"}`
	if body := rr.Body.String(); body != expectedBody {
		t.Fatalf("expected body %s, got %s", expectedBody, body)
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

	expectedBody := `{"code":0,"msg":"ok","narrative":"fresh narrative"}`
	if body := rr.Body.String(); body != expectedBody {
		t.Fatalf("expected body %s, got %s", expectedBody, body)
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

	expectedBody := `{"code":0,"msg":"fresh","narrative":"updated narrative"}`
	if body := rr.Body.String(); body != expectedBody {
		t.Fatalf("expected body %s, got %s", expectedBody, body)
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

func TestTokenSmartMoneyHandler(t *testing.T) {
	response := `{"data":{"holderStats":[{"holder":"addr1","chain":"eth","remark":"tag","new_tags":[{"type":"vip"}]},{"holder":"addr2","chain":"","remark":"","new_tags":null}]}}`

	db := &stubDB{
		tokenByID: map[int64]database.TokenIdentity{
			1: {TokenID: "foo", Chain: "eth"},
		},
	}

	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet {
				t.Fatalf("expected GET, got %s", req.Method)
			}
			if req.URL.Host != "api.eskegs.com" {
				t.Fatalf("unexpected host %s", req.URL.Host)
			}
			if tokenID := req.URL.Query().Get("token_id"); tokenID != "foo-eth" {
				t.Fatalf("unexpected token_id %s", tokenID)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(response)),
				Header:     make(http.Header),
			}, nil
		}),
	})

	s := &Server{
		db:      db,
		fetcher: client,
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.startSmartMoneyWorker(ctx)
	t.Cleanup(func() {
		cancel()
		s.backgroundWG.Wait()
	})

	req := newSmartMoneyTokenRequest("1")
	rr := httptest.NewRecorder()

	s.tokenSmartMoneyHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	var job smartMoneyJob
	if err := json.Unmarshal(rr.Body.Bytes(), &job); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if job.Type != jobTypeToken || job.Chain != "eth" || job.TokenID != "foo" {
		t.Fatalf("unexpected job payload: %+v", job)
	}
	if job.Status != jobStatusQueued {
		t.Fatalf("expected queued status, got %s", job.Status)
	}

	result := waitForJobCompletion(t, s, job.ID)
	if result.Status != jobStatusDone {
		t.Fatalf("expected job done, got %s", result.Status)
	}
	if result.Stored != 2 {
		t.Fatalf("expected stored 2, got %d", result.Stored)
	}
	if result.Processed != 1 {
		t.Fatalf("expected processed 1, got %d", result.Processed)
	}

	if len(db.smartMoneyCalls) != 1 {
		t.Fatalf("expected 1 store call, got %d", len(db.smartMoneyCalls))
	}
	call := db.smartMoneyCalls[0]
	if len(call.holders) != 2 {
		t.Fatalf("expected 2 holders stored, got %d", len(call.holders))
	}
	for _, holder := range call.holders {
		if holder.Chain == "" || holder.Holder == "" {
			t.Fatalf("invalid holder payload: %+v", holder)
		}
	}
}

func TestTokenSmartMoneyHandlerWithTokenChain(t *testing.T) {
	response := `{"data":{"holderStats":[{"holder":"addr1","chain":"eth","remark":"","new_tags":[]}]}}`

	db := &stubDB{}

	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Query().Get("token_id") != "foo-eth" {
				t.Fatalf("unexpected token_id %s", req.URL.Query().Get("token_id"))
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(response)),
				Header:     make(http.Header),
			}, nil
		}),
	})

	s := &Server{db: db, fetcher: client}
	ctx, cancel := context.WithCancel(context.Background())
	s.startSmartMoneyWorker(ctx)
	t.Cleanup(func() {
		cancel()
		s.backgroundWG.Wait()
	})

	req := newSmartMoneyTokenRequest("foo-eth")
	rr := httptest.NewRecorder()
	s.tokenSmartMoneyHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	var job smartMoneyJob
	if err := json.Unmarshal(rr.Body.Bytes(), &job); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if job.TokenID != "foo" || job.Chain != "eth" {
		t.Fatalf("unexpected job payload: %+v", job)
	}

	result := waitForJobCompletion(t, s, job.ID)
	if result.Status != jobStatusDone {
		t.Fatalf("expected job done, got %s", result.Status)
	}
	if len(db.smartMoneyCalls) != 1 {
		t.Fatalf("expected 1 store call, got %d", len(db.smartMoneyCalls))
	}
}

func TestSmartMoneyHoldersHandler_AllChains(t *testing.T) {
	db := &stubDB{
		smartHolders: map[string][]database.SmartMoneyHolderRecord{
			"*": {
				{Holder: "addr1", Remark: "note1", Chain: "eth"},
				{Holder: "addr2", Remark: "note2", Chain: "bsc"},
			},
		},
	}

	s := &Server{db: db}

	req := httptest.NewRequest(http.MethodGet, "/smart-money/holders", nil)
	rr := httptest.NewRecorder()

	s.smartMoneyHoldersHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	var resp struct {
		Chain   string              `json:"chain"`
		Holders []map[string]string `json:"holders"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Chain != "" {
		t.Fatalf("expected empty chain, got %s", resp.Chain)
	}
	if len(resp.Holders) != 2 {
		t.Fatalf("unexpected holders: %+v", resp.Holders)
	}
	if resp.Holders[0]["holder"] != "addr1" || resp.Holders[0]["remark"] != "note1" || resp.Holders[0]["chain"] != "eth" {
		t.Fatalf("unexpected first holder: %+v", resp.Holders[0])
	}
	if resp.Holders[1]["holder"] != "addr2" || resp.Holders[1]["remark"] != "note2" || resp.Holders[1]["chain"] != "bsc" {
		t.Fatalf("unexpected second holder: %+v", resp.Holders[1])
	}
}

func TestSmartMoneyHoldersHandler_FilterByChain(t *testing.T) {
	db := &stubDB{
		smartHolders: map[string][]database.SmartMoneyHolderRecord{
			"*": {
				{Holder: "addr1", Remark: "note1", Chain: "eth"},
				{Holder: "addr2", Remark: "note2", Chain: "eth"},
			},
			"eth": {
				{Holder: "addr2", Remark: "note2", Chain: "eth"},
			},
		},
	}

	s := &Server{db: db}

	req := httptest.NewRequest(http.MethodGet, "/smart-money/holders?chain=eth", nil)
	rr := httptest.NewRecorder()

	s.smartMoneyHoldersHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	var resp struct {
		Chain   string              `json:"chain"`
		Holders []map[string]string `json:"holders"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Chain != "eth" {
		t.Fatalf("expected chain eth, got %s", resp.Chain)
	}
	if len(resp.Holders) != 1 {
		t.Fatalf("unexpected holders: %+v", resp.Holders)
	}
	if resp.Holders[0]["holder"] != "addr2" || resp.Holders[0]["remark"] != "note2" {
		t.Fatalf("unexpected holder entry: %+v", resp.Holders[0])
	}
}

func TestChainSmartMoneyHandler(t *testing.T) {
	responses := map[string]string{
		"foo-eth": `{"data":{"holderStats":[{"holder":"addr1","chain":"eth","remark":"","new_tags":[]}]}}`,
		"bar-eth": `{"data":{"holderStats":[{"holder":"addr2","chain":"eth","remark":"note","new_tags":[]}]}}`,
	}

	db := &stubDB{
		tokensByChain: map[string][]database.TokenIdentity{
			"eth": {
				{TokenID: "foo", Chain: "eth"},
				{TokenID: "bar", Chain: "eth"},
			},
		},
	}

	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet {
				t.Fatalf("expected GET, got %s", req.Method)
			}
			if req.URL.Host != "api.eskegs.com" {
				t.Fatalf("unexpected host %s", req.URL.Host)
			}
			tokenID := req.URL.Query().Get("token_id")
			resp, ok := responses[tokenID]
			if !ok {
				t.Fatalf("unexpected token_id %s", tokenID)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(resp)),
				Header:     make(http.Header),
			}, nil
		}),
	})

	s := &Server{
		db:      db,
		fetcher: client,
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.startSmartMoneyWorker(ctx)
	t.Cleanup(func() {
		cancel()
		s.backgroundWG.Wait()
	})

	req := newSmartMoneyChainRequest("eth")
	rr := httptest.NewRecorder()

	s.chainSmartMoneyHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}

	var job smartMoneyJob
	if err := json.Unmarshal(rr.Body.Bytes(), &job); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if job.Type != jobTypeChain || job.Chain != "eth" {
		t.Fatalf("unexpected chain job payload: %+v", job)
	}
	if job.Status != jobStatusQueued {
		t.Fatalf("expected queued status, got %s", job.Status)
	}

	result := waitForJobCompletion(t, s, job.ID)
	if result.Status != jobStatusDone {
		t.Fatalf("expected job done, got %s", result.Status)
	}
	if result.Processed != 2 {
		t.Fatalf("expected processed 2, got %d", result.Processed)
	}
	if result.Stored != 2 {
		t.Fatalf("expected stored 2, got %d", result.Stored)
	}

	if len(db.smartMoneyCalls) != 2 {
		t.Fatalf("expected 2 store calls, got %d", len(db.smartMoneyCalls))
	}
	for _, call := range db.smartMoneyCalls {
		if len(call.holders) != 1 {
			t.Fatalf("expected each call to store 1 holder, got %d", len(call.holders))
		}
		if call.holders[0].Holder == "" || call.holders[0].Chain == "" {
			t.Fatalf("invalid holder payload: %+v", call.holders[0])
		}
	}
}

// stubDB 数据库存根实现
// 用于测试中模拟数据库操作
type stubDB struct {
	tokens           []database.TokenIdentity
	storeTokensErr   error
	summary          *database.TokenSummaryPayload
	summaryFound     bool
	summaryErr       error
	summaryCalls     []summaryCall
	storedSummaries  []storedSummary
	storeSummaryErr  error
	storeSmartErr    error
	smartMoneyCalls  []smartMoneyCall
	tokenByID        map[int64]database.TokenIdentity
	tokenByIDErr     error
	tokensByChain    map[string][]database.TokenIdentity
	tokensByChainErr error
	smartHolders     map[string][]database.SmartMoneyHolderRecord
	smartHoldersErr  error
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

func (s *stubDB) StoreSmartMoneyHolders(ctx context.Context, holders []database.TokenSmartMoneyHolderPayload) error {
	if s.storeSmartErr != nil {
		return s.storeSmartErr
	}
	call := smartMoneyCall{
		holders: append([]database.TokenSmartMoneyHolderPayload(nil), holders...),
	}
	s.smartMoneyCalls = append(s.smartMoneyCalls, call)
	return nil
}

func (s *stubDB) GetTokenByID(ctx context.Context, id int64) (database.TokenIdentity, bool, error) {
	if s.tokenByIDErr != nil {
		return database.TokenIdentity{}, false, s.tokenByIDErr
	}
	if s.tokenByID == nil {
		return database.TokenIdentity{}, false, nil
	}

	identity, ok := s.tokenByID[id]
	if !ok {
		return database.TokenIdentity{}, false, nil
	}

	return identity, true, nil
}

func (s *stubDB) TokensByChain(ctx context.Context, chain string) ([]database.TokenIdentity, error) {
	if s.tokensByChainErr != nil {
		return nil, s.tokensByChainErr
	}

	if s.tokensByChain == nil {
		return nil, nil
	}

	entries := s.tokensByChain[chain]
	if len(entries) == 0 {
		return nil, nil
	}

	out := make([]database.TokenIdentity, 0, len(entries))
	out = append(out, entries...)
	return out, nil
}

func (s *stubDB) SmartMoneyHolders(ctx context.Context, chain string) ([]database.SmartMoneyHolderRecord, error) {
	if s.smartHoldersErr != nil {
		return nil, s.smartHoldersErr
	}
	if s.smartHolders == nil {
		return []database.SmartMoneyHolderRecord{}, nil
	}
	chain = strings.TrimSpace(chain)
	if chain != "" {
		list := s.smartHolders[chain]
		return append([]database.SmartMoneyHolderRecord(nil), list...), nil
	}
	list := s.smartHolders["*"]
	return append([]database.SmartMoneyHolderRecord(nil), list...), nil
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

type smartMoneyCall struct {
	holders []database.TokenSmartMoneyHolderPayload
}

// newTokenRequest 创建代币请求的辅助函数
// 用于测试中创建带有路由上下文的 HTTP 请求
func newTokenRequest(token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/token/"+token, nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("tokenID", token)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

func newSmartMoneyTokenRequest(tokenRef string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/token/"+tokenRef+"/smart-money", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("tokenRef", tokenRef)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

func newSmartMoneyChainRequest(chain string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/chain/"+chain+"/smart-money", nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("chain", chain)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

func waitForJobCompletion(t *testing.T, s *Server, jobID string) *smartMoneyJob {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		job, ok := s.getSmartMoneyJob(jobID)
		if ok && job != nil {
			switch job.Status {
			case jobStatusDone, jobStatusFailed:
				return job
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish in time", jobID)
	return nil
}
