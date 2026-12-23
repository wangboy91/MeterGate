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
| PUT | /admin/apps/{app}/features/{id} | Name、Price、PerK、Currency、DebitMode、Rates、Order、Required、Limit、Disabled。平台还管理 Lane、Daily |
| POST | /admin/apps/{app}/features/{id}/quote | Kind、Spec、Input、Output、Cached，使用当前计价规则试算积分和配置版本，不产生请求或扣减 |
| PUT | /admin/apps/{app}/routes/{id} | Alias、Order、Remove。id 为功能编码，Order 为当前别名候选上游 ID 的顺序 |
| POST | /admin/apps/{app}/keys | Name、Finance、Native、Disabled、Features、Aliases。仅创建时返回 token |
| PUT | /admin/apps/{app}/keys/{id} | 更新名称、权限范围或启停。用途固定 |
| PUT | /admin/apps/{app}/point-types/{id} | Name、CreditLimit、Disabled 管理独立积分类型 |
| PUT | /admin/apps/{app}/log-policy | Policy 与 Rules，精确的 Feature + Alias 组合覆盖默认策略 |

该版本使用 PostgreSQL 持久化完整配置文档。保存前校验引用关系、应用授权、模型类型及预算通道。保存事务同步写入授权审计，提交后发布新内存配置。

### 调用闭环

1. 平台新增 Vercel AI Gateway 供应商，BaseURL 为 `https://ai-gateway.vercel.sh`，填写独立上游 API Key。
2. 新增上游模型，选择 openai-chat、路径 /v1/chat/completions 和实际厂商模型 ID。
3. 创建公开别名并绑定一个或多个同类型模型，授权应用。
4. 应用创建功能，进入功能路由启用该别名并配置调用顺序，创建应用 Key。
5. 下游继续使用已有的应用 Key、功能编码和别名。后台发布排序、启停或授权时立即生效。新绑定会加入适用通道的候选末尾。移除授权或绑定会同步排除候选。功能路由页提供调用参数、实际测试调用和最近调用，测试需要该应用有效的调用 Key 与外部用户 ID，按当前功能正常计费。文本测试可选择流式输出和最大输出 Token，逐段显示内容及最终用量、积分结算；流式响应中断后可从调用详情核对状态。可附加 `X-MeterGate-Application` 请求头约束 Key 必须属于当前应用。
6. 当前适配器覆盖四种文本协议及 SSE、火山与阿里的生图、视频及语音，支持开放模型别名和受授权原生媒体代理。真实厂商的具体参数和规格须逐个联调。

### 火山方舟 Agent Plan 订阅通道

Agent Plan 使用专属 Key，OpenAI Chat 兼容 Base URL 为 `https://ark.cn-beijing.volces.com/api/plan/v3`，模型请求路径为 `/chat/completions`。将该连接登记为独立供应商，模型通道使用 `pass`。同一个公开模型别名可同时绑定订阅与按量付费候选，应用功能只会选择平台授权通道的候选。

套餐用量由火山方舟按 AFP 计量。当前网关记录实际 Token 和业务积分，套餐余额、到期及 AFP 账单以供应商为准。需要限定在套餐内时，应在火山方舟控制台关闭模型超额后付费。参考 [Agent Plan 接入文档](https://docs.volcengine.com/docs/ark/agent-plan-personal-other-tools?lang=zh) 与 [套餐超额后付费规则](https://docs.volcengine.com/docs/ark/agent-plan-personal-over-quota-postpaid-rules?lang=en)。

## 运营查询

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | /admin/overview | 平台应用汇总、调用、待核对及估算成本 |
| GET | /admin/activity | 操作审计，应用管理员仅自己的事件 |
| GET | /admin/apps/{app}/records/{kind}?q=&offset=0 | orders、requests、attempts、tasks、members、logs 每页最多 100 条，q 精确匹配相应编号。requests 额外支持 feature、alias 组合筛选 |
| GET | /admin/apps/{app}/requests/{id} | 请求、应用 Key 编号、配置和计价快照、每次上游尝试、积分流水，日志正文在启用且未过期时返回 |
| GET | /admin/apps/{app}/wallet/{member} | 钱包、批次及流水，支持 before 游标 |
| POST | /admin/apps/{app}/wallet/{member}/{action} | grants、refunds、reversals、settlements。使用 Idempotency-Key。Amount 为整数积分，字段 Currency、Amount、ExpiresAt、Reference |
| GET | /admin/apps/{app}/orders/{id} | 订单及子请求详情 |
| POST | /admin/apps/{app}/orders/{action} | start、budget、finish，字段 Member、Feature、OrderID、ID、Amount、Delivered |
| GET | /admin/apps/{app}/tasks/{id} | 媒体任务及归属、结果与结算 |
| POST | /admin/apps/{app}/tasks/{id}/cancel | 提交取消请求 |
| POST | /admin/apps/{app}/reconcile/{id} | 平台核对未知用量或未交付，独立保存依据 |
| POST | /admin/apps/{app}/attempts/{id}/cost | 平台按尝试编号核实实际成本，字段 Attempt、Cost（微美元）、Evidence，不改变会员积分 |
| GET | /admin/apps/{app}/logs/{id} | 仅授权且未过期的日志正文与模式 |
| GET | /v1/models | 应用调用 Key 查询获准的公开别名，可使用 X-Feature-Code 进一步筛选 |

应用管理员在调用尝试或用量页面只能查看本应用，成本与预算占用仅返回给平台管理员。正文日志默认仅统计，启用内容后单段截取 8 KiB，保留期默认 7 天。原始音频、凭证及认证头不进入日志。即使日志关闭或过期，账务和每次尝试仍可以通过调用详情追溯。既有历史记录在升级 004.sql 后可能没有调用 Key 编号，新的请求会记录非秘密编号。
