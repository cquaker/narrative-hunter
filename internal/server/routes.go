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
