// database 包测试文件
// 使用 testcontainers 进行数据库集成测试
package database

import (
	"context"
	"log"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// mustStartPostgresContainer 启动 PostgreSQL 测试容器
// 使用 testcontainers 启动一个 PostgreSQL 容器用于集成测试
// 返回容器终止函数和可能的错误
func mustStartPostgresContainer() (func(context.Context, ...testcontainers.TerminateOption) error, error) {
	var (
		dbName = "database" // 数据库名称
		dbPwd  = "password" // 数据库密码
		dbUser = "user"     // 数据库用户名
	)

	// 启动 PostgreSQL 容器
	dbContainer, err := postgres.Run(
		context.Background(),
		"postgres:latest",
		postgres.WithDatabase(dbName),
		postgres.WithUsername(dbUser),
		postgres.WithPassword(dbPwd),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(5*time.Second)),
	)
	if err != nil {
		return nil, err
	}

	// 更新全局数据库配置变量
	database = dbName
	password = dbPwd
	username = dbUser

	// 获取容器主机地址
	dbHost, err := dbContainer.Host(context.Background())
	if err != nil {
		return dbContainer.Terminate, err
	}

	// 获取容器映射的端口
	dbPort, err := dbContainer.MappedPort(context.Background(), "5432/tcp")
	if err != nil {
		return dbContainer.Terminate, err
	}

	// 更新连接配置
	host = dbHost
	port = dbPort.Port()

	return dbContainer.Terminate, err
}

// TestMain 测试主函数
// 设置和清理测试环境，启动 PostgreSQL 容器并在测试结束后清理
func TestMain(m *testing.M) {
	// 启动 PostgreSQL 容器
	teardown, err := mustStartPostgresContainer()
	if err != nil {
		log.Fatalf("could not start postgres container: %v", err)
	}

	// 运行所有测试
	m.Run()

	// 清理测试容器
	if teardown != nil && teardown(context.Background()) != nil {
		log.Fatalf("could not teardown postgres container: %v", err)
	}
}

// TestNew 测试数据库服务实例创建
// 验证 New() 函数能够成功创建非 nil 的服务实例
func TestNew(t *testing.T) {
	srv := New()
	if srv == nil {
		t.Fatal("New() returned nil")
	}
}

// TestHealth 测试数据库健康检查功能
// 验证 Health() 方法能够正确返回数据库的健康状态信息
func TestHealth(t *testing.T) {
	srv := New()

	stats := srv.Health()

	// 验证状态为 "up"
	if stats["status"] != "up" {
		t.Fatalf("expected status to be up, got %s", stats["status"])
	}

	// 验证没有错误信息
	if _, ok := stats["error"]; ok {
		t.Fatalf("expected error not to be present")
	}

	// 验证健康消息
	if stats["message"] != "It's healthy" {
		t.Fatalf("expected message to be 'It's healthy', got %s", stats["message"])
	}
}

// TestClose 测试数据库连接关闭功能
// 验证 Close() 方法能够成功关闭数据库连接
func TestClose(t *testing.T) {
	srv := New()

	if srv.Close() != nil {
		t.Fatalf("expected Close() to return nil")
	}
}
