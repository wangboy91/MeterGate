# MeterGate 业务接口

**服务端接入**。独立运行默认 `http://127.0.0.1:8080`，仓库预览为 `http://127.0.0.1:18180`。生产使用 HTTPS。业务应用持有模型调用凭证，管理会话只用于配置与核对。先按[部署](operations.md)和[配置接口](admin-api.md)准备应用、功能、模型别名、路由和密钥。生成请求可能产生供应商费用。

## 第一次调用

以下为 Bash 示例，`MG_CALL` 由运行环境注入。`copyshop`、`write`、`pine-writer` 对应本机松果示例，换项目时三者一起替换。新业务请求换编号，重试复用编号和参数。

```sh
base=http://127.0.0.1:18180
headers=(-H "Authorization: Bearer $MG_CALL" -H "X-MeterGate-Application: copyshop"
         -H "X-Feature-Code: write" -H "X-External-User-Id: U1")
curl -sS "$base/v1/models" "${headers[@]}"
curl -sS "$base/v1/chat/completions" "${headers[@]}" \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: A-42' \
  -d '{"model":"pine-writer","messages":[{"role":"user","content":"写一条咖啡文案"}]}'
```

| 字段 | 约定 |
| --- | --- |
| Authorization | Bearer 加应用 Key、智能体 Key 或短期用户 JWT。密钥只能访问已授权范围 |
| X-MeterGate-Application | 可选，防止多应用后端误用 Key。与凭证所属应用不同返回 403 |
| X-External-User-Id | 应用直调时必填，来自可信身份。会员 ID 在应用内唯一 |
| X-Feature-Code | 生成时传功能编码。智能体和用户 JWT 从授权绑定会员和功能，重复传入必须相同 |
| Idempotency-Key | 生成请求号，应用内唯一，返回头 X-Request-Id。智能体文本可省略但将失去事先指定的重试标识。上传、取消也需传编号和 JSON，按资源或任务判断其状态 |
| X-Session-ID | 选填，会话亲和启用后多轮复用，最多 256 字节。每轮有独立请求号，历史消息由调用方维护 |

会员和请求号为 1–128 个 ASCII 字母、数字或 `_.:@-`。通用模型 POST 的 JSON 上限 1 MiB，未知字段可能被拒。模型列表返回 `data[].id` 公开别名与 `kind`，不能据此判断上游实时健康。

需要短期文本凭证时，用启用 AllowUserJWT 的应用 Key 向 `POST /v1/token` 发送 `{"user_id":"U1","feature":"write"}`，响应含 `access_token`、`token_type` 和秒数 `expires_in`，最多 300 秒。该接口无需请求号。JWT 只约束网关访问，不校验会员积分。按次收费时应经业务服务先预留并控制调用次数，避免绕开订单直接生成。

## 文本协议

| POST 路径 | 最小请求体示例，别名须已有匹配的路由 |
| --- | --- |
| /v1/chat/completions | `{"model":"assistant","messages":[{"role":"user","content":"Hello"}]}` |
| /v1/responses | `{"model":"assistant","input":"Hello","max_output_tokens":64}` |
| /v1/messages | `{"model":"assistant","messages":[{"role":"user","content":"Hello"}],"max_tokens":64}` |
| /v1beta/models/assistant:generateContent | `{"contents":[{"role":"user","parts":[{"text":"Hello"}]}]}`，也支持 /v1/models/ 前缀 |

- 普通 Chat 读取 `choices[0].message.content`。若有计量，读取 `usage.prompt_tokens`、`completion_tokens`，缓存读写属于输入，不能重复相加。未返回用量时标为未知。Responses、Messages、Gemini 按相应协议解析。Responses 不提供托管历史。客户端函数工具需匹配原协议，工具执行、鉴权与结果回填由业务完成。
- 流式请求加 `"stream":true`，Gemini 用 `:streamGenerateContent`。先检查 Content-Type，再按 SSE 事件边界解析。普通 Chat 以 `[DONE]` 为结束，其他协议使用自己的结束事件。最终用量只登记一次。缺少结束事件或用量需核对。客户端断开不表示上游没有执行。
- 已登记的生成请求重放可能返回 HTTP 200 和 `{"id":"A-42","state":"succeeded","replay":true}`，即使原来是流式请求也应能处理 JSON。重放不返回原文。第一次响应应由业务持久保存。只有同一请求号和相同身份、功能、模型及请求内容才可重放，重放仍需通过当前鉴权。

## 文本请求核实与关闭

仅支持可信服务端应用 Key。使用原应用、原密钥、原会员、原功能。智能体和用户 JWT 无此权限。在主节点和文本节点均可用。若接入代理，确认两个路径都能路由。以下 Bash 片段复用前文 headers。

