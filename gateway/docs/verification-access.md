# 双接入与缓存验收记录

在本地 Go HTTP 服务与 PostgreSQL 临时 schema 中运行测试。凭证由管理 API 签发，真实模型通过现有 Vercel AI Gateway 连接调用。验收过程中只发送合成文本和示例工具定义。各组使用独立环境，测试后删除临时 schema，日常工作区不会出现这些令牌或调用日志。

## 真实上游（历史联调记录，当前版本未重跑）

第一组使用相同的公开别名和功能。路由 A 为 GPT-4.1 mini，B 为 Gemini 2.5 Flash Lite。

| 调用 | 实际模型 | 输入 / 输出 Token | 结果 |
| --- | --- | --- | --- |
| 智能体首次 SSE | A | 11 / 2 | 首次建立绑定 |
| 调整为 B 优先后复用会话 | A | 11 / 3 | 保留原上游 |
| 业务凭证换 JWT，传相同会话 ID | B | 4 / 2 | 按凭证隔离 |
| 清除会话绑定，原智能体再请求 | B | 4 / 2 | 按最新优先级选择 |

智能体重试与 JWT 刷新后重试均返回已有状态。拒绝越权用户、错误功能、直接使用业务凭证、超预算及已停用凭证。调用详情核对实际上游、用量、令牌编号与会话摘要，默认不保存请求和返回正文。

第二组通过 Chat Completions 调用 GPT-4.1 mini。第一轮返回 lookup 工具请求，输入 1972、输出 6 Token。客户端回填合成工具结果，第二轮输入 1990、输出 8 Token，收到最终答复。两轮缓存命中均为 0。这里使用 HTTP 测试客户端，没有启动具体第三方智能体软件。

第三组用相同的长前缀与会话连续调用三次，每次输入 3871、输出 2 Token，间隔约 6 秒。缓存读取依次为 0、0、3712 Token，第三次约 95.9%。该结果仅代表本轮观测。供应商缓存保留、部署位置和命中量不由网关保证。

## 可重复验证

- 设置 TEST_DATABASE_URL 指向测试库后执行 `go test -count=1 -tags nomsgpack,console ./...`，需先在 frontend 执行 npm 构建。测试使用临时 schema 和本机 HTTPS 模拟上游，覆盖四种协议的工具事件、计量、停用授权、并发、通道限制、失败释放及重试。
- 模拟输入 1000、其中缓存 800、输出 100 Token。按普通输入、缓存读取、输出每千分别 500、100、1000 微美元计算，估算成本 280 微美元。上游真实账单需另行核对。
- 真实调用为显式可选测试。仅在有预算的隔离环境中提供 TEST_DATABASE_URL、MG_MASTER_KEY、MG_TEST_VERCEL_SUPPLIER（已配置供应商编号），执行 `go test -count=1 -tags nomsgpack,console -v -run '^TestLiveAccess$' ./backend`。默认运行流式与工具两组。MG_TEST_TOOLS_ONLY=1 仅运行工具组，MG_TEST_CACHE_ONLY=1 仅探测缓存且至多调用三次。会产生供应商用量。
- 尚未对原生 Responses、Anthropic Messages、Gemini 原生接口逐家做真实工具联调。模拟验证覆盖 HTTP 和 SSE 客户端工具子集。未验收 WebSocket、远程托管工具、生产并发容量。
