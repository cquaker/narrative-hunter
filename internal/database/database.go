package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/joho/godotenv/autoload"
)

// Service represents a service that interacts with a database.
type Service interface {
	// Health returns a map of health status information.
	// The keys and values in the map are service-specific.
	Health() map[string]string

	// StoreTokens upserts a batch of token identities into database.
	StoreTokens(ctx context.Context, tokens []TokenIdentity) error

	// LatestTokenSummary returns latest summary payload for given token if exists.
	LatestTokenSummary(ctx context.Context, tokenID, chain string) (*TokenSummaryPayload, bool, error)

	// Close terminates the database connection.
	// It returns an error if the connection cannot be closed.
	Close() error

	// StoreTokenSummary upserts a token summary payload into database.
	StoreTokenSummary(ctx context.Context, tokenID, chain string, payload TokenSummaryPayload) error
}

type service struct {
	db *sql.DB
}

var (
	database   = getenvOrDefault("BLUEPRINT_DB_DATABASE", "narrative_hunter")
	password   = getenvOrDefault("BLUEPRINT_DB_PASSWORD", "")
	username   = getenvOrDefault("BLUEPRINT_DB_USERNAME", "postgres")
	port       = getenvOrDefault("BLUEPRINT_DB_PORT", "5432")
	host       = getenvOrDefault("BLUEPRINT_DB_HOST", "localhost")
	schema     = getenvOrDefault("BLUEPRINT_DB_SCHEMA", "public")
	dbInstance *service
)

func New() Service {
	// Reuse Connection
	if dbInstance != nil {
		return dbInstance
	}
	connStr := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable&search_path=%s", username, password, host, port, database, schema)
	db, err := sql.Open("pgx", connStr)
	if err != nil {
		log.Fatal(err)
	}
	dbInstance = &service{
		db: db,
	}
	return dbInstance
}

func getenvOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	return value
}

// TokenSummaryPayload 描述要写入 token_summary_snapshots 的内容
type TokenSummaryPayload struct {
	Status     int
	Msg        string
	Headline   string
	Summary    string
	RawPayload []byte
}

// TokenIdentity 表示 tokens 表中的唯一键
type TokenIdentity struct {
	TokenID string
	Chain   string
}

// StoreTokens 将 token 列表写入 tokens 表，存在则更新链路
func (s *service) StoreTokens(ctx context.Context, tokens []TokenIdentity) error {
	if len(tokens) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	stmt, err := tx.PrepareContext(ctx, `INSERT INTO tokens (token_id, chain)
		VALUES ($1, $2)
		ON CONFLICT (token_id, chain) DO UPDATE SET chain = EXCLUDED.chain`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()

	for _, token := range tokens {
		if token.TokenID == "" || token.Chain == "" {
			continue
		}

		if _, err := stmt.ExecContext(ctx, token.TokenID, token.Chain); err != nil {
			_ = tx.Rollback()
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	return nil
}

// LatestTokenSummary 查询 tokens/token_summary_snapshots 表，返回最新记录
func (s *service) LatestTokenSummary(ctx context.Context, tokenID, chain string) (*TokenSummaryPayload, bool, error) {
	row := s.db.QueryRowContext(
		ctx,
		`SELECT tss.status, tss.msg, tss.headline, tss.summary, tss.raw_payload
		 FROM token_summary_snapshots tss
		 JOIN tokens t ON tss.token_ref = t.id
		 WHERE t.token_id = $1 AND t.chain = $2
		 LIMIT 1`,
		tokenID, chain,
	)

	var payload TokenSummaryPayload
	if err := row.Scan(
		&payload.Status,
		&payload.Msg,
		&payload.Headline,
		&payload.Summary,
		&payload.RawPayload,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}

	return &payload, true, nil
}

// StoreTokenSummary 将指定 token 的抓取结果写入数据库，若已存在则更新
func (s *service) StoreTokenSummary(ctx context.Context, tokenID, chain string, payload TokenSummaryPayload) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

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

	if err = tx.Commit(); err != nil {
		return err
	}

	return nil
}

// Health checks the health of the database connection by pinging the database.
// It returns a map with keys indicating various health statistics.
func (s *service) Health() map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	stats := make(map[string]string)

	// Ping the database
	err := s.db.PingContext(ctx)
	if err != nil {
		stats["status"] = "down"
		stats["error"] = fmt.Sprintf("db down: %v", err)
		log.Fatalf("db down: %v", err) // Log the error and terminate the program
		return stats
	}

	// Database is up, add more statistics
	stats["status"] = "up"
	stats["message"] = "It's healthy"

	// Get database stats (like open connections, in use, idle, etc.)
	dbStats := s.db.Stats()
	stats["open_connections"] = strconv.Itoa(dbStats.OpenConnections)
	stats["in_use"] = strconv.Itoa(dbStats.InUse)
	stats["idle"] = strconv.Itoa(dbStats.Idle)
	stats["wait_count"] = strconv.FormatInt(dbStats.WaitCount, 10)
	stats["wait_duration"] = dbStats.WaitDuration.String()
	stats["max_idle_closed"] = strconv.FormatInt(dbStats.MaxIdleClosed, 10)
	stats["max_lifetime_closed"] = strconv.FormatInt(dbStats.MaxLifetimeClosed, 10)

	// Evaluate stats to provide a health message
	if dbStats.OpenConnections > 40 { // Assuming 50 is the max for this example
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

// Close closes the database connection.
// It logs a message indicating the disconnection from the specific database.
// If the connection is successfully closed, it returns nil.
// If an error occurs while closing the connection, it returns the error.
func (s *service) Close() error {
	log.Printf("Disconnected from database: %s", database)
	return s.db.Close()
}
