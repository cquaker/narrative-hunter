// fetcher 包 - 数据抓取模块
// 提供代币摘要和热门代币列表的抓取功能
package fetcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// API 端点常量定义
const (
	tokenSummaryURL          = "https://api.eskegs.com/v2api/token/v1/summary?token_id=%s"  // 代币摘要 API
	hotTokensURL             = "https://mayeas023.com/v2api/token/v1/homelist?category=hot" // 热门代币列表 API
	treasureListURLTemplate  = "https://mayeas023.com/v1api/v4/tokens/app/treasure/listv2?amm=&amount_15m_max=&amount_15m_min=&amount_max=&amount_min=10&category=tao&chain=AllChains&direction=&fdv_max=&fdv_min=&holder_max=&holder_min=&insider_balance_ratio_cur=60&liquid_max=&liquid_min=50&pageNO=%d&pageSize=20&risk_level=1&risk_score=55&rug_rate=0&rusher_max=&rusher_min=&sort=target_tx_volume_u_24h&sort_dir=desc&updated_interval=1440&volum_max=&volum_min=20"
	chainInsightNarrativeURL = "https://plugin.chaininsight.vip/api/v0/util/query/analyze_token_narrative"
)

// 默认 HTTP 请求头配置
var defaultHeaders = map[string]string{
	"Accept":           "*/*",                                                 // 接受任意内容类型
	"X-Auth":           "b0767b0813101f023ec0c341ad239d9b1761462318553821509", // 认证令牌
	"Ave-Udid":         "779F266B-0E17-481E-BAE8-4B92A4B4193B",                // 设备唯一标识
	"App-Version-Name": "2.1.2",                                               // 应用版本名称
	"Accept-Language":  "zh-CN,zh-Hans;q=0.9",                                 // 接受的语言
	"Ave-Platform":     "ios_meme_tracker",                                    // 平台标识
	"User-Agent":       "MemeTracker/21 CFNetwork/3860.100.1 Darwin/25.0.0",   // 用户代理
	"lang":             "cn",                                                  // 语言设置
	"Connection":       "keep-alive",                                          // 保持连接
	"lang-zone":        "zh-cn",                                               // 语言区域
	"content":          "application/x-www-form-urlencoded; charset=utf-8",    // 内容类型
	"Content-Type":     "application/json",                                    // 内容类型
}

// chaininsight 请求头配置
var chainInsightHeaders = map[string]string{
	"Accept":                      "*/*",
	"Client-Source":               "plugin",
	"Source-Web":                  "gmgn.ai",
	"Plugin-Version":              "0.7.2",
	"Access-Control-Allow-Origin": "*",
	"User-Agent":                  "narrative-hunter/1.0",
	"Accept-Language":             "zh-CN,zh;q=0.9",
	"Content-Type":                "application/json",
	"Origin":                      "https://gmgn.ai",
}

// Client HTTP 客户端结构体
// 封装了用于 API 请求的 HTTP 客户端
type Client struct {
	httpClient *http.Client // HTTP 客户端实例
}

// NewClient 创建新的抓取客户端
// 如果未提供 HTTP 客户端，则使用默认客户端
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	return &Client{
		httpClient: httpClient,
	}
}

// FetchTokenSummary 获取指定代币的摘要信息
// ctx: 上下文，tokenID: 代币ID
// 返回: 响应体数据和可能的错误
func (c *Client) FetchTokenSummary(ctx context.Context, tokenID string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(tokenSummaryURL, tokenID), nil)
	if err != nil {
		return nil, err
	}

	applyDefaultHeaders(req)
	req.Host = "api.eskegs.com"

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回异常状态码: %d", resp.StatusCode)
	}

	return body, nil
}

// FetchTokenNarrative 获取链洞察叙事数据
// ctx: 上下文，tokenID: 代币ID（token-chain）
func (c *Client) FetchTokenNarrative(ctx context.Context, tokenID string) ([]byte, error) {
	contractAddress, chain, err := splitTokenAndChain(tokenID)
	if err != nil {
		return nil, err
	}

	requestPayload := struct {
		ContractAddress string `json:"contractAddress"`
		Chain           string `json:"chain"`
	}{
		ContractAddress: contractAddress,
		Chain:           normalizeChain(chain),
	}

	requestBody, err := json.Marshal(requestPayload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chainInsightNarrativeURL, bytes.NewReader(requestBody))
	if err != nil {
		return nil, err
	}

	applyChainInsightHeaders(req)
	req.Host = "plugin.chaininsight.vip"

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	// 检查响应状态码
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回异常状态码: %d, body: %s", resp.StatusCode, string(body))
	}

	return body, nil
}

// FetchHotTokens 获取热门代币列表
// ctx: 上下文
// 返回: 响应体数据和可能的错误
func (c *Client) FetchHotTokens(ctx context.Context) ([]byte, error) {
	// 创建 HTTP 请求
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hotTokensURL, nil)
	if err != nil {
		return nil, err
	}

	// 应用默认请求头并设置主机
	applyDefaultHeaders(req)
	req.Host = "mayeas023.com"

	// 发送请求
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// 检查响应状态码
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回异常状态码: %d", resp.StatusCode)
	}

	// 读取响应体
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return body, nil
}

// FetchTreasureList 获取宝藏列表页面数据
// ctx: 上下文，page: 页码（从 1 开始）
// 返回: 响应体数据和可能的错误
func (c *Client) FetchTreasureList(ctx context.Context, page int) ([]byte, error) {
	if page < 1 {
		return nil, fmt.Errorf("页码必须大于等于 1")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(treasureListURLTemplate, page), nil)
	if err != nil {
		return nil, err
	}

	applyDefaultHeaders(req)
	req.Host = "mayeas023.com"

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回异常状态码: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return body, nil
}

// applyDefaultHeaders 应用默认的 HTTP 请求头
// req: 要设置请求头的 HTTP 请求对象
func applyDefaultHeaders(req *http.Request) {
	for k, v := range defaultHeaders {
		req.Header.Set(k, v)
	}
}

func applyChainInsightHeaders(req *http.Request) {
	for k, v := range chainInsightHeaders {
		req.Header.Set(k, v)
	}
}

func splitTokenAndChain(tokenID string) (string, string, error) {
	idx := strings.LastIndex(tokenID, "-")
	if idx <= 0 || idx == len(tokenID)-1 {
		return "", "", fmt.Errorf("token_id 格式不正确，应包含链标识")
	}

	contract := strings.TrimSpace(tokenID[:idx])
	chain := strings.TrimSpace(tokenID[idx+1:])
	if contract == "" || chain == "" {
		return "", "", fmt.Errorf("token_id 格式不正确，应包含链标识")
	}

	return contract, chain, nil
}

func normalizeChain(chain string) string {
	norm := strings.ToLower(strings.TrimSpace(chain))
	switch norm {
	case "eth", "ethereum", "eth-mainnet":
		return "ethereum"
	case "sol", "solana":
		return "solana"
	case "bsc", "bnb", "bnbchain", "binance-smart-chain":
		return "bsc"
	case "arb", "arbitrum", "arbitrum-one":
		return "arbitrum"
	case "op", "optimism":
		return "optimism"
	case "base":
		return "base"
	case "avax", "avalanche":
		return "avax"
	default:
		return norm
	}
}
