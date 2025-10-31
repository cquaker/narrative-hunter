// server 包错误处理模块
// 定义服务器端的错误类型和处理方法
package server

import (
	"fmt"
)

// requestError 请求错误结构体
// 封装 HTTP 请求处理过程中出现的错误信息
type requestError struct {
	status  int    // HTTP 状态码
	message string // 错误消息
	err     error  // 原始错误
}

// Error 实现 error 接口
// 返回格式化的错误消息
func (e *requestError) Error() string {
	if e.err == nil {
		return e.message
	}

	return fmt.Sprintf("%s: %v", e.message, e.err)
}

// Unwrap 实现 errors.Unwrap 接口
// 返回原始错误，支持错误链
func (e *requestError) Unwrap() error {
	return e.err
}

// Status 返回 HTTP 状态码
func (e *requestError) Status() int {
	return e.status
}

// Message 返回错误消息
func (e *requestError) Message() string {
	return e.message
}
