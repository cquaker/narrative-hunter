// server 包自动更新模块
// 提供热门代币和代币摘要的自动抓取与更新功能
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"narrative-hunter/internal/database"
)

// 请求超时常量定义
const (
	hotRequestTimeout        = 15 * time.Second // 热门代币请求超时时间
	summaryRequestTimeout    = 20 * time.Second // 代币摘要请求超时时间
	summaryRetryLookback     = 24 * time.Hour   // 摘要重试回溯窗口
	treasureListTotalTimeout = 60 * time.Second // 列表抓取整体超时时间
	treasureListPageTimeout  = 6 * time.Second  // 单页抓取超时时间
	treasureListMaxPage      = 20               // 抓取页数上限
)

// runHotTokenLoop 运行热门代币自动刷新循环
// ctx: 上下文，用于控制循环的生命周期
func (s *Server) runHotTokenLoop(ctx context.Context) {
	defer s.backgroundWG.Done()

	// 检查抓取器是否已初始化
	if s.fetcher == nil {
		log.Printf("热榜自循环未启动: fetcher 未初始化")
		return
	}

	log.Printf("🚀 热榜自动更新服务已启动，刷新间隔: %v", s.hotRefreshInterval)

	// 立即执行一次，避免首次等待
	log.Printf("📊 执行首次热榜数据同步...")
	s.syncHotTokens(ctx)

	// 创建定时器
	ticker := time.NewTicker(s.hotRefreshInterval)
	defer ticker.Stop()

	// 主循环
	for {
		select {
		case <-ctx.Done():
			log.Printf("🛑 热榜自动更新服务已停止")
			return // 上下文取消时退出
		case <-ticker.C:
			log.Printf("📊 开始执行定时热榜数据同步...")
			s.syncHotTokens(ctx) // 定时同步热门代币
		}
	}
}

// syncHotTokens 同步热门代币数据
// 从上游 API 获取热门代币并存储到数据库，然后确保每个代币都有摘要信息
func (s *Server) syncHotTokens(ctx context.Context) {
	// 检查上下文是否已取消
	if ctx.Err() != nil {
		return
	}

	log.Printf("🌐 正在从上游 API 获取热门代币数据...")

	// 创建带超时的上下文获取热门代币
	hotCtx, cancel := context.WithTimeout(ctx, hotRequestTimeout)
	tokenIdentities, _, err := s.fetchHotTokensAndStore(hotCtx)
	cancel()
	if err != nil {
		log.Printf("❌ 热榜自动刷新失败: %v", err)
		return
	}

	// 如果没有获取到代币数据，直接返回
	if len(tokenIdentities) == 0 {
		log.Printf("⚠️  未获取到任何热门代币数据")
		return
	}

	log.Printf("✅ 成功获取到 %d 个热门代币", len(tokenIdentities))

	listCtx, cancelList := context.WithTimeout(ctx, treasureListTotalTimeout)
	listTokens, listErr := s.fetchTreasureListAndStore(listCtx)
	cancelList()
	if listErr != nil && !errors.Is(listErr, context.Canceled) && !errors.Is(listErr, context.DeadlineExceeded) {
		if reqErr, ok := extractRequestError(listErr); ok {
			if reqErr.err != nil {
				log.Printf("❌ 列表页抓取失败: %v", reqErr.err)
			} else {
				log.Printf("❌ 列表页抓取失败: %s", reqErr.message)
			}
		} else {
			log.Printf("❌ 列表页抓取失败: %v", listErr)
		}
	}
	if len(listTokens) > 0 {
		tokenIdentities = mergeTokenIdentities(tokenIdentities, listTokens)
		log.Printf("📚 已同步额外 %d 个列表页面代币", len(listTokens))
	}

	// 确保每个代币都有摘要信息
	s.ensureTokenSummaries(ctx, tokenIdentities)

	// 尝试重试最近抓取但摘要仍为空的代币
	s.retryEmptySummaries(ctx)
}

