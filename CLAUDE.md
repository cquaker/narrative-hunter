# CLAUDE.md

本文件为 Claude Code (claude.ai/code) 在此代码库中工作时提供指导。

**重要要求：**
- 以后所有输出必须使用中文
- Git 提交时不要添加任何 "Generated with [Claude Code]" 或类似的标记信息

## 项目概述

Narrative Hunter 是一个基于 Go 的 API 服务，用于获取和管理代币叙事及聪明钱数据。系统提供 REST 端点用于代币摘要、热门代币列表和聪明钱持仓信息，并支持自动后台更新。

## 架构设计

### 核心组件

- **HTTP 服务器**: 基于 chi 路由的主 API 服务 (`internal/server/`)
  - `server.go`: 核心服务器初始化和优雅关闭
  - `routes.go`: HTTP 路由定义和请求处理器
  - `autoupdate.go`: 自动数据刷新的后台任务
  - `errors.go`: 错误处理工具

- **数据库层**: PostgreSQL 集成 (`internal/database/`)
  - 使用 pgx 驱动和连接池
  - 数据库服务采用单例模式
  - 支持代币存储、摘要快照和聪明钱持仓

- **数据获取器**: 外部 API 客户端 (`internal/fetcher/`)
  - 从多个源获取代币摘要
  - 处理热门代币和宝藏列表
  - 聪明钱持仓数据检索

### 数据库架构

- **tokens**: 代币身份信息 (token_id, chain, symbol)
- **token_summary_snapshots**: 缓存的代币摘要和叙事
- **token_smart_money_holders**: 带标签的聪明钱地址跟踪

### 后台服务

- 热门代币自动刷新（可配置间隔，默认 30 分钟）
- 聪明钱工作器，用于异步持仓数据处理
- 为无叙事的代币自动完成摘要
- 空摘要的重试机制

## 开发命令

### 构建和运行
```bash
# 构建并测试
make all

# 仅构建
make build

# 运行应用
make run

# 使用 air 实时重载
make watch
```

### 数据库操作
```bash
# 启动 PostgreSQL 容器
make docker-run

# 停止数据库容器
make docker-down

# 运行集成测试
make itest
```

### 测试
```bash
# 运行所有测试
make test

# 清理构建产物
make clean
```

## 配置

### 环境变量
- `PORT`: 服务器端口 (默认: 8080)
- `HOT_REFRESH_INTERVAL`: 热门代币刷新间隔 (默认: 30m)
- `BLUEPRINT_DB_*`: 数据库连接设置
  - `BLUEPRINT_DB_DATABASE`: 数据库名称 (默认: narrative_hunter)
  - `BLUEPRINT_DB_USERNAME`: PostgreSQL 用户名 (默认: postgres)
  - `BLUEPRINT_DB_PASSWORD`: PostgreSQL 密码
  - `BLUEPRINT_DB_HOST`: 数据库主机 (默认: localhost)
  - `BLUEPRINT_DB_PORT`: 数据库端口 (默认: 5432)
  - `BLUEPRINT_DB_SCHEMA`: 数据库模式 (默认: public)

### 数据库设置
应用需要一个 PostgreSQL 数据库。使用提供的架构文件：
- `sql/schema.sql`: 主数据库架构
- `sql/alter_*.sql`: 数据库迁移文件

## API 端点

### 代币操作
- `GET /token/{tokenID}`: 获取代币摘要/叙事（支持缓存）
- `GET /token/hot`: 获取热门代币列表
- `POST /token/{tokenRef}/smart-money`: 触发特定代币的聪明钱数据获取
- `POST /chain/{chain}/smart-money`: 批量获取链上所有代币的聪明钱数据

### 聪明钱
- `GET /smart-money/jobs/{jobID}`: 检查聪明钱任务状态
- `GET /smart-money/holders`: 列出聪明钱持仓（可按链过滤）

### 系统
- `GET /`: 健康检查欢迎消息
- `GET /health`: 数据库健康状态

## 关键实现细节

### 代币 ID 格式
代币 ID 使用格式：`{contract_address}-{chain}`（例如："0x1234-ethereum"）

### 缓存策略
- 代币摘要缓存在 `token_summary_snapshots` 表中
- 缓存优先方法：在外部 API 调用前检查数据库
- 自动刷新占位符和空摘要

### 错误处理
- 自定义 `requestError` 类型用于 HTTP 错误响应
- 外部 API 故障的优雅降级
- 带上下文的全面日志记录

### 后台工作器
- 聪明钱处理使用任务队列系统
- 任务跟踪状态更新（queued → running → completed/failed）
- 支持上下文取消的并发处理

## 测试

### 单元测试
- 位于源文件旁（`*_test.go`）
- 使用 testcontainers 测试数据库操作
- 模拟外部 API 响应以确保一致的测试

### 集成测试
- `internal/database/` 中的数据库集成测试
- 使用 `make itest` 运行

## 开发注意事项

- 代码库使用中文注释和日志消息
- 数据库服务的单例模式确保连接复用
- 后台任务的优雅关闭处理
- 外部 API 调用的基于上下文的超时管理
- 不同上游 API 格式的 JSON 响应标准化