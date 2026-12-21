# 单机开发与运维说明

## 首次启动

开发机准备 go.mod 指定的 Go、Node.js 22.12+、PostgreSQL 18 和 psql。使用专用空库，运行角色只需访问业务表和序列。迁移角色与运行角色分开。以下为 Linux 示例，连接串从本机机密管理工具注入。

```sh
psql "$MIGRATION_DATABASE_URL" -v ON_ERROR_STOP=1 -f db/001.sql
psql "$MIGRATION_DATABASE_URL" -v ON_ERROR_STOP=1 -f db/002.sql
psql "$MIGRATION_DATABASE_URL" -v ON_ERROR_STOP=1 -f db/003.sql
psql "$MIGRATION_DATABASE_URL" -v ON_ERROR_STOP=1 -f db/004.sql
npm ci --prefix web --ignore-scripts
npm run build --prefix web
CGO_ENABLED=0 go build -tags nomsgpack,console -o metergate .
cp config.example.json config.json
```

新库按顺序执行 001.sql 至 004.sql。v0.3 已迁移的库只需执行 004.sql，其他旧库按版本补齐缺失的迁移。001.sql 重复执行会报错。迁移都带事务。由 DBA 向运行角色授予目标 schema 的 USAGE、表的 SELECT/INSERT/UPDATE/DELETE 和序列 USAGE，禁止授予建库权限。升级前备份，逐个审核编号迁移。回滚优先切回兼容二进制，禁止重建账本。当前没有自动迁移器。

配置文件只放环境变量名。运行账号注入以下变量并从配置所在目录运行 `./metergate`。

| 变量 | 用途 |
| --- | --- |
| DATABASE_URL | 运行角色 PostgreSQL 连接串，开发测试库另用 TEST_DATABASE_URL |
| MG_CALL、MG_FINANCE | 分别用于调用和发放资金。每个应用各自提供不同的随机密钥，至少 32 字节。只给可信业务后端 |
| MG_ADMIN_USER、MG_ADMIN_PASSWORD | 空管理员表首次启动时创建平台管理员，默认账号 admin，密码至少 10 字节。首次登录强制改密 |
| MG_MASTER_KEY | Base64 编码的随机 32 字节 AES 主密钥，用于加密后台维护的供应商凭证。独立备份，服务重启时提供相同值 |
| MG_SECURE_COOKIE | TLS 由反向代理终止时设为 1，管理会话 Cookie 仅经 HTTPS 发送 |
| MG_LISTEN | 默认 127.0.0.1:8080 |
| MG_AUDIT | 可选旧版平台只读审计接口密钥 |
| MG_UPSTREAM、MG_AUDIO | 对应连接的供应商密钥。未设置的连接不参与路由。音频地址与模型是占位示例 |

检查 `http://127.0.0.1:8080/health`，浏览器访问 `/console/`。登录后改初始密码，平台可新增供应商、模型、别名、应用与管理员。应用管理员只看所属工作区。首次启动将 config.json 导入 PostgreSQL，后续以数据库配置为准。空配置也可从后台建模。后续编辑保存即生效，已有请求持有捕获的配置版本。新密钥产生后只展示一次。后台输入的上游密钥加密保存，环境变量方式保留用于部署方管理凭证。新环境变量需采用 MG_PROVIDER_ 前缀，或使用已有 MG_UPSTREAM、MG_AUDIO。修改主密钥需要单独迁移。

使用企业受控 HTTPS 入口，转发原始 Host，保护 /admin、/console 和旧 /internal。管理员会话有效期 8 小时，改密、重置和停用会撤销旧会话。启动恢复已确认受理的媒体任务查询，遗留受理未知的 sent 转 review。

## 配置语义

