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

	"github.com/go-chi/chi/v5"

	"narrative-hunter/internal/database"
	"narrative-hunter/internal/fetcher"
)

func TestHandler(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(http.HandlerFunc(s.HelloWorldHandler))
	defer server.Close()
	resp, err := http.Get(server.URL)
	if err != nil {
		t.Fatalf("error making request to server. Err: %v", err)
	}
	defer resp.Body.Close()
	// Assertions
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

type roundTripFunc func(*http.Request) (*http.Response, error)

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
		RawPayload: []byte(`{"status":0,"msg":"ok","data":{"summary":"cached"}}`),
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
	upstream := `{"status":0,"msg":"ok"}`
	db := &stubDB{}
	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet {
				t.Fatalf("expected GET, got %s", req.Method)
			}
			if req.URL.Host != "api.eskegs.com" {
				t.Fatalf("unexpected host %s", req.URL.Host)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(upstream)),
				Header:     make(http.Header),
			}, nil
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
}

func TestTokenSummaryHandler_FetchWhenCacheNotSuccessful(t *testing.T) {
	upstream := `{"status":0,"msg":"fresh"}`
	db := &stubDB{
		summary: &database.TokenSummaryPayload{
			Status:     1,
			RawPayload: []byte(`{"status":1}`),
		},
		summaryFound: true,
	}
	client := fetcher.NewClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(upstream)),
				Header:     make(http.Header),
			}, nil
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
}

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

type summaryCall struct {
	tokenID string
	chain   string
}

type storedSummary struct {
	tokenID string
	chain   string
	payload database.TokenSummaryPayload
}

func newTokenRequest(token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/token/"+token, nil)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("tokenID", token)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}
