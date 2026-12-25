# MeterGate

多应用智能体网关。Go、Gin 和 PostgreSQL 提供模型接入、路由、用量统计与成本控制，管理台采用 Vue 3、TypeScript 和 Element Plus，可嵌入二进制。支持直连供应商，也可选用 Vercel AI Gateway。

**开发预览。** 新库按顺序执行 [001 基础结构](db/001.sql)、[002 节点与预算](db/002-text-nodes.sql)，使用当前的[示例配置](config.example.json)。原版本数据库与配置不能直接复用。

## 目录

- `backend/` 存放 Go 服务与测试。`main.go` 负责启动，`router.go` 组织路由，`models.go` 定义配置模型，`transaction.go` 封装数据库事务。模型调用、管理接口、用量报告分别位于 `gateway.go`、`admin_*.go`、`usage.go` 等文件。
- `frontend/` 存放 Vue 控制台。`src/api/` 负责管理接口，`src/views/` 存放独立报表视图，`src/styles/` 存放公共样式。
- `db/` 存放建表脚本，`docs/` 存放接入与运维文档。启用 `console` 构建标签时，`assets.go` 嵌入前端构建产物。

## 从应用查到一次上游尝试

在 `/console/` 选择应用，进入「会员用量」。默认按本月 UTC 展示外部会员 ID、请求次数、上游尝试次数与文本 Token。切换到多媒体可查看张数、视频秒数、合成字符、转写秒数。点击「按模型」或「请求」查看明细。平台管理员可查看核实金额、估算和待核对预留，应用管理员只能查看本应用的用量。

- [业务接口、流式和异步任务示例](docs/integration.md)
- [会员统计、成本口径和查询示例](docs/gateway-cost-boundary.md)
- [安装、配置、数据库初始化和测试](docs/operations.md)
- [管理 API、应用接入、智能体 Key 与用户 JWT](docs/admin-api.md)
- [OpenAPI 3.0 契约](docs/api.json)
- [多媒体任务、原生代理与流式适配](docs/media-adapters.md)
- [双接入与缓存联调记录](docs/verification-access.md)
- [第三方依赖与许可](NOTICE.md)

## 调用示例

平台配置供应商、上游模型、公开别名和应用授权。应用工作区设置功能路由与 API Key。业务后端从已验证的登录态取得会员 ID。智能体 Key 绑定用户和功能，应用 Key 可直接调用或按授权签发短期用户 JWT。

配置好 `assistant` 别名、`explain` 功能与服务端应用密钥后，可用以下命令联调。实际调用可能产生上游费用。

```sh
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $MG_CALL" \
  -H 'X-Feature-Code: explain' -H 'X-External-User-Id: U1' \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-chat-1' \
  -d '{"model":"assistant","messages":[{"role":"user","content":"Hello"}]}'
```

每个独立请求使用应用内唯一的幂等键。网络重试复用原键，网关返回执行状态。调用方自行保存模型输出。普通文本响应和 SSE 使用协议的用量字段，异步任务按任务号查询。

## 验证

先执行 `npm ci --prefix frontend --ignore-scripts` 和 `npm run build --prefix frontend`，再设置指向专用 PostgreSQL 测试库的 `TEST_DATABASE_URL`，运行 `go test -count=1 -tags nomsgpack,console ./...`。默认不调用外部供应商。未配置测试库时数据库集成用例会跳过。
