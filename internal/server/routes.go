// server 包路由处理模块
// 定义 HTTP 路由和相应的处理函数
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

// RegisterRoutes 注册服务器路由
// 配置所有的 HTTP 路由和中间件
func (s *Server) RegisterRoutes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger) // 添加请求日志中间件

	// 配置 CORS 中间件
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"https://*", "http://*"}, // 允许所有来源
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300, // 预检请求缓存时间
	}))

	// 注册路由处理器
	r.Get("/", s.HelloWorldHandler)                  // 根路径，欢迎页面
	r.Get("/health", s.healthHandler)                // 健康检查
	r.Get("/token/{tokenID}", s.tokenSummaryHandler) // 代币摘要查询
	r.Get("/token/hot", s.hotTokensHandler)          // 热门代币列表

	return r
}

// HelloWorldHandler 处理根路径请求
// 返回简单的欢迎消息
func (s *Server) HelloWorldHandler(w http.ResponseWriter, r *http.Request) {
	resp := make(map[string]string)
	resp["message"] = "Hello World"

	// 序列化响应数据
	jsonResp, err := json.Marshal(resp)
	if err != nil {
		log.Fatalf("error handling JSON marshal. Err: %v", err)
	}

	_, _ = w.Write(jsonResp)
}

// healthHandler 处理健康检查请求
// 返回数据库连接的健康状态信息
func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	jsonResp, _ := json.Marshal(s.db.Health())
	_, _ = w.Write(jsonResp)
}

