// database 包 - 数据库操作模块
// 提供数据库连接管理、代币数据存储和查询功能
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/joho/godotenv/autoload"
)

// Service 定义数据库服务接口
// 提供数据库操作的标准方法集合
type Service interface {
	// Health 返回数据库健康状态信息映射
	// 键值对是服务特定的状态信息
	Health() map[string]string

	// StoreTokens 批量插入或更新代币身份信息到数据库
	StoreTokens(ctx context.Context, tokens []TokenIdentity) error

	// LatestTokenSummary 获取指定代币的最新摘要信息，如果存在则返回
	LatestTokenSummary(ctx context.Context, tokenID, chain string) (*TokenSummaryPayload, bool, error)

	// Close 关闭数据库连接
	// 如果无法关闭连接则返回错误
	Close() error

	// StoreTokenSummary 插入或更新代币摘要信息到数据库
	StoreTokenSummary(ctx context.Context, tokenID, chain string, payload TokenSummaryPayload) error

	// TokensWithEmptySummary 返回在指定时间之后抓取但摘要为空的代币列表
	TokensWithEmptySummary(ctx context.Context, since time.Time) ([]TokenIdentity, error)
}

// service 数据库服务实现结构体
type service struct {
	db *sql.DB // 数据库连接池
}

// 数据库配置变量，从环境变量中获取或使用默认值
var (
	database   = getenvOrDefault("BLUEPRINT_DB_DATABASE", "narrative_hunter") // 数据库名称
	password   = getenvOrDefault("BLUEPRINT_DB_PASSWORD", "")                 // 数据库密码
	username   = getenvOrDefault("BLUEPRINT_DB_USERNAME", "postgres")         // 数据库用户名
	port       = getenvOrDefault("BLUEPRINT_DB_PORT", "5432")                 // 数据库端口
	host       = getenvOrDefault("BLUEPRINT_DB_HOST", "localhost")            // 数据库主机
	schema     = getenvOrDefault("BLUEPRINT_DB_SCHEMA", "public")             // 数据库模式
	dbInstance *service                                                       // 单例数据库服务实例
)

// New 创建新的数据库服务实例（单例模式）
// 如果已存在实例则复用，否则创建新实例
func New() Service {
	// 复用现有连接
	if dbInstance != nil {
		return dbInstance
	}

	// 构建数据库连接字符串
	connStr := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable&search_path=%s", username, password, host, port, database, schema)
	db, err := sql.Open("pgx", connStr)
	if err != nil {
		log.Fatal(err)
	}

	// 创建服务实例
	dbInstance = &service{
		db: db,
	}
	return dbInstance
}

// getenvOrDefault 获取环境变量值或使用默认值
// key: 环境变量名，fallback: 默认值
func getenvOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	return value
}

// TokenSummaryPayload 代币摘要载荷结构体
// 描述要写入 token_summary_snapshots 表的数据内容
type TokenSummaryPayload struct {
	Status     int    // 处理状态码
	Msg        string // 状态消息
	Headline   string // 标题
	Summary    string // 摘要内容
	RawPayload []byte // 原始载荷数据
}

// TokenIdentity 代币身份结构体
// 表示 tokens 表中的唯一标识
type TokenIdentity struct {
	TokenID string // 代币ID
	Chain   string // 区块链网络
	Symbol  string // 代币符号
}

// StoreTokens 批量存储代币信息到数据库
// 将代币列表写入 tokens 表，如果记录已存在则更新链路信息
// ctx: 上下文，tokens: 代币身份列表
func (s *service) StoreTokens(ctx context.Context, tokens []TokenIdentity) error {
	if len(tokens) == 0 {
		return nil
	}

	// 开始事务
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	// 准备插入语句，使用 UPSERT 操作
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO tokens (token_id, chain, symbol)
		VALUES ($1, $2, NULLIF($3, ''))
		ON CONFLICT (token_id, chain) DO UPDATE
		SET symbol = COALESCE(NULLIF(EXCLUDED.symbol, ''), tokens.symbol)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()

	// 批量执行插入操作
	for _, token := range tokens {
		if token.TokenID == "" || token.Chain == "" {
			continue // 跳过无效数据
		}

		symbol := strings.TrimSpace(token.Symbol)
		if _, err := stmt.ExecContext(ctx, token.TokenID, token.Chain, symbol); err != nil {
			_ = tx.Rollback()
			return err
		}
	}

	// 提交事务
	if err := tx.Commit(); err != nil {
		return err
	}

	return nil
}

// LatestTokenSummary 获取指定代币的最新摘要信息
// 查询 tokens 和 token_summary_snapshots 关联表，返回最新的摘要记录
// ctx: 上下文，tokenID: 代币ID，chain: 区块链网络
// 返回: 摘要载荷、是否存在标志、错误信息
func (s *service) LatestTokenSummary(ctx context.Context, tokenID, chain string) (*TokenSummaryPayload, bool, error) {
	// 执行联表查询，获取指定代币的最新摘要
	row := s.db.QueryRowContext(
		ctx,
		`SELECT tss.status, tss.msg, tss.headline, tss.summary, tss.raw_payload
		 FROM token_summary_snapshots tss
		 JOIN tokens t ON tss.token_ref = t.id
		 WHERE t.token_id = $1 AND t.chain = $2
		 LIMIT 1`,
		tokenID, chain,
	)

	// 扫描查询结果到结构体
	var payload TokenSummaryPayload
	if err := row.Scan(
		&payload.Status,
		&payload.Msg,
		&payload.Headline,
		&payload.Summary,
		&payload.RawPayload,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil // 没有找到记录
		}
		return nil, false, err // 查询出错
	}

	return &payload, true, nil
}

