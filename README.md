# 陇数工场 DataForge

DataForge 是面向甘肃数据要素流通场景的可信数据产品发布、审批、授权、交付、回执对账与归档治理服务。供给方发布数据产品，治理员完成审核和授权审批，使用方在配额约束下获得异步交付、提交交付回执并申报实际用量。所有关键操作写入关系数据库审计链。

## 本地运行

项目需要 Go 1.26.1。复制 `.env.example` 中需要的环境变量后运行：

```sh
go run ./cmd/server
```

默认监听 `:8080`，数据写入 `./data/dataforge.db`。`GET /healthz` 检查进程存活，`GET /readyz` 验证数据库连通性。

仅在同时显式配置 `DATAFORGE_BOOTSTRAP_STEWARD_EMAIL` 与 `DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD` 时，首次启动才创建治理员；项目不提供公开默认管理凭据。使用 `POST /v1/auth/login` 登录后，通过 bearer token 调用业务 API。角色分为 `publisher`、`consumer` 和 `steward`。

## 业务流程

供给方创建草稿并提交审核，治理员发布后，使用方可以提交带用途、时间范围和配额的访问申请。治理员审批时会在单一事务内生成授权、预留配额、创建交付任务并写入审计。后台 worker 使用租约领取任务，支持退避重试、永久失败和进程重启恢复。

交付后的使用方可按月份申报授权用量，治理员核验材料后接受或拒绝。接受操作通过条件更新控制剩余额度，并在同一事务中写入审核人、审核结果、授权已用额度和审计事件；额度不足或审计失败会回滚整个审核。用量记录支持授权维度分页查询，数据库重启后继续保留审核状态。

使用方收到交付后提交包含交付任务、授权、数量与校验摘要的回执。回执对账 worker 以独占租约处理任务：数量一致时确认回执，数量不一致时在同一事务内创建对账争议；治理员解决争议时同步推进回执与争议状态并写入审计。进程退出后，过期租约可由新 worker 接管，回执、争议和处理次数都从 SQLite 恢复。

授权从创建时即进入持久化生命周期。使用方或治理员可以申请关闭，但未完成交付、待审核用量或未决对账争议会阻断关闭。关闭 worker 重新检查这些跨实体义务后设置保留期；保留期结束后仅治理员可以归档。申请、租约领取、关闭和归档均使用版本条件、事务与审计，避免并发请求越过状态所有权。

主要新增接口：

- `POST /v1/delivery-receipts`、`GET /v1/delivery-receipts/{id}`：提交和读取交付回执。
- `POST /v1/reconciliation-disputes/{id}/resolve`：治理员处理对账争议。
- `POST /v1/grants/{id}/closure`、`GET /v1/grants/{id}/lifecycle`：申请关闭并查询授权生命周期。
- `POST /v1/grants/{id}/archive`：保留期结束后归档授权。

## 验证

```sh
make test
make race
make vet
make build
```

Dockerfile 在目标平台内编译源码，不复制宿主二进制，也不写死 GOOS 或 GOARCH。