- Apps 的键为应用 ID。每应用有独立调用身份及多个积分类型。历史积分迁移到 general。X-External-User-Id 由业务服务绑定真实用户，网关不管理会员周期和等级。不同操作使用不同 Idempotency-Key，在应用内全局唯一。发分建议使用来源前缀加业务单号。相同键不同参数返回 409。成功重试只保留状态，调用方自行保存原始输出。
- Features 的键为功能编码。Routes 按公开别名列出有序连接 ID。只可选择该功能 Lane 对应的 free、pass 或 paid 连接。连接独立配置真实模型、完整 HTTPS URL、密钥变量与 Kind。语音 Voices 把通用音色映射为供应商音色。平台只定义别名候选和应用授权。应用按功能和候选别名调整顺序。配置保存后新请求直接使用新版本。
- Price 为固定预扣积分，PerK 非零时 Price 是冻结上限，按总 Token、字符或音频秒数乘 PerK 再除以 1000 向上取整。超预留保留 review。Order 为 true 时单独建单冻结固定价，Required 定义封单前至少各有一条成功记录的类型。业务服务负责验证生成质量，未交付时提交 delivered=false。未知受理须先核对。
- Daily、UserDaily、功能 Daily 是按 UTC 当日的估算成本上限，单位微美元。Cap 为单次预算预留值，Input/Output 是每千计量单位微美元。调用前在应用级短事务内同时检查三类预算，确认用量后以估算成本替代预留，未知用量仍占预留。Limit、UserLimit 控制在途数。必须按厂商的最大输入、输出和费率设置保守上界。这里没有实时账单同步，不能提供硬性现金上限。
- **免费与订阅标签仅约束连接选择**。必须在供应商侧禁用自动充值和超额计费，确认模型可用与密钥预算，未确认时不要配置密钥。Vercel 为可选的 OpenAI 兼容上游。429 冷却 1 分钟，401、402、403 冷却 15 分钟，仅内存生效。对话遇这些明确拒绝最多尝试两个同通道候选。超时、断流、未知响应不重投。
- 对话支持 messages、temperature、max_tokens、response_format 和 stream。已接入 OpenAI Chat Completions、Responses、Anthropic Messages 和 Gemini 的基础文本适配器，后两类等需按真实厂商验证能力，Anthropic 目前跳过 JSON 模式。JSON 模式检查输出是合法 JSON，严格业务 schema 由应用校验。资产为受限本地暂存，应用和外部用户共同决定访问范围。WAV 上传要求标准 44 字节头、PCM16、单声道 16 kHz。含 Base64 的 JSON 最多 1 MiB，建议录音不超过 20 秒。转写走 multipart，合成只支持 MP3，返回文件不超过 4 MiB。任务返回 202 后查状态，完成后凭 asset_id 下载或读取 text。文件一小时后禁止读取，后台每五分钟清理。需限制目录磁盘配额和权限，接入受控对象存储前只用于联调。
- 仅授权应用后端访问。正文、原始音频和密钥不得进入代理日志。默认记录尝试的连接、模型、HTTP 状态、计量和估算成本。可选调用日志独立支持关闭、仅统计及统计与限长正文，默认 7 天到期。精确功能和别名规则覆盖应用默认值；只保存新请求，正文按字段脱敏，过期清理不删除原账务与用量。流水事件表示状态转换，不能直接相加计余额。到期通过查询过滤，已过期批次退款后仍不可用。冲正仅限未占用且未消费的整批。

## 验收与发布边界

```sh
# TEST_DATABASE_URL 指向可创建临时 schema 的专用测试库
go test -count=1 -tags nomsgpack,console ./...
go vet -tags nomsgpack,console ./...
docker run --rm -v "$PWD:/src" -w /src sqlc/sqlc:1.30.0 generate
```

未设置 TEST_DATABASE_URL 时集成测试跳过。测试使用本地 TLS 替身，禁止把生产密钥交给测试。单机建议 1 核 1 GB，连接池最多 5 条（含实例锁），文本全局 8 个在途，音频执行位 1 个。可从 GOMEMLIMIT=160MiB、GOMAXPROCS=1、PostgreSQL shared_buffers=64MB、work_mem=1MB 开始测量。软内存目标不能替代系统监控。

正式上线前需验证至少 30 分钟的流式与媒体混合负载、内存和磁盘峰值、并发余额、上游实账、异常补结、日志保留、异机备份和恢复。已提供文本 SSE、图像视频语音统一及原生适配、多积分类型、预扣/后扣、授信、明细组合订单、人工核对及媒体任务恢复。仍需联调真实厂商与账单自动对账、实时 WebSocket、跨机多实例及长期容量压测。支付、会员和音频授权由接入方负责。

## Local verification record

- Linux amd64 binary including the console, PostgreSQL 18 and the integration test ran in the same isolated container with CPU quota 100000/100000 and memory.max 1073741824 bytes.
- Three TestFlow runs passed with GOMAXPROCS=1 and GOMEMLIMIT=160MiB. The container reported zero OOM and OOM-kill events. A fresh initial migration and HTTP checks for /health and /console/ succeeded.
- Requests used local TLS test doubles. No actual supplier account, model quality, streaming behavior, production concurrency, long-running stability or cost reconciliation was tested. Container limits exclude host OS overhead.

## 0.3 积分及订单

积分类型的 CreditLimit 默认 0，预扣仅使用可用积分，后扣先记录在途占用，可按类型设置有限授信。充值按类型优先填补欠款，随后计入可用余额。退款释放原批次，过期赠分不会复活。每笔消费锁定所属类型及计价方案。固定价、按用量、仅计量和固定/累加组合订单共用账务。Rate 的 Milli 为每单位千分之一积分：普通输入 Token 2 分/千填 2，视频 6 分/秒填 6000。规格费率优先精确匹配。累计后一次向上取整。

组合订单可追加预算并登记已配置的内部业务项目。每个项目、模型调用与封单都使用独立幂等键。超预算或欠款不足结算时保持原占用和应付额，/v1/settlements 由财务明确续结。未知用量由平台核对后处理。已受理的生成任务不会因模型切换而重投。媒体详细配置见 [适配说明](media-adapters.md)。

模型配置 CostUnit 可使用 units（文本 Token 或实际媒体数量）或 tokens（厂商报告 Token）。Input、Output 为每千单位微美元，缺少计费单位时成本未知，禁止从估算值当作实际结算。后台配置样例中的供应商模型保持停用和占位名称，接入前必须填真实模型、能力、费率、预算和凭证。