// StoreTokenSummary 存储代币摘要信息到数据库
// 将指定代币的抓取结果写入数据库，如果记录已存在则更新
// ctx: 上下文，tokenID: 代币ID，chain: 区块链网络，payload: 摘要载荷
func (s *service) StoreTokenSummary(ctx context.Context, tokenID, chain string, payload TokenSummaryPayload) error {
	// 开始事务
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	// 插入或更新代币记录，获取代币引用ID
	var tokenRefID int64
	err = tx.QueryRowContext(
		ctx,
		`INSERT INTO tokens (token_id, chain)
		 VALUES ($1, $2)
		 ON CONFLICT (token_id, chain) DO UPDATE SET chain = EXCLUDED.chain
		 RETURNING id`,
		tokenID, chain,
	).Scan(&tokenRefID)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// 插入或更新代币摘要快照
	_, err = tx.ExecContext(
		ctx,
		`INSERT INTO token_summary_snapshots
			(token_ref, status, msg, headline, summary, raw_payload)
		 VALUES
		 	($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (token_ref)
		 DO UPDATE SET
		 	status = EXCLUDED.status,
		 	msg = EXCLUDED.msg,
		 	headline = EXCLUDED.headline,
		 	summary = EXCLUDED.summary,
		 	raw_payload = EXCLUDED.raw_payload,
		 	fetched_at = NOW()`,
		tokenRefID,
		payload.Status,
		payload.Msg,
		payload.Headline,
		payload.Summary,
		payload.RawPayload,
	)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// 提交事务
	if err = tx.Commit(); err != nil {
		return err
	}

	return nil
}

// TokensWithEmptySummary 查询在指定时间之后抓取但摘要为空的代币列表
func (s *service) TokensWithEmptySummary(ctx context.Context, since time.Time) ([]TokenIdentity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.token_id, t.chain, COALESCE(t.symbol, '')
		  FROM token_summary_snapshots tss
		  JOIN tokens t ON tss.token_ref = t.id
		 WHERE tss.fetched_at >= $1
		   AND (tss.summary IS NULL OR BTRIM(tss.summary) = '')
	`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tokens []TokenIdentity
	for rows.Next() {
		var token TokenIdentity
		if err := rows.Scan(&token.TokenID, &token.Chain, &token.Symbol); err != nil {
			return nil, err
		}

		if token.TokenID == "" || token.Chain == "" {
			continue
		}

		tokens = append(tokens, token)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return tokens, nil
}

// Health 检查数据库连接的健康状态
// 通过 ping 数据库来检查连接状态，返回包含各种健康统计信息的映射
func (s *service) Health() map[string]string {
	// 创建带超时的上下文
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	stats := make(map[string]string)

	// Ping 数据库检查连接状态
	err := s.db.PingContext(ctx)
	if err != nil {
		stats["status"] = "down"
		stats["error"] = fmt.Sprintf("db down: %v", err)
		log.Fatalf("db down: %v", err) // 记录错误并终止程序
		return stats
	}

	// 数据库正常运行，添加更多统计信息
	stats["status"] = "up"
	stats["message"] = "It's healthy"

	// 获取数据库统计信息（如打开的连接数、使用中的、空闲的等）
	dbStats := s.db.Stats()
	stats["open_connections"] = strconv.Itoa(dbStats.OpenConnections)
	stats["in_use"] = strconv.Itoa(dbStats.InUse)
	stats["idle"] = strconv.Itoa(dbStats.Idle)
	stats["wait_count"] = strconv.FormatInt(dbStats.WaitCount, 10)
	stats["wait_duration"] = dbStats.WaitDuration.String()
	stats["max_idle_closed"] = strconv.FormatInt(dbStats.MaxIdleClosed, 10)
	stats["max_lifetime_closed"] = strconv.FormatInt(dbStats.MaxLifetimeClosed, 10)

	// 评估统计数据以提供健康状态消息
	if dbStats.OpenConnections > 40 { // 假设最大连接数为 50
		stats["message"] = "The database is experiencing heavy load."
	}

	if dbStats.WaitCount > 1000 {
		stats["message"] = "The database has a high number of wait events, indicating potential bottlenecks."
	}

	if dbStats.MaxIdleClosed > int64(dbStats.OpenConnections)/2 {
		stats["message"] = "Many idle connections are being closed, consider revising the connection pool settings."
	}

	if dbStats.MaxLifetimeClosed > int64(dbStats.OpenConnections)/2 {
		stats["message"] = "Many connections are being closed due to max lifetime, consider increasing max lifetime or revising the connection usage pattern."
	}

	return stats
}

// Close 关闭数据库连接
// 记录断开与特定数据库连接的消息
// 如果连接成功关闭则返回 nil，如果关闭过程中出现错误则返回错误
func (s *service) Close() error {
	log.Printf("Disconnected from database: %s", database)
	return s.db.Close()
}
