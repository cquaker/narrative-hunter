// narrative-hunter API 服务主程序
// 提供 Web API 服务，用于叙事抓取和管理
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"narrative-hunter/internal/server"
)

// gracefulShutdown 优雅关闭 HTTP 服务器
// 监听系统的中断信号（SIGINT, SIGTERM），确保服务器在关闭前完成当前处理的请求
// apiServer: 要关闭的 HTTP 服务器
// done: 用于通知主协程关闭完成的通道
func gracefulShutdown(apiServer *http.Server, done chan bool) {
	// 创建监听操作系统中断信号的上下文
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 等待接收中断信号
	<-ctx.Done()

	log.Printf("🛑 接收到关闭信号，正在优雅关闭服务器...")
	log.Printf("⏰ 服务器将在 5 秒内完成当前请求处理")
	log.Printf("💡 再次按 Ctrl+C 可强制关闭")
	stop() // 允许再次按 Ctrl+C 强制关闭

	// 创建超时上下文，通知服务器有 5 秒时间完成当前正在处理的请求
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := apiServer.Shutdown(ctx); err != nil {
		log.Printf("❌ 服务器强制关闭: %v", err)
	} else {
		log.Printf("✅ 服务器已优雅关闭")
	}

	log.Printf("👋 服务器进程退出")

	// 通知主协程关闭已完成
	done <- true
}

// main 主函数，程序的入口点
// 创建并启动 HTTP 服务器，同时设置优雅关闭机制
func main() {
	log.Printf("🎯 Narrative Hunter API 服务启动中...")

	// 创建新的服务器实例
	server := server.NewServer()

	// 创建用于通知关闭完成的通道
	done := make(chan bool, 1)

	// 在单独的协程中运行优雅关闭处理
	go gracefulShutdown(server, done)

	log.Printf("🚀 正在启动 HTTP 服务器...")
	log.Printf("📡 服务地址: %s", server.Addr)
	log.Printf("💡 提示: 按 Ctrl+C 可优雅关闭服务器")

	// 启动 HTTP 服务器
	err := server.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		panic(fmt.Sprintf("http server error: %s", err))
	}

	// 等待优雅关闭完成
	<-done
	log.Printf("👋 Narrative Hunter API 服务已完全关闭")
}
