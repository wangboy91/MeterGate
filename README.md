# MeterGate

面向多应用的轻量智能体网关。自有服务器运行 Go、Gin 和 PostgreSQL，管理界面使用 Vue 3、TypeScript 与 Element Plus。前端资源可嵌入二进制。Vercel AI Gateway 作为可选上游。

**开发预览，尚未发布。** 当前适用于隔离环境联调。未完成真实厂商与 1 核 1 GB 容量验收，未确定开源许可。

## 快速入口

- [安装、数据库迁移、配置、测试及上线边界](docs/operations.md)
- [OpenAPI 3.0 契约](docs/api.json)
- [示例配置](config.example.json)
- [第三方依赖与许可状态](NOTICE.md)

## 调用链

业务后端用应用 Key、功能编码、外部用户 ID 和公开模型别名提交请求。网关验证授权，按应用和功能配置选择连接，记录上游尝试与用量。积分按功能计价，业务订单可合并多次调用。平台审计与应用财务权限分别使用独立凭证。

服务完成配置并启动后，可用虚构用户在隔离测试环境联调。以下第二条命令将调用已配置的上游，可能产生费用。

```sh
base=http://127.0.0.1:8080/v1
curl "$base/grants" -H "Authorization: Bearer $MG_FINANCE" \
  -H 'Content-Type: application/json' -H 'X-External-User-Id: U1' \
  -H 'Idempotency-Key: demo-grant-1' -d '{"amount":300}'

curl "$base/chat/completions" -H "Authorization: Bearer $MG_CALL" \
  -H 'X-Feature-Code: explain' -H 'X-External-User-Id: U1' \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-chat-1' \
  -d '{"model":"assistant","messages":[{"role":"user","content":"Hello"}]}'

curl "$base/wallet" -H "Authorization: Bearer $MG_FINANCE" -H 'X-External-User-Id: U1'
```

## 本地验收

集成测试使用 PostgreSQL 临时 schema 与本地 HTTPS 模拟服务，不依赖厂商密钥。验算用户获赠 300 分，对话扣 3 分和 10 分、语音合成扣 6 分、语音转写与文本组合交付扣 8 分，最终余额 273 分。另测限流切换、重复发放、并发预算争抢、跨期退款、冲正、应用隔离及恢复状态。

代码按单实例组织。入口与鉴权在 main.go，路由和预算在 gateway.go，账务在 ledger.go，音频在 audio.go，审计在 audit.go 与 web/，SQL 和 sqlc 生成代码在 db/。发布前请复核配置、测试结果和 [许可说明](NOTICE.md)。