// tokenSummaryHandler 处理代币摘要查询请求
// 支持缓存机制，优先返回缓存中的摘要，如无缓存则实时抓取
func (s *Server) tokenSummaryHandler(w http.ResponseWriter, r *http.Request) {
	// 获取 URL 参数中的代币ID
	tokenID := chi.URLParam(r, "tokenID")
	if tokenID == "" {
		http.Error(w, "token_id 不能为空", http.StatusBadRequest)
		return
	}

	// 解析代币ID，分离基础ID和链标识
	baseID, chain, err := splitTokenAndChain(tokenID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// 尝试从数据库缓存中获取摘要
	if s.db != nil {
		if cached, found, err := s.db.LatestTokenSummary(r.Context(), baseID, chain); err != nil {
			log.Printf("查询缓存失败: %v", err)
		} else if found && isSuccessStatus(cached.Status) && len(cached.RawPayload) > 0 {
			// 返回缓存数据，使用统一的响应处理
			s.processAndWriteTokenSummaryResponse(w, cached.RawPayload)
			return
		}
	}

	// 缓存未命中，实时抓取摘要
	data, err := s.fetchAndStoreTokenSummary(r.Context(), baseID, chain)
	if err != nil {
		// 处理抓取错误
		if reqErr, ok := extractRequestError(err); ok {
			if reqErr.err != nil {
				log.Printf("抓取 token 摘要失败 (%s-%s): %v", baseID, chain, reqErr.err)
			}
			http.Error(w, reqErr.Error(), reqErr.Status())
			return
		}

		http.Error(w, "服务器内部错误", http.StatusInternalServerError)
		return
	}

	// 处理响应格式
	s.processAndWriteTokenSummaryResponse(w, data)
}

// hotTokensHandler 处理热门代币列表请求
// 获取并返回热门代币列表，支持缓存机制
func (s *Server) hotTokensHandler(w http.ResponseWriter, r *http.Request) {
	_, data, err := s.fetchHotTokensAndStore(r.Context())
	if err != nil {
		if reqErr, ok := extractRequestError(err); ok {
			if reqErr.err != nil {
				log.Printf("热榜写入失败: %v", reqErr.err)
			}
			http.Error(w, reqErr.Error(), reqErr.Status())
			return
		}

		http.Error(w, "服务器内部错误", http.StatusInternalServerError)
		return
	}

	// 返回 JSON 响应
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// splitTokenAndChain 解析代币ID，分离基础ID和链标识
// tokenID: 格式为 "基础ID-链标识" 的字符串
// 返回: 基础ID、链标识和可能的错误
func splitTokenAndChain(tokenID string) (string, string, error) {
	idx := strings.LastIndex(tokenID, "-")
	if idx <= 0 || idx == len(tokenID)-1 {
		return "", "", errors.New("token_id 格式不正确，应包含链标识")
	}

	return tokenID[:idx], tokenID[idx+1:], nil
}

// tokenSummaryResponse 代币摘要/叙事响应结构体
type tokenSummaryResponse struct {
	Status *int               `json:"status,omitempty"` // 旧渠道状态码
	Code   *int               `json:"code,omitempty"`   // 新渠道状态码
	Msg    string             `json:"msg"`              // 状态消息
	Data   *tokenResponseData `json:"data"`             // 摘要/叙事数据
}

// tokenSummaryCustomResponse 自定义格式的代币摘要响应结构体
type tokenSummaryCustomResponse struct {
	Code      int    `json:"code"`
	Msg       string `json:"msg"`
	Narrative string `json:"narrative,omitempty"`
	ReqID     string `json:"reqId,omitempty"`
}

// tokenResponseData 代币响应数据结构体
type tokenResponseData struct {
	Summary   string `json:"summary"`
	Headline  string `json:"headline"`
	Narrative string `json:"narrative"`
	Source    string `json:"source"`
	Symbol    string `json:"symbol"`
}

// toPayload 转换为数据库存储的载荷格式
// 将 API 响应转换为数据库可存储的结构
func (r tokenSummaryResponse) toPayload(raw []byte) (database.TokenSummaryPayload, bool) {
	payload := database.TokenSummaryPayload{
		Status:     r.statusValue(),
		Msg:        r.Msg,
		RawPayload: raw,
	}

	if r.Data == nil {
		return payload, false
	}

	if narrative := strings.TrimSpace(r.Data.Narrative); narrative != "" {
		payload.Summary = narrative
		payload.Headline = r.Data.Source
		return payload, true
	}

	payload.Summary = r.Data.Summary
	payload.Headline = r.Data.Headline
	return payload, false
}

func (r tokenSummaryResponse) statusValue() int {
	if r.Status != nil {
		return *r.Status
	}
	if r.Code != nil {
		return *r.Code
	}
	return 0
}

// hotTokensResponse 热门代币响应结构体
type hotTokensResponse struct {
	Data json.RawMessage `json:"data"` // 原始 JSON 数据
}

// tokenIdentities 从响应中提取代币身份列表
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

// isSuccessStatus 检查状态码是否表示成功
// 成功状态码包括 0 和 200
func isSuccessStatus(status int) bool {
	return status == 0 || status == 200
}

func isPlaceholderNarrative(summary string) bool {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return true
	}

	return strings.HasPrefix(summary, "叙事正在生成中")
}

// processAndWriteTokenSummaryResponse 处理并写回代币摘要响应
// 根据摘要内容是否为空，返回不同格式的响应
func (s *Server) processAndWriteTokenSummaryResponse(w http.ResponseWriter, rawData []byte) {
	// 尝试解析原始响应
	var originalResp tokenSummaryResponse
	if err := json.Unmarshal(rawData, &originalResp); err != nil {
		// 解析失败，直接返回原始数据
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(rawData)
		return
	}

	// 检查 Data 字段和 Summary
	if originalResp.Data != nil {
		summary := strings.TrimSpace(originalResp.Data.Summary)
		narrative := strings.TrimSpace(originalResp.Data.Narrative)
		
		// 优先使用 narrative，如果为空则使用 summary
		content := narrative
		if content == "" {
			content = summary
		}

		if content != "" {
			// 如果内容不为空，返回带 narrative 字段的格式
			customResp := tokenSummaryCustomResponse{
				Code:      0,
				Msg:       originalResp.Msg,
				Narrative: content,
			}
			
			// 尝试从原始数据中提取 reqId
			var rawMap map[string]interface{}
			if err := json.Unmarshal(rawData, &rawMap); err == nil {
				if reqID, ok := rawMap["reqId"].(string); ok {
					customResp.ReqID = reqID
				}
			}
			
			w.Header().Set("Content-Type", "application/json")
			if respData, err := json.Marshal(customResp); err == nil {
				_, _ = w.Write(respData)
				return
			}
		}
	}

	// 如果内容为空，返回 code: -1, narrative: ""
	customResp := tokenSummaryCustomResponse{
		Code:      -1,
		Msg:       originalResp.Msg,
		Narrative: "",
	}
	
	// 尝试从原始数据中提取 reqId
	var rawMap map[string]interface{}
	if err := json.Unmarshal(rawData, &rawMap); err == nil {
		if reqID, ok := rawMap["reqId"].(string); ok {
			customResp.ReqID = reqID
		}
	}
	
	w.Header().Set("Content-Type", "application/json")
	if respData, err := json.Marshal(customResp); err == nil {
		_, _ = w.Write(respData)
	} else {
		// 如果序列化失败，返回原始数据
		_, _ = w.Write(rawData)
	}
}