```sh
curl -sS "$base/v1/requests/A-42" "${headers[@]}"
# 仅当明确放弃迟到的生成时使用。必须沿用原生成请求的编号与别名。
curl -sS -X POST "$base/v1/requests/A-42/close" "${headers[@]}" \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: A-42' -d '{"model":"pine-writer"}'
```

- GET 只读。404 可能表示未提交、身份不符或确实不存在。不能仅据此释放积分。
- POST close 与生成使用同一个数据库唯一键。若调用尚未登记则写入 cancelled，迟到的生成请求会收到 409。若已登记则只返回当前状态，不撤销执行，不消耗新预算，不调用上游。重复 close 返回当时的最新状态。路径 ID、幂等键与原请求号必须一致。
- 返回 `{"id":"A-42","model":"pine-writer","state":"succeeded","usage":{"prompt_tokens":1500,"completion_tokens":700}}`。usage 仅在成功且用量已知时提供，不返回正文。已保存结果才能恢复交付流程。若未保存且结果不明，转人工核对。
- running 等待后再查询。review 保留待核对。failed 或 cancelled 时按交付政策决定是否释放预留。任何非 200 结果都不能作为可退款的唯一依据。批量或流式场景还需核实部分交付。
- 文本节点每分钟检查本节点超过 10 分钟仍为 running 的文本请求，每轮最多 200 条，转入 review 并保留成本预留。节点异常退出后仍需以原节点名重启。详见[成本核实](gateway-cost-boundary.md)。

## 异步任务与素材

用应用 Key、当前会员和授权功能发起，以下每行使用不同请求号。别名、音色和规格由部署者配置。

| POST 路径 | JSON 示例 |
| --- | --- |
| /v1/images/generations | `{"model":"poster","prompt":"山间日出","size":"1024x1024","count":1}` |
| /v1/videos/generations | `{"model":"film","prompt":"云雾缓慢散去","duration_seconds":5,"resolution":"720p","aspect_ratio":"16:9"}` |
| /v1/audio/speech | `{"model":"voice","input":"你好","voice":"narrator","response_format":"mp3"}` |
| /v1/assets | `{"wav_base64":"替换为实际音频的Base64"}` 或 `{"kind":"image","url":"https://assets.example.org/a.png"}` |
| /v1/audio/transcriptions | `{"model":"listen","asset_id":"替换为上传返回的编号"}` |
| /v1/tasks/{id}/cancel | `{}`，仅部分已受理的厂商任务允许取消 |

1. 素材上传返回 asset_id。WAV 为标准 44 字节头、PCM16、单声道、16 kHz。参考图 HTTPS 主机必须在应用授权名单中。统一媒体生成新提交返回 202 和 task_id，重放可能返回 200。202 只表示进入处理流程。
2. 原会员带鉴权请求 `GET /v1/tasks/{id}`，建议退避轮询。读取 `state` 判断业务执行，`status` 为任务阶段。running 等待，review 待核对，failed 或 cancelled 需按交付情况处理。cancel_requested 还没确认取消。
3. succeeded 后读取 `assets[].asset_id`、`asset_id` 或 `text`，用量可见时取 `usage.quantity` 与规格。图片按张、视频和转写按秒、语音合成按字符。用 `GET /v1/assets/{id}` 取素材。远端结果为 302，另发请求下载时不要转发网关密钥。WAV 暂存、本地音频结果和参考图登记有效期约 1 小时，生成的远程素材引用保留 24 小时，上游链接可能更早失效。
4. 需厂商特有参数时使用 `POST /native/{supplier}/{provider_path}`，指定 X-Model-Alias 和厂商模型 ID。GET 查询仅限已登记任务，响应走原协议。详见[适配器与限制](media-adapters.md)。

## 错误处理

| HTTP 或结果 | 处理 |
| --- | --- |
| 400 invalid_body、unsupported_field | 修正格式或不兼容参数，控制请求体大小 |
| 403 forbidden、feature_denied、route_unavailable | 检查凭证期限、会员绑定、路由、别名与冷却，不直接改用其他应用 Key |
| 404 / 410 | 检查任务归属、素材权限和时效 |
| 409 id_conflict | 比较持久保存的原参数，不覆盖原请求 |
| 429 busy、media_busy、key_concurrency | 限流并退避，同一逻辑请求保留原键。daily_budget、key_daily_tokens 需检查限额 |
| 502 upstream_failed、503、断流、超时 | 上游是否执行仍待确认。先查询状态，放弃执行时使用 close。若仍希望执行，原键重试可能首次调用 |

网关错误通常为 `{"error":"错误码"}`。原生代理可能透传供应商响应。文本核实接口不提供正文下载，`/v1/tasks` 只用于媒体。平台核账使用[会员统计](gateway-cost-boundary.md)。失败和取消也可能产生成本。业务端只按自己的产品规则决定是否计费。
