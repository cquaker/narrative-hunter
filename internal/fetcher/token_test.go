// fetcher 包测试文件
// 测试代币摘要和热门代币列表的抓取功能
package fetcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// roundTripFunc 函数类型，用于模拟 HTTP RoundTripper
// 在测试中用于模拟 HTTP 请求和响应
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip 实现 RoundTripper 接口
// 执行传入的函数并返回其结果
func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestClientFetchTokenSummary(t *testing.T) {
	expected := `{"status":0,"msg":"ok"}`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet {
				t.Fatalf("期望使用 GET 方法, 实际为 %s", req.Method)
			}
			if req.URL.String() != fmt.Sprintf(tokenSummaryURL, "abc-eth") {
				t.Fatalf("请求 URL 不符合预期: %s", req.URL.String())
			}

			if req.Host != "api.eskegs.com" {
				t.Fatalf("期望 Host 为 api.eskegs.com, 实际为 %s", req.Host)
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(expected)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := NewClient(httpClient)
	body, err := client.FetchTokenSummary(context.Background(), "abc-eth")
	if err != nil {
		t.Fatalf("FetchTokenSummary 返回错误: %v", err)
	}

	if string(body) != expected {
		t.Fatalf("期望响应 %s, 实际为 %s", expected, string(body))
	}
}

func TestClientFetchTokenNarrative(t *testing.T) {
	expected := `{"code":0,"msg":"ok"}`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodPost {
				t.Fatalf("期望使用 POST 方法, 实际为 %s", req.Method)
			}
			if req.URL.String() != chainInsightNarrativeURL {
				t.Fatalf("请求 URL 不符合预期: %s", req.URL.String())
			}

			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("读取请求体失败: %v", err)
			}
			expectedBody := `{"contractAddress":"abc","chain":"ethereum"}`
			if string(body) != expectedBody {
				t.Fatalf("请求体不符合预期: %s", string(body))
			}

			if ct := req.Header.Get("Content-Type"); ct != "application/json" {
				t.Fatalf("期望 Content-Type 为 application/json, 实际为 %s", ct)
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(expected)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := NewClient(httpClient)
	body, err := client.FetchTokenNarrative(context.Background(), "abc-eth")
	if err != nil {
		t.Fatalf("FetchTokenNarrative 返回错误: %v", err)
	}

	if string(body) != expected {
		t.Fatalf("期望响应 %s, 实际为 %s", expected, string(body))
	}
}

// TestClientFetchHotTokens 测试获取热门代币列表功能
// 验证客户端能够正确发送 HTTP GET 请求并返回预期响应
func TestClientFetchHotTokens(t *testing.T) {
	expected := `{"data":[]}` // 预期的响应数据

	// 创建模拟 HTTP 客户端
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			// 验证请求方法
			if req.Method != http.MethodGet {
				t.Fatalf("期望使用 GET 方法, 实际为 %s", req.Method)
			}
			// 验证请求 URL
			if req.URL.String() != hotTokensURL {
				t.Fatalf("请求 URL 不符合预期: %s", req.URL.String())
			}
			// 验证请求头
			for header := range defaultHeaders {
				if req.Header.Get(header) == "" {
					t.Fatalf("缺少必要请求头: %s", header)
				}
			}

			// 返回模拟响应
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(expected)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	// 创建客户端并发起请求
	client := NewClient(httpClient)
	body, err := client.FetchHotTokens(context.Background())
	if err != nil {
		t.Fatalf("FetchHotTokens 返回错误: %v", err)
	}

	// 验证响应内容
	if string(body) != expected {
		t.Fatalf("期望响应 %s, 实际为 %s", expected, string(body))
	}
}

// TestClientFetchHotTokensNon200 测试非 200 状态码的错误处理
// 验证当 API 返回非 200 状态码时，客户端能够正确返回错误
func TestClientFetchHotTokensNon200(t *testing.T) {
	// 创建模拟 HTTP 客户端，返回非 200 状态码
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway, // 返回 502 错误
				Body:       io.NopCloser(strings.NewReader("err")),
				Header:     make(http.Header),
			}, nil
		}),
	}

	// 创建客户端并发起请求
	client := NewClient(httpClient)
	if _, err := client.FetchHotTokens(context.Background()); err == nil {
		t.Fatalf("期望在非 200 状态码时返回错误")
	}
}

func TestClientFetchTreasureList(t *testing.T) {
	expected := `{"data":[{"target_token":"0xabc","chain":"eth","token1_symbol":"ABC"}]}`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet {
				t.Fatalf("期望使用 GET 方法, 实际为 %s", req.Method)
			}
			wantURL := fmt.Sprintf(treasureListURLTemplate, 3)
			if req.URL.String() != wantURL {
				t.Fatalf("请求 URL 不符合预期: %s", req.URL.String())
			}
			if req.Host != "mayeas023.com" {
				t.Fatalf("期望 Host 为 mayeas023.com, 实际为 %s", req.Host)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(expected)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := NewClient(httpClient)
	body, err := client.FetchTreasureList(context.Background(), 3)
	if err != nil {
		t.Fatalf("FetchTreasureList 返回错误: %v", err)
	}

	if string(body) != expected {
		t.Fatalf("期望响应 %s, 实际为 %s", expected, string(body))
	}
}

func TestClientFetchTreasureListNon200(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(strings.NewReader("err")),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := NewClient(httpClient)
	if _, err := client.FetchTreasureList(context.Background(), 1); err == nil {
		t.Fatalf("期望在非 200 状态码时返回错误")
	}
}
