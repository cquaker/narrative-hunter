// server 包路由处理模块
// 定义 HTTP 路由和相应的处理函数
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	r.Post("/token/{tokenRef}/smart-money", s.tokenSmartMoneyHandler)
	r.Post("/chain/{chain}/smart-money", s.chainSmartMoneyHandler)
	r.Get("/smart-money/jobs/{jobID}", s.smartMoneyJobStatusHandler)
	r.Get("/smart-money/holders", s.smartMoneyHoldersHandler)

	return r
}

const (
	jobTypeToken     = "token"
	jobTypeChain     = "chain"
	jobStatusQueued  = "queued"
	jobStatusRunning = "running"
	jobStatusFailed  = "failed"
	jobStatusDone    = "completed"
)

type smartMoneyJob struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Chain     string    `json:"chain"`
	TokenID   string    `json:"token_id,omitempty"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	Processed int       `json:"processed"`
	Stored    int       `json:"stored"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func newSmartMoneyTokenJob(tokenID, chain string) *smartMoneyJob {
	now := time.Now()
	return &smartMoneyJob{
		ID:        generateJobID(),
		Type:      jobTypeToken,
		Chain:     chain,
		TokenID:   tokenID,
		Status:    jobStatusQueued,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func newSmartMoneyChainJob(chain string) *smartMoneyJob {
	now := time.Now()
	return &smartMoneyJob{
		ID:        generateJobID(),
		Type:      jobTypeChain,
		Chain:     chain,
		Status:    jobStatusQueued,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func generateJobID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("job-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func (job *smartMoneyJob) clone() *smartMoneyJob {
	if job == nil {
		return nil
	}
	clone := *job
	return &clone
}

func (s *Server) enqueueSmartMoneyJob(job *smartMoneyJob) {
	s.smartMoneyJobsMu.Lock()
	if s.smartMoneyJobs == nil {
		s.smartMoneyJobs = make(map[string]*smartMoneyJob)
	}
	s.smartMoneyJobs[job.ID] = job
	queue := s.smartMoneyJobQueue
	s.smartMoneyJobsMu.Unlock()

	if queue == nil {
		log.Printf("⚠️  smart money worker 尚未初始化，无法排队 job %s", job.ID)
		return
	}

	select {
	case queue <- job.ID:
	default:
		go func() { queue <- job.ID }()
	}
}

func (s *Server) getSmartMoneyJob(jobID string) (*smartMoneyJob, bool) {
	s.smartMoneyJobsMu.RLock()
	job, ok := s.smartMoneyJobs[jobID]
	s.smartMoneyJobsMu.RUnlock()
	if !ok || job == nil {
		return nil, false
	}
	clone := *job
	return &clone, true
}

func (s *Server) updateSmartMoneyJob(jobID string, fn func(job *smartMoneyJob)) (*smartMoneyJob, bool) {
	s.smartMoneyJobsMu.Lock()
	defer s.smartMoneyJobsMu.Unlock()
	job, ok := s.smartMoneyJobs[jobID]
	if !ok || job == nil {
		return nil, false
	}
	fn(job)
	job.UpdatedAt = time.Now()
	return job, true
}

func (s *Server) runSmartMoneyWorker(ctx context.Context) {
	defer s.backgroundWG.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case jobID, ok := <-s.smartMoneyJobQueue:
			if !ok {
				return
			}
			if jobID == "" {
				continue
			}
			s.processSmartMoneyJob(ctx, jobID)
		}
	}
}

func (s *Server) processSmartMoneyJob(ctx context.Context, jobID string) {
	jobSnapshot, ok := s.updateSmartMoneyJob(jobID, func(job *smartMoneyJob) {
		job.Status = jobStatusRunning
		job.Error = ""
	})
	if !ok {
		return
	}

	switch jobSnapshot.Type {
	case jobTypeToken:
		count, err := s.fetchAndStoreTokenSmartMoney(ctx, jobSnapshot.TokenID, jobSnapshot.Chain)
		if err != nil {
			s.failSmartMoneyJob(jobID, err)
			return
		}
		s.completeSmartMoneyJob(jobID, 1, count)
	case jobTypeChain:
		tokens, err := s.db.TokensByChain(ctx, jobSnapshot.Chain)
		if err != nil {
			s.failSmartMoneyJob(jobID, err)
			return
		}
		if len(tokens) == 0 {
			s.completeSmartMoneyJob(jobID, 0, 0)
			return
		}

		processed := 0
		stored := 0

		for _, token := range tokens {
			select {
			case <-ctx.Done():
				s.failSmartMoneyJob(jobID, context.Canceled)
				return
			default:
			}

			count, err := s.fetchAndStoreTokenSmartMoney(ctx, token.TokenID, token.Chain)
			if err != nil {
				s.failSmartMoneyJob(jobID, err)
				return
			}
			processed++
			stored += count
			s.updateSmartMoneyJob(jobID, func(job *smartMoneyJob) {
				job.Processed = processed
				job.Stored = stored
			})
		}
		s.completeSmartMoneyJob(jobID, processed, stored)
	default:
		s.failSmartMoneyJob(jobID, fmt.Errorf("unknown job type: %s", jobSnapshot.Type))
	}
}

func (s *Server) failSmartMoneyJob(jobID string, err error) {
	_, _ = s.updateSmartMoneyJob(jobID, func(job *smartMoneyJob) {
		job.Status = jobStatusFailed
		if err != nil {
			job.Error = err.Error()
		} else {
			job.Error = "unknown error"
		}
	})
}

func (s *Server) completeSmartMoneyJob(jobID string, processed, stored int) {
	_, _ = s.updateSmartMoneyJob(jobID, func(job *smartMoneyJob) {
		job.Status = jobStatusDone
		job.Error = ""
		job.Processed = processed
		job.Stored = stored
	})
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

// tokenSmartMoneyHandler 抓取并存储指定 token 的聪明钱数据

func (s *Server) tokenSmartMoneyHandler(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		http.Error(w, "数据库未配置", http.StatusInternalServerError)
		return
	}

	tokenRefStr := strings.TrimSpace(chi.URLParam(r, "tokenRef"))
	if tokenRefStr == "" {
		http.Error(w, "token_ref 不能为空", http.StatusBadRequest)
		return
	}

	var identity database.TokenIdentity
	if strings.Contains(tokenRefStr, "-") {
		baseID, chain, err := splitTokenAndChain(tokenRefStr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		identity.TokenID = strings.TrimSpace(baseID)
		identity.Chain = strings.TrimSpace(chain)
		if identity.TokenID == "" || identity.Chain == "" {
			http.Error(w, "token_id 或 chain 不能为空", http.StatusBadRequest)
			return
		}
	} else {
		tokenRef, err := strconv.ParseInt(tokenRefStr, 10, 64)
		if err != nil || tokenRef <= 0 {
			http.Error(w, "token_ref 必须为正整数", http.StatusBadRequest)
			return
		}

		foundIdentity, found, err := s.db.GetTokenByID(r.Context(), tokenRef)
		if err != nil {
			log.Printf("查询 token 失败 (id=%d): %v", tokenRef, err)
			http.Error(w, "查询 token 失败", http.StatusInternalServerError)
			return
		}
		if !found {
			http.Error(w, "token 不存在", http.StatusNotFound)
			return
		}
		identity = foundIdentity
	}

	job := newSmartMoneyTokenJob(identity.TokenID, identity.Chain)
	s.enqueueSmartMoneyJob(job)

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(job.clone()); err != nil {
		log.Printf("编码响应失败: %v", err)
		http.Error(w, "响应编码失败", http.StatusInternalServerError)
	}
}

// chainSmartMoneyHandler 批量抓取指定链下所有 token 的聪明钱数据
func (s *Server) chainSmartMoneyHandler(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		http.Error(w, "数据库未配置", http.StatusInternalServerError)
		return
	}

	chain := strings.TrimSpace(chi.URLParam(r, "chain"))
	if chain == "" {
		http.Error(w, "chain 不能为空", http.StatusBadRequest)
		return
	}

	job := newSmartMoneyChainJob(chain)
	s.enqueueSmartMoneyJob(job)

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(job.clone()); err != nil {
		log.Printf("编码响应失败: %v", err)
		http.Error(w, "响应编码失败", http.StatusInternalServerError)
	}
}

func (s *Server) smartMoneyJobStatusHandler(w http.ResponseWriter, r *http.Request) {
	jobID := strings.TrimSpace(chi.URLParam(r, "jobID"))
	if jobID == "" {
		http.Error(w, "job_id 不能为空", http.StatusBadRequest)
		return
	}

	job, found := s.getSmartMoneyJob(jobID)
	if !found {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(job); err != nil {
		log.Printf("编码响应失败: %v", err)
		http.Error(w, "响应编码失败", http.StatusInternalServerError)
	}
}

func (s *Server) smartMoneyHoldersHandler(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		http.Error(w, "数据库未配置", http.StatusInternalServerError)
		return
	}

	chain := strings.TrimSpace(r.URL.Query().Get("chain"))

	records, err := s.db.SmartMoneyHolders(r.Context(), chain)
	if err != nil {
		log.Printf("查询聪明钱地址失败: %v", err)
		http.Error(w, "查询失败", http.StatusInternalServerError)
		return
	}

	holders := make([]map[string]string, 0, len(records))
	for _, record := range records {
		entry := map[string]string{
			"holder": record.Holder,
			"remark": record.Remark,
		}
		if chain == "" {
			entry["chain"] = record.Chain
		}
		holders = append(holders, entry)
	}

	resp := struct {
		Chain   string              `json:"chain,omitempty"`
		Holders []map[string]string `json:"holders"`
	}{
		Holders: holders,
	}
	if chain != "" {
		resp.Chain = chain
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("编码响应失败: %v", err)
		http.Error(w, "响应编码失败", http.StatusInternalServerError)
	}
}

func (s *Server) fetchAndStoreTokenSmartMoney(ctx context.Context, tokenID, chain string) (int, error) {
	tokenID = strings.TrimSpace(tokenID)
	chain = strings.TrimSpace(chain)
	if tokenID == "" || chain == "" {
		return 0, &requestError{
			status:  http.StatusBadRequest,
			message: "token_id 或 chain 不能为空",
		}
	}

	if s.fetcher == nil {
		return 0, &requestError{
			status:  http.StatusInternalServerError,
			message: "fetcher 未初始化",
		}
	}

	if s.db == nil {
		return 0, &requestError{
			status:  http.StatusInternalServerError,
			message: "数据库未配置",
		}
	}

	fullTokenID := fmt.Sprintf("%s-%s", tokenID, chain)
	holders, err := s.fetcher.FetchTokenSmartMoneyHolders(ctx, fullTokenID)
	if err != nil {
		return 0, &requestError{
			status:  http.StatusBadGateway,
			message: "上游请求失败",
			err:     err,
		}
	}

	dedup := make(map[string]database.TokenSmartMoneyHolderPayload, len(holders))
	for _, holder := range holders {
		address := strings.TrimSpace(holder.Holder)
		if address == "" {
			continue
		}

		holderChain := strings.TrimSpace(holder.Chain)
		if holderChain == "" {
			holderChain = chain
		}

		newTags := []byte("[]")
		if len(holder.NewTags) > 0 && string(holder.NewTags) != "null" {
			newTags = append([]byte(nil), holder.NewTags...)
		}

		remark := strings.TrimSpace(holder.Remark)

		key := holderChain + "|" + strings.ToLower(address)
		existing, ok := dedup[key]
		if ok {
			if remark == "" {
				remark = existing.Remark
			}
			// prefer non-empty tags (not strictly necessary since tags always [] defaults)
		}

		dedup[key] = database.TokenSmartMoneyHolderPayload{
			Holder:  address,
			Chain:   holderChain,
			Remark:  remark,
			NewTags: newTags,
		}
	}

	if len(dedup) == 0 {
		return 0, nil
	}

	payloads := make([]database.TokenSmartMoneyHolderPayload, 0, len(dedup))
	for _, payload := range dedup {
		payloads = append(payloads, payload)
	}

	if err := s.db.StoreSmartMoneyHolders(ctx, payloads); err != nil {
		return 0, &requestError{
			status:  http.StatusInternalServerError,
			message: "写入数据库失败",
			err:     err,
		}
	}

	return len(payloads), nil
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
// 成功状态码包括 0、1 和 200
func isSuccessStatus(status int) bool {
	return status == 0 || status == 1 || status == 200
}

func isPlaceholderNarrative(summary string) bool {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return true
	}

	placeholders := []string{
		"叙事正在生成中",
		"暂无叙事",
	}

	for _, prefix := range placeholders {
		if strings.HasPrefix(summary, prefix) {
			return true
		}
	}

	return false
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