// ensureTokenSummaries 确保代币摘要信息的完整性
// 检查每个代币是否有摘要信息，如果没有则自动抓取
func (s *Server) ensureTokenSummaries(ctx context.Context, tokens []database.TokenIdentity) {
	// 检查数据库是否已配置
	if s.db == nil {
		log.Printf("⚠️  数据库未配置，无法补全 token 摘要")
		return
	}

	log.Printf("🔍 开始检查代币摘要完整性，共需检查 %d 个代币", len(tokens))

	processedCount := 0
	newSummariesCount := 0

	// 遍历每个代币，检查摘要信息
	for _, token := range tokens {
		select {
		case <-ctx.Done():
			return // 上下文取消时退出
		default:
		}

		// 跳过无效的代币数据
		if token.TokenID == "" || token.Chain == "" {
			continue
		}

		processedCount++

		// 检查是否已有摘要信息
		checkCtx, cancelCheck := context.WithTimeout(ctx, summaryRequestTimeout)
		cached, found, err := s.db.LatestTokenSummary(checkCtx, token.TokenID, token.Chain)
		cancelCheck()
		if err != nil {
			log.Printf("❌ 检测 token 摘要失败 (%s-%s): %v", token.TokenID, token.Chain, err)
			continue
		}
		needsRefresh := !found
		fetchReason := "缺少摘要"
		if found {
			cachedSummary := ""
			if cached != nil {
				cachedSummary = strings.TrimSpace(cached.Summary)
			}
			if isSuccessStatus(cached.Status) && cachedSummary != "" && !isPlaceholderNarrative(cachedSummary) {
				continue // 已有有效摘要，跳过
			}

			log.Printf("🔄 代币 %s-%s 当前摘要为空或占位内容，尝试重新抓取", token.TokenID, token.Chain)
			needsRefresh = true
			fetchReason = "摘要为空或占位"
		}

		if !needsRefresh {
			continue
		}

		log.Printf("📝 代币 %s-%s %s，正在自动抓取...", token.TokenID, token.Chain, fetchReason)
		newSummariesCount++

		// 没有摘要则自动抓取
		fetchCtx, cancelFetch := context.WithTimeout(ctx, summaryRequestTimeout)
		if _, err := s.fetchAndStoreTokenSummary(fetchCtx, token.TokenID, token.Chain); err != nil {
			log.Printf("❌ 自动抓取 token 摘要失败 (%s-%s): %v", token.TokenID, token.Chain, err)
		} else {
			log.Printf("✅ 成功抓取代币 %s-%s 的摘要", token.TokenID, token.Chain)
		}
		cancelFetch()
	}

	log.Printf("🎉 代币摘要检查完成，处理了 %d 个代币，新增了 %d 个摘要", processedCount, newSummariesCount)
}

func (s *Server) fetchAndStoreTokenSummary(ctx context.Context, tokenID, chain string) ([]byte, error) {
	if tokenID == "" || chain == "" {
		return nil, &requestError{
			status:  http.StatusBadRequest,
			message: "token_id 不完整",
		}
	}

	if s.fetcher == nil {
		return nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "fetcher 未初始化",
		}
	}

	if s.db == nil {
		return nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "数据库未配置",
		}
	}

	fullTokenID := tokenID + "-" + chain
	summaryData, summaryErr := s.fetcher.FetchTokenSummary(ctx, fullTokenID)
	if summaryErr == nil {
		var summaryResp tokenSummaryResponse
		if err := json.Unmarshal(summaryData, &summaryResp); err == nil {
			payload, isNarrative := summaryResp.toPayload(summaryData)
			summaryText := strings.TrimSpace(payload.Summary)
			isPlaceholder := isPlaceholderNarrative(summaryText)
			if !isNarrative && isSuccessStatus(payload.Status) && summaryText != "" && !isPlaceholder {
				if err := s.db.StoreTokenSummary(ctx, tokenID, chain, payload); err != nil {
					return nil, &requestError{
						status:  http.StatusInternalServerError,
						message: "写入数据库失败",
						err:     err,
					}
				}

				log.Printf("🧾 代币 %s-%s 摘要来自 summary 接口，状态码: %d", tokenID, chain, payload.Status)
				return summaryData, nil
			}

			log.Printf("ℹ️ 代币 %s-%s summary 接口未命中，isNarrative=%t status=%d summary长度=%d 占位=%t", tokenID, chain, isNarrative, payload.Status, len(summaryText), isPlaceholder)
		} else {
			log.Printf("⚠️ 代币 %s-%s summary 接口响应解析失败: %v", tokenID, chain, err)
		}
	} else {
		log.Printf("⚠️ 代币 %s-%s summary 接口请求失败: %v", tokenID, chain, summaryErr)
	}

	narrativeData, err := s.fetcher.FetchTokenNarrative(ctx, fullTokenID)
	if err != nil {
		return nil, &requestError{
			status:  http.StatusBadGateway,
			message: "上游请求失败",
			err:     err,
		}
	}

	var narrativeResp tokenSummaryResponse
	if err := json.Unmarshal(narrativeData, &narrativeResp); err != nil {
		return nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "解析上游响应失败",
			err:     err,
		}
	}

	payload, isNarrative := narrativeResp.toPayload(narrativeData)
	narrativeText := strings.TrimSpace(payload.Summary)
	if !isNarrative || narrativeText == "" || isPlaceholderNarrative(narrativeText) {
		return nil, &requestError{
			status:  http.StatusBadGateway,
			message: "上游请求失败",
			err:     errors.New("chaininsight narrative empty"),
		}
	}

	if err := s.db.StoreTokenSummary(ctx, tokenID, chain, payload); err != nil {
		return nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "写入数据库失败",
			err:     err,
		}
	}

	return narrativeData, nil
}

