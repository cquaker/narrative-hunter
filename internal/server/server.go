// server 包服务器模块
// 提供 HTTP 服务器的创建、配置和管理功能
package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	_ "github.com/joho/godotenv/autoload"

	"narrative-hunter/internal/database"
	"narrative-hunter/internal/fetcher"
)

// 默认热门代币刷新间隔
const defaultHotRefreshInterval = 30 * time.Minute

// Server 服务器结构体
// 封装 HTTP 服务器的所有组件和配置
type Server struct {
	port int // 服务器端口

	db      database.Service // 数据库服务
	fetcher *fetcher.Client  // 数据抓取客户端

	hotRefreshInterval time.Duration      // 热门代币刷新间隔
	backgroundCancel   context.CancelFunc // 后台任务取消函数
	backgroundWG       sync.WaitGroup     // 后台任务等待组

	smartMoneyJobsMu   sync.RWMutex
	smartMoneyJobs     map[string]*smartMoneyJob
	smartMoneyJobQueue chan string
	smartMoneyJobInit  sync.Once
}

// NewServer 创建新的 HTTP 服务器实例
// 初始化所有必需的组件，包括数据库连接、抓取客户端和后台任务
func NewServer() *http.Server {
	port, _ := strconv.Atoi(os.Getenv("PORT"))
	if port == 0 {
		port = 8080 // 默认端口
	}

	log.Printf("🏗️  正在初始化服务器...")
	log.Printf("📌 端口: %d", port)

	// 创建服务器实现实例
	serverImpl := &Server{
		port:               port,
		db:                 database.New(),
		fetcher:            fetcher.NewClient(nil),
		hotRefreshInterval: loadHotRefreshInterval(),
	}

	log.Printf("🔗 数据库服务已初始化")
	log.Printf("🕷️  数据抓取客户端已初始化")
	log.Printf("⏰ 热榜刷新间隔: %v", serverImpl.hotRefreshInterval)

	// 启动后台任务
	log.Printf("🚀 正在启动后台任务...")
	ctx, cancel := context.WithCancel(context.Background())
	serverImpl.backgroundCancel = cancel
	serverImpl.backgroundWG.Add(1)
	go serverImpl.runHotTokenLoop(ctx)
	serverImpl.startSmartMoneyWorker(ctx)

	// 配置 HTTP 服务器
	server := &http.Server{
		Addr:         fmt.Sprintf(":%d", serverImpl.port),
		Handler:      serverImpl.RegisterRoutes(),
		IdleTimeout:  time.Minute,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	log.Printf("🌐 HTTP 服务器配置完成，地址: %s", server.Addr)

	// 注册关闭回调
	server.RegisterOnShutdown(func() {
		log.Printf("🔄 服务器关闭中，正在停止后台任务...")
		serverImpl.shutdownBackgroundWorkers()
		log.Printf("✅ 后台任务已停止")
	})

	log.Printf("🎉 服务器初始化完成！")

	return server
}

// loadHotRefreshInterval 加载热门代币刷新间隔配置
// 从环境变量中读取配置，如果无效则使用默认值
func loadHotRefreshInterval() time.Duration {
	raw := os.Getenv("HOT_REFRESH_INTERVAL")
	if raw == "" {
		log.Printf("⚙️  使用默认热榜刷新间隔: %v", defaultHotRefreshInterval)
		return defaultHotRefreshInterval
	}

	if duration, err := time.ParseDuration(raw); err == nil && duration > 0 {
		log.Printf("⚙️  使用自定义热榜刷新间隔: %v (来源: 环境变量 HOT_REFRESH_INTERVAL)", duration)
		return duration
	}

	log.Printf("⚠️  环境变量 HOT_REFRESH_INTERVAL=%s 格式无效，使用默认值: %v", raw, defaultHotRefreshInterval)
	return defaultHotRefreshInterval
}

// shutdownBackgroundWorkers 关闭后台工作进程
// 取消所有后台任务并等待它们完成
func (s *Server) shutdownBackgroundWorkers() {
	if s.backgroundCancel != nil {
		s.backgroundCancel()
	}
	s.backgroundWG.Wait()
}

func (s *Server) startSmartMoneyWorker(ctx context.Context) {
	s.smartMoneyJobInit.Do(func() {
		if s.smartMoneyJobs == nil {
			s.smartMoneyJobs = make(map[string]*smartMoneyJob)
		}
		if s.smartMoneyJobQueue == nil {
			s.smartMoneyJobQueue = make(chan string, 64)
		}
		s.backgroundWG.Add(1)
		go s.runSmartMoneyWorker(ctx)
	})
}
