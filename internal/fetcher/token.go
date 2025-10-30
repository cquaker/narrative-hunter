package fetcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

const (
	tokenSummaryURL = "https://api.eskegs.com/v2api/token/v1/summary?token_id=%s"
	hotTokensURL    = "https://mayeas023.com/v2api/token/v1/homelist?category=hot"
)

var defaultHeaders = map[string]string{
	"Accept":           "*/*",
	"X-Auth":           "b0767b0813101f023ec0c341ad239d9b1761462318553821509",
	"Ave-Udid":         "779F266B-0E17-481E-BAE8-4B92A4B4193B",
	"App-Version-Name": "2.1.2",
	"Accept-Language":  "zh-CN,zh-Hans;q=0.9",
	"Ave-Platform":     "ios_meme_tracker",
	"User-Agent":       "MemeTracker/21 CFNetwork/3860.100.1 Darwin/25.0.0",
	"lang":             "cn",
	"Connection":       "keep-alive",
	"lang-zone":        "zh-cn",
	"content":          "application/x-www-form-urlencoded; charset=utf-8",
	"Content-Type":     "application/json",
}

type Client struct {
	httpClient *http.Client
}

func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	return &Client{
		httpClient: httpClient,
	}
}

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

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回异常状态码: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return body, nil
}

func (c *Client) FetchHotTokens(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hotTokensURL, nil)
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

func applyDefaultHeaders(req *http.Request) {
	for k, v := range defaultHeaders {
		req.Header.Set(k, v)
	}
}