// retryEmptySummaries 重试最近抓取但摘要为空的代币
func (s *Server) retryEmptySummaries(ctx context.Context) {
	if s.db == nil {
		log.Printf("⚠️  数据库未配置，无法重试空摘要")
		return
	}

	lookback := time.Now().Add(-summaryRetryLookback)
	queryCtx, cancel := context.WithTimeout(ctx, summaryRequestTimeout)
	tokens, err := s.db.TokensWithEmptySummary(queryCtx, lookback)
	cancel()
	if err != nil {
		log.Printf("❌ 扫描空摘要失败: %v", err)
		return
	}

	if len(tokens) == 0 {
		log.Printf("✅ 最近 %v 内未发现需要重试的空摘要", summaryRetryLookback)
		return
	}

	log.Printf("🔁 发现 %d 个最近 %v 仍为空摘要的代币，准备重试抓取", len(tokens), summaryRetryLookback)

	for _, token := range tokens {
		select {
		case <-ctx.Done():
			log.Printf("⏹️  空摘要重试中断，剩余任务未完成")
			return
		default:
		}

		if token.TokenID == "" || token.Chain == "" {
			continue
		}

		fetchCtx, cancelFetch := context.WithTimeout(ctx, summaryRequestTimeout)
		if _, err := s.fetchAndStoreTokenSummary(fetchCtx, token.TokenID, token.Chain); err != nil {
			log.Printf("❌ 重试抓取 token 摘要失败 (%s-%s): %v", token.TokenID, token.Chain, err)
		} else {
			log.Printf("✅ 重试抓取成功 (%s-%s)", token.TokenID, token.Chain)
		}
		cancelFetch()
	}
}

func (s *Server) fetchHotTokensAndStore(ctx context.Context) ([]database.TokenIdentity, []byte, error) {
	if s.fetcher == nil {
		return nil, nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "fetcher 未初始化",
		}
	}

	data, err := s.fetcher.FetchHotTokens(ctx)
	if err != nil {
		return nil, nil, &requestError{
			status:  http.StatusBadGateway,
			message: "上游请求失败",
			err:     err,
		}
	}

	tokenIdentities, err := parseHotTokenPayload(data)
	if err != nil {
		return nil, nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "解析上游响应失败",
			err:     err,
		}
	}

	if len(tokenIdentities) == 0 {
		return tokenIdentities, data, nil
	}

	if err := s.storeHotTokenIdentities(ctx, tokenIdentities); err != nil {
		return nil, nil, err
	}

	return tokenIdentities, data, nil
}

