# Repository Guidelines（代码库指南）

## 项目结构与模块组织
该 Go 服务的入口位于 `cmd/api/main.go`；核心业务逻辑在 `internal/` 目录维护。`internal/server` 提供 HTTP 处理与路由，`internal/fetcher` 封装上游抓取逻辑，`internal/database` 负责 PG 交互。根目录保留基础设施文件与 `sql/` 中的建库脚本。新增运行时代码请放在 `internal/` 内以避免泄露私有 API，`cmd/` 仅保留精简可执行入口。

## 构建、测试与运行指令
`make build` 将 API 编译为本地 `main` 可执行文件；`make run` 在不生成二进制的情况下直接运行服务。`make all` 连续执行编译与单元测试。需要数据库时，使用 `make docker-run`/`make docker-down` 管理 Compose 栈，或本地运行 `/Users/Shared/DBngin/postgresql/17.0/bin/psql`。活跃开发阶段推荐 `make watch`，如已安装 `air` 可获得热加载体验。

## 代码风格与命名约定
遵循 Go 惯例：代码需经 gofmt 格式化，本地变量使用小驼峰，导出符号使用大驼峰，必要时文件名保持下划线风格。提交 PR 前执行 `go fmt ./...`。保持处理器与数据库辅助函数短小且可组合，横切关注点应拆分到独立文件（例如 `server.go` 负责初始化，`routes.go` 管理路由表）。为导出函数编写 GoDoc 注释。

## 测试指南
单元测试与源代码并存于 `internal/`。采用标准 testing 包，测试函数命名遵循 `TestFeature_Scenario`。推送前运行 `make test`（即 `go test ./... -v`）。验证数据库逻辑时执行 `make itest`，在 Compose 数据库上运行 `internal/database` 集成测试，执行前确保容器已启动。为新增模块提供有意义的覆盖率，重点覆盖错误分支。

## 提交与合并请求规范
提交信息使用祈使句并聚焦单一职责（示例：`新增用户仓储`）。相关改动打包提交，重构与功能调整分离。拉取请求应包含：简要概述、测试记录（`make test`、`make itest` 等）以及关联议题链接。若调整 HTTP 响应，请附上截图或 curl 示例。提交审查前确认 CI 全绿并解决格式或测试失败。

## 环境与工具提示
按照 `go.mod` 指定的 Go 1.21+ 版本开发。数据库连接默认读取 `BLUEPRINT_DB_*` 环境变量，未配置时会回退到 `postgres@localhost:5432/narrative_hunter` 与 `public` schema；如需密码请显式设置。避免机密信息进入仓库，可通过环境变量或 Compose 覆盖文件管理配置。新增依赖后运行 `go mod tidy` 并提交更新的 `go.sum`。

## 数据库迁移与落库流程
首次部署时使用 `/Users/Shared/DBngin/postgresql/17.0/bin/psql -U postgres -f sql/create_database.sql` 创建数据库，再执行 `sql/schema.sql` 完成表结构，后续结构调整通过 `sql/alter_*.sql` 管理。`GET /token/{tokenID}` 会抓取上游 JSON，将 `token_id`、`chain` 拆分后使用 UPSERT 写入 `tokens` 与 `token_summary_snapshots` 表，保证多次调用只更新最新快照；查询历史可直接使用 `SELECT * FROM token_summary_snapshots`.

## 语言与输出要求
所有脚本、日志、提交说明、PR 描述及协作文档输出请统一使用中文，保持术语一致。
