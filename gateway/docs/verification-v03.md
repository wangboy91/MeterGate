# 早期文本模型联调记录

下表保留旧版本实际观察到的上游用量，用于对比协议和模型切换行为。本次重构的验收使用模拟厂商，详见[会员报表验算](gateway-cost-boundary.md#可重复验算)。

2026-12-23，通过已配置的 Vercel AI Gateway 凭证，使用同一应用 Key、公开别名和 SSE 接口进行四次真实请求。每次均限制最多 64 个输出 Token。

| 实际模型 | 测试场景 | 输入 Token | 输出 Token |
| --- | --- | ---: | ---: |
| OpenAI GPT-4.1 mini | 首次调用 | 27 | 33 |
| Google Gemini 2.5 Flash Lite | 热更新路由顺序 | 21 | 26 |
| OpenAI GPT-4.1 mini | 停用首选后走备用 | 27 | 30 |
| Google Gemini 2.5 Flash Lite | 统计上游用量 | 21 | 25 |

四笔均收到多个 SSE 内容分片、实际用量和 `[DONE]`。使用最后一笔的相同幂等编号重放时，返回原请求状态。

按网关登记的模型费率，合计估算成本为 149 微美元（0.000149 美元）。供应商最终账单尚未核对。DeepSeek 官方 `deepseek-flash` 已登记为同一公开别名的候选，待配置独立供应商 Key 后验收跨供应商切换。模型及接口参考 [DeepSeek 官方文档](https://api-docs.deepseek.com/zh-cn/) 和 [Vercel OpenAI 兼容接口](https://vercel.com/docs/ai-gateway/sdks-and-apis/openai-chat-completions)。
