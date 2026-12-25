# 管理后台 API

正式后台位于 `/console/`。请求由同源 Vue 应用发出，使用 `mg_admin` HttpOnly 会话 Cookie。平台管理员可管理所有应用，应用管理员只能访问自己的应用 ID。所有配置写入使用当前 `Revision`。版本已变化时返回 409，客户端应刷新配置后重新编辑。

## 管理员

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | /admin/login | Username、Password 登录 |
| GET | /admin/me | 当前账号、身份、所属应用、待改密状态 |
| POST | /admin/password | Current、Password 修改本人密码 |
| POST | /admin/logout | 注销会话 |
| GET | /admin/administrators | 平台管理员查询账号 |
| PUT | /admin/administrators/{id} | Role、App、Password、Disabled 保存账号，重置密码时撤销会话 |

## 平台及应用配置

所有下列配置保存请求采用 JSON 对象 `{"Revision":1,"Value":{...}}`。成功返回新的 revision。配置查询返回当前版本与该账号可访问的应用、供应商、上游模型、别名。密钥明文、密文、哈希均不会随配置查询返回。

| 方法 | 路径 | Value |
| --- | --- | --- |
| GET | /admin/configuration | 按权限过滤的配置 |
| PUT | /admin/platform/suppliers/{id} | Name、BaseURL、KeyEnv、Secret、Disabled、ClearCredential |
| PUT | /admin/platform/models/{id} | Name、Supplier、Model、Kind、Protocol、Path、QueryPath、ResourceID、Lane、Cap、CostUnit、Input、Output、Voices、Sizes、Durations、Resolutions、Aspects、Formats、MaxCount、ReferenceImages、AudioControl、Disabled |
| PUT | /admin/platform/aliases/{id} | Name、Kind、Models、Disabled |
| PUT | /admin/platform/apps/{id} | Name、Daily、UserDaily、Limit、UserLimit、Grants、NativeSuppliers、AssetHosts、Disabled |
| PUT | /admin/apps/{app}/features/{id} | Name、Limit、Disabled。平台另设置 Lane、FallbackLanes 和 Daily |
| PUT | /admin/apps/{app}/routes/{id} | Alias、Order、Remove。id 为功能编码，Order 为当前别名候选上游 ID 的顺序 |
| POST | /admin/apps/{app}/keys | Name、Mode、AllowUserJWT、Native、Disabled、Features、Aliases 等。仅创建时返回 token |
| PUT | /admin/apps/{app}/keys/{id} | 更新名称、权限范围、应用 Key 的用户 JWT 签发开关或启停。用途固定 |
| PUT | /admin/apps/{app}/log-policy | Policy 与 Rules，精确的 Feature + Alias 组合覆盖默认策略 |

该版本使用 PostgreSQL 持久化完整配置文档。保存前校验引用关系、应用授权、模型类型及预算通道。保存事务同步写入授权审计，提交后发布新内存配置。

### 调用闭环

1. 平台新增 Vercel AI Gateway 供应商，BaseURL 为 `https://ai-gateway.vercel.sh`，填写独立上游 API Key。
2. 新增上游模型，选择 openai-chat、路径 /v1/chat/completions 和实际厂商模型 ID。
3. 创建公开别名并绑定一个或多个同类型模型，授权应用。
4. 应用创建功能，进入功能路由启用该别名并配置调用顺序，创建应用 Key。
5. 下游继续使用已有的应用 Key、功能编码和别名。后台发布排序、启停或授权时立即生效。新绑定会加入适用通道的候选末尾。移除授权或绑定会同步排除候选。功能路由页提供调用参数、实际测试调用和最近调用，测试需要该应用有效的调用 Key 与外部用户 ID，会产生上游用量。文本测试可选择流式输出和最大输出 Token，逐段显示内容及最终用量；流式响应中断后可从调用详情核对状态。可附加 `X-MeterGate-Application` 请求头约束 Key 必须属于当前应用。
6. 当前适配器覆盖四种文本协议及 SSE、火山与阿里的生图、视频及语音，支持开放模型别名和受授权原生媒体代理。真实厂商的具体参数和规格须逐个联调。

### 火山方舟 Agent Plan 订阅通道

Agent Plan 使用专属 Key，OpenAI Chat 兼容 Base URL 为 `https://ark.cn-beijing.volces.com/api/plan/v3`，模型请求路径为 `/chat/completions`。将该连接登记为独立供应商，模型通道使用 `pass`。同一个公开模型别名可同时绑定订阅与按量付费候选，应用功能只会选择平台授权通道的候选。

