package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"narrative-hunter/internal/database"
)

func (s *Server) RegisterRoutes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger)

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"https://*", "http://*"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	r.Get("/", s.HelloWorldHandler)

	r.Get("/health", s.healthHandler)

	r.Get("/token/{tokenID}", s.tokenSummaryHandler)
	r.Get("/token/hot", s.hotTokensHandler)

	return r
}

func (s *Server) HelloWorldHandler(w http.ResponseWriter, r *http.Request) {
	resp := make(map[string]string)
	resp["message"] = "Hello World"

	jsonResp, err := json.Marshal(resp)
	if err != nil {
		log.Fatalf("error handling JSON marshal. Err: %v", err)
	}

	_, _ = w.Write(jsonResp)
}

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	jsonResp, _ := json.Marshal(s.db.Health())
	_, _ = w.Write(jsonResp)
}

func (s *Server) tokenSummaryHandler(w http.ResponseWriter, r *http.Request) {
	tokenID := chi.URLParam(r, "tokenID")
	if tokenID == "" {
		http.Error(w, "token_id 不能为空", http.StatusBadRequest)
		return
	}

	baseID, chain, err := splitTokenAndChain(tokenID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if s.db != nil {
		if cached, found, err := s.db.LatestTokenSummary(r.Context(), baseID, chain); err != nil {
			log.Printf("查询缓存失败: %v", err)
		} else if found && isSuccessStatus(cached.Status) && len(cached.RawPayload) > 0 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(cached.RawPayload)
			return
		}
	}

	data, err := s.fetcher.FetchTokenSummary(r.Context(), tokenID)
	if err != nil {
		http.Error(w, "上游请求失败: "+err.Error(), http.StatusBadGateway)
		return
	}

	var parsed tokenSummaryResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		http.Error(w, "解析上游响应失败: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if s.db == nil {
		http.Error(w, "数据库未配置", http.StatusInternalServerError)
		return
	}

	payload := parsed.toPayload(data)
	if err := s.db.StoreTokenSummary(r.Context(), baseID, chain, payload); err != nil {
		log.Printf("写入数据库失败: %v", err)
		http.Error(w, "写入数据库失败", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (s *Server) hotTokensHandler(w http.ResponseWriter, r *http.Request) {
	data, err := s.fetcher.FetchHotTokens(r.Context())
	if err != nil {
		http.Error(w, "上游请求失败: "+err.Error(), http.StatusBadGateway)
		return
	}

	var parsed hotTokensResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		http.Error(w, "解析上游响应失败: "+err.Error(), http.StatusInternalServerError)
		return
	}

	tokenIdentities, err := parsed.tokenIdentities()
	if err != nil {
		http.Error(w, "解析上游响应失败: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if len(tokenIdentities) > 0 {
		if s.db == nil {
			http.Error(w, "数据库未配置", http.StatusInternalServerError)
			return
		}

		if err := s.db.StoreTokens(r.Context(), tokenIdentities); err != nil {
			log.Printf("写入数据库失败: %v", err)
			http.Error(w, "写入数据库失败", http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func splitTokenAndChain(tokenID string) (string, string, error) {
	idx := strings.LastIndex(tokenID, "-")
	if idx <= 0 || idx == len(tokenID)-1 {
		return "", "", errors.New("token_id 格式不正确，应包含链标识")
	}

	return tokenID[:idx], tokenID[idx+1:], nil
}

type tokenSummaryResponse struct {
	Status int               `json:"status"`
	Msg    string            `json:"msg"`
	Data   *tokenSummaryData `json:"data"`
}

type tokenSummaryData struct {
	Summary  string `json:"summary"`
	Headline string `json:"headline"`
}

func (r tokenSummaryResponse) toPayload(raw []byte) database.TokenSummaryPayload {
	payload := database.TokenSummaryPayload{
		Status:     r.Status,
		Msg:        r.Msg,
		RawPayload: raw,
	}

	if r.Data != nil {
		payload.Summary = r.Data.Summary
		payload.Headline = r.Data.Headline
	}

	return payload
}

type hotTokensResponse struct {
	Data json.RawMessage `json:"data"`
}

func (r hotTokensResponse) tokenIdentities() ([]database.TokenIdentity, error) {
	entries, err := r.entries()
	if err != nil {
		return nil, err
	}

	result := make([]database.TokenIdentity, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))

	for _, entry := range entries {
		identity, ok := entry.toIdentity()
		if !ok {
			continue
		}

		key := identity.TokenID + "|" + identity.Chain
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, identity)
	}

	return result, nil
}

func (r hotTokensResponse) entries() ([]hotTokenEntry, error) {
	if len(r.Data) == 0 {
		return nil, nil
	}

	var direct []hotTokenEntry
	if err := json.Unmarshal(r.Data, &direct); err == nil {
		return direct, nil
	}

	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(r.Data, &wrapper); err != nil {
		return nil, err
	}

	for _, key := range []string{"list", "rows", "data"} {
		if raw, ok := wrapper[key]; ok {
			var nested []hotTokenEntry
			if err := json.Unmarshal(raw, &nested); err == nil {
				return nested, nil
			}
		}
	}

	return nil, nil
}

type hotTokenEntry struct {
	TokenID string
	Chain   string
}

func (e *hotTokenEntry) UnmarshalJSON(data []byte) error {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}

	e.TokenID = pickString(payload, "token_id", "tokenId", "tokenID", "token")
	e.Chain = pickString(payload, "chain", "chain_id", "chainId", "chain_name", "chainName")

	return nil
}

func (e hotTokenEntry) toIdentity() (database.TokenIdentity, bool) {
	tokenID := strings.TrimSpace(e.TokenID)
	chain := strings.TrimSpace(e.Chain)

	if tokenID == "" {
		return database.TokenIdentity{}, false
	}

	if chain != "" {
		if strings.Contains(tokenID, "-") {
			if base, parsedChain, err := splitTokenAndChain(tokenID); err == nil && strings.EqualFold(parsedChain, chain) {
				tokenID = base
				chain = parsedChain
			}
		}

		return database.TokenIdentity{
			TokenID: tokenID,
			Chain:   chain,
		}, true
	}

	base, parsedChain, err := splitTokenAndChain(tokenID)
	if err != nil {
		return database.TokenIdentity{}, false
	}

	return database.TokenIdentity{
		TokenID: base,
		Chain:   parsedChain,
	}, true
}

func pickString(values map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		raw, ok := values[key]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}

		var str string
		if err := json.Unmarshal(raw, &str); err == nil {
			str = strings.TrimSpace(str)
			if str != "" {
				return str
			}
			continue
		}

		var num json.Number
		if err := json.Unmarshal(raw, &num); err == nil {
			return num.String()
		}
	}

	return ""
}

func isSuccessStatus(status int) bool {
	return status == 0 || status == 200
}