func (s *Server) fetchTreasureListAndStore(ctx context.Context) ([]database.TokenIdentity, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	if s.fetcher == nil {
		return nil, &requestError{
			status:  http.StatusInternalServerError,
			message: "fetcher 未初始化",
		}
	}

	allTokens := make([]database.TokenIdentity, 0, treasureListMaxPage*2)

	for page := 1; page <= treasureListMaxPage; page++ {
		select {
		case <-ctx.Done():
			return allTokens, ctx.Err()
		default:
		}

		pageCtx, cancelPage := context.WithTimeout(ctx, treasureListPageTimeout)
		data, err := s.fetcher.FetchTreasureList(pageCtx, page)
		cancelPage()
		if err != nil {
			return allTokens, &requestError{
				status:  http.StatusBadGateway,
				message: "上游请求失败",
				err:     fmt.Errorf("fetch treasure list page %d: %w", page, err),
			}
		}

		pageTokens, err := parseTreasureListPayload(data)
		if err != nil {
			return allTokens, &requestError{
				status:  http.StatusInternalServerError,
				message: "解析上游响应失败",
				err:     fmt.Errorf("parse treasure list page %d: %w", page, err),
			}
		}

		if len(pageTokens) == 0 {
			continue
		}

		if err := s.storeHotTokenIdentities(ctx, pageTokens); err != nil {
			return mergeTokenIdentities(allTokens, pageTokens), err
		}

		allTokens = mergeTokenIdentities(allTokens, pageTokens)
	}

	return allTokens, nil
}

func (s *Server) storeHotTokenIdentities(ctx context.Context, tokens []database.TokenIdentity) error {
	if s.db == nil {
		return &requestError{
			status:  http.StatusInternalServerError,
			message: "数据库未配置",
		}
	}

	if err := s.db.StoreTokens(ctx, tokens); err != nil {
		return &requestError{
			status:  http.StatusInternalServerError,
			message: "写入数据库失败",
			err:     err,
		}
	}

	return nil
}

func parseHotTokenPayload(data []byte) ([]database.TokenIdentity, error) {
	var parsed hotTokensResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}

	return parsed.tokenIdentities()
}

type treasureListResponse struct {
	Data []treasureListEntry `json:"data"`
}

type treasureListEntry struct {
	TargetToken  string `json:"target_token"`
	Chain        string `json:"chain"`
	Token1Symbol string `json:"token1_symbol"`
}

func parseTreasureListPayload(data []byte) ([]database.TokenIdentity, error) {
	if len(data) == 0 {
		return nil, nil
	}

	var parsed treasureListResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}

	if len(parsed.Data) == 0 {
		return nil, nil
	}

	tokens := make([]database.TokenIdentity, 0, len(parsed.Data))
	for _, entry := range parsed.Data {
		tokenID := strings.TrimSpace(entry.TargetToken)
		chain := strings.TrimSpace(entry.Chain)
		symbol := strings.TrimSpace(entry.Token1Symbol)

		if tokenID == "" || chain == "" {
			continue
		}

		tokens = append(tokens, database.TokenIdentity{
			TokenID: tokenID,
			Chain:   chain,
			Symbol:  symbol,
		})
	}

	return tokens, nil
}

func mergeTokenIdentities(primary, extra []database.TokenIdentity) []database.TokenIdentity {
	if len(extra) == 0 {
		return primary
	}

	if len(primary) == 0 {
		return append([]database.TokenIdentity(nil), extra...)
	}

	index := make(map[string]int, len(primary))
	for i, token := range primary {
		key := token.TokenID + "|" + token.Chain
		index[key] = i
	}

	for _, token := range extra {
		if token.TokenID == "" || token.Chain == "" {
			continue
		}

		key := token.TokenID + "|" + token.Chain
		if idx, ok := index[key]; ok {
			if primary[idx].Symbol == "" && token.Symbol != "" {
				primary[idx].Symbol = token.Symbol
			}
			continue
		}

		index[key] = len(primary)
		primary = append(primary, token)
	}

	return primary
}

func extractRequestError(err error) (*requestError, bool) {
	var reqErr *requestError
	if err == nil {
		return nil, false
	}

	if errors.As(err, &reqErr) {
		return reqErr, true
	}

	return nil, false
}