套餐用量由火山方舟按 AFP 计量。当前网关记录实际 Token 和上游估算成本，套餐余额、到期及 AFP 账单以供应商为准。需要限定在套餐内时，应在火山方舟控制台关闭模型超额后付费。参考 [Agent Plan 接入文档](https://docs.volcengine.com/docs/ark/agent-plan-personal-other-tools?lang=zh) 与 [套餐超额后付费规则](https://docs.volcengine.com/docs/ark/agent-plan-personal-over-quota-postpaid-rules?lang=en)。

## 运营查询

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | /admin/overview | 平台各应用今日 UTC 会员数、请求数、待核对数和上游成本分类 |
| GET | /admin/activity | 操作审计，应用管理员仅自己的事件 |
| GET | /admin/apps/{app}/records/{kind}?q=&offset=0 | usage、requests、attempts、tasks、logs，每页最多 100 条。requests 额外支持 feature、alias 组合筛选 |
| GET | /admin/apps/{app}/requests/{id} | 请求、应用 Key 编号、配置版本、每次上游尝试及平台可见的费率快照。日志正文仅在启用且未过期时返回 |
| GET | /admin/apps/{app}/tasks/{id} | 媒体任务及归属、结果与执行状态 |
| POST | /admin/apps/{app}/tasks/{id}/cancel | 提交取消请求 |
| POST | /admin/apps/{app}/reconcile/{id} | 平台核对执行结果与最终尝试用量。Succeeded 表示待核对请求的执行结果，Known 表示有可补录的 Input、Output、Cached，Evidence 必填。补录用量不改变已确认的执行结果 |
| POST | /admin/apps/{app}/attempts/{id}/cost | 平台按尝试编号核实实际成本，字段 Attempt、Cost（微美元）、Evidence |
| GET | /admin/apps/{app}/logs/{id} | 仅授权且未过期的日志正文与模式 |
| GET | /v1/models | 应用 Key 查询获准的公开别名，可使用 X-Feature-Code 进一步筛选。用户 JWT 和智能体 API Key 仅返回绑定功能可用的文本别名 |

应用管理员在调用尝试或用量页面只能查看本应用，成本与预算占用仅返回给平台管理员。正文日志默认仅统计，启用内容后单段截取 8 KiB，保留期默认 7 天。原始音频、凭证及认证头不进入日志。即使日志关闭或过期，请求和每次尝试仍可以通过调用详情追溯。

## 文本接入与令牌管理

先完成 新库初始化并配置 MG_MASTER_KEY。上游密钥只保存在供应商配置。在应用工作区的「接入授权」创建 API Key，明文只展示一次。生产使用 HTTPS，应用 Key 仅留在受信服务端。禁用和调整权限在新请求生效，已受理的请求按原快照计量。

1. 平台添加供应商、文本模型、别名并授权应用。按每千 Token 微美元填写 Input、Output、CacheRead、CacheWrite。缓存费率空值沿用输入价，0 表示免费。以供应商账单为最终依据。
2. 应用创建功能，在功能路由选择别名、排列候选并保存。需要允许额外通道时由平台给功能配置 FallbackLanes，并在新令牌选中对应通道。应用 Key 及其签发的用户 JWT 只能使用功能主通道。所有已批准的候选按应用保存的顺序参与选择，包括付费通道。默认不跨通道。
3. 在「接入授权」中按调用方式选择智能体接入或应用接入。

### 智能体接入

一个智能体 API Key 绑定一个用户和一个功能，可限制文本别名、通道、有效期、并发和用量。智能体填写 Base URL、API Key 和模型别名即可。下例使用同一会话，多轮时调用端须追加完整消息和工具结果。网关只转发客户端定义的工具调用，执行及审核由智能体负责。

```sh
curl "$BASE/v1/chat/completions" -H "Authorization: Bearer $AGENT_KEY" \
  -H 'Content-Type: application/json' -H "X-Session-ID: $SESSION" \
  -H "Idempotency-Key: $REQUEST_ID" \
  -d '{"model":"assistant","messages":[{"role":"user","content":"Hello"}],"stream":true}'
```

### 应用接入

业务后端验证用户后，用应用 Key 直接调用。通过请求头传入用户 ID 与功能编码。可用于文本和多媒体，范围由应用及密钥授权决定。

```sh
curl "$BASE/v1/chat/completions" -H "Authorization: Bearer $APP_KEY" \
  -H 'X-External-User-Id: U1' -H 'X-Feature-Code: explain' \
  -H 'Content-Type: application/json' -H "Idempotency-Key: $REQUEST_ID" \
  -d '{"model":"assistant","messages":[{"role":"user","content":"Hello"}]}'
```

#### 可选的用户 JWT

在应用 Key 的「高级设置」开启「允许签发用户 JWT」，同一把 Key 仍可直接调用。后端从已验证的登录态取得用户 ID，检查该用户的功能权限，再用应用 Key 向网关申请短期 JWT。客户端只接收 access_token。JWT 中的 sub 为用户 ID，app、feature 和 client_id 分别限定应用、功能和签发密钥。用户 JWT 仅用于文本调用和查询获准的文本模型，不能用于多媒体或再次签发。

有效期最长 5 分钟，且不超过签发密钥的有效期。网关校验签名、签发方、受众、过期时间和实时授权。修改或停用签发密钥会使原 JWT 失效。签名密钥用独立用途标签从 MG_MASTER_KEY 派生。

```sh
JWT=$(curl -fsS "$BASE/v1/token" -H "Authorization: Bearer $APP_KEY" \
  -H 'Content-Type: application/json' -d '{"user_id":"U1","feature":"explain"}' | jq -er .access_token)
curl "$BASE/v1/chat/completions" -H "Authorization: Bearer $JWT" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: $ANOTHER_REQUEST_ID" \
  -d '{"model":"assistant","messages":[{"role":"user","content":"Hello"}]}'
```

应用直调和用户 JWT 请求都必须发送应用内唯一的 Idempotency-Key，同一操作重试复用。智能体未传时自动生成，响应头 X-Request-Id 返回编号。跨请求去重必须由客户端提供稳定键。重放返回请求执行状态，不重放原始模型输出。显式用户或功能头与授权冲突时拒绝。

| 下游入口 | 转发条件 |
| --- | --- |
| POST /v1/chat/completions | 普通文本适配四种上游。工具、工具结果及高级参数要求 openai-chat |
| POST /v1/responses | openai-responses，强制 store=false，不支持 previous_response_id |
| POST /v1/messages | anthropic，可使用 x-api-key |
| POST /v1beta/models/{alias}:generateContent 或 :streamGenerateContent | gemini，可使用 x-goog-api-key，同样适用于 /v1/models |

以上为文本和客户端函数工具子集。仅支持 HTTP JSON 与 SSE。工具请求只选择匹配的协议，保持工具 ID、参数增量和工具结果。无兼容路由时在请求上游前拒绝。未实现托管工具、厂商文件库及实时 WebSocket。只有明确未受理的 401、402、403、429 会尝试下一个获准候选，最多两次。已输出或受理不明时禁止重投。

### 后台配置与监控

- POST /admin/apps/{app}/keys 和 PUT /admin/apps/{app}/keys/{id} 沿用 Revision、Value。应用 Key 使用空 Mode，AllowUserJWT 默认 false，Features 或 Aliases 留空表示相应范围内的全部授权。智能体使用 Mode=agent。旧版 Mode=business 在「应用接入」下保留仅签发权限。环境变量初始化的密钥仍只可停用。Value 中的 Mode、AllowUserJWT、Owner、Lanes、Expires（Unix 秒）、DailyTokens、Concurrency、MonthlyCost、LogMode、LogDays 均为平铺字段，读取配置时归入 Policy。月度成本限额仅平台可见可改。日志可跟随应用或显式设为 off、stats、content。默认仅统计。
- PUT /admin/apps/{app}/routes/{feature} 的 Value 支持 Alias、Order、Affinity、Clear。Affinity 为 0 时严格按顺序，1 至 1440 分钟时成功续期。Clear 为 true 时立即使旧绑定失效。会话按应用、功能、身份、凭证、别名隔离，使用 X-Session-ID 或 X-Claude-Code-Session-Id，也支持 session_id、prompt_cache_key。未提供标识则不绑定。内存最多 4096 条，重启清空。变更优先级仅影响未绑定请求。每次重新验证权限、模型、凭证及冷却状态。
- 平台模型 CacheHint 可选自动、off、session、prompt、ephemeral，控制对上游发送的缓存提示。仅亲和模式且有会话时自动发送。关闭提示不会禁用供应商自身的缓存。上游报告的缓存读取与新写入分开计算，亲和复用不代表实际缓存命中。
- [会员用量与成本](gateway-cost-boundary.md)说明统计维度、日期范围、核对流程与 API 字段。
- 请求在应用事务锁内检查令牌并发、当日 Token 与当月成本。0 额度表示不额外设限。按请求 JSON 字节数加最大输出估算 Token，开启日限额后未填输出上限默认 1024。成本按模型 Cap 预留。供应商返回实际用量后更新，无确切用量时保留估算。估算可能过高或过低，运营方应同时开启供应商侧硬预算。
