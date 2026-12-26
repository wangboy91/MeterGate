# 单机开发与运维说明

## 首次启动

开发机准备 go.mod 指定的 Go、Node.js 22.12+、PostgreSQL 18 和 psql。使用专用空库，运行角色只需访问业务表和序列。迁移角色与运行角色分开。以下命令在网关项目根目录执行，为 Linux 示例，连接串从本机机密管理工具注入。

```sh
psql "$MIGRATION_DATABASE_URL" -v ON_ERROR_STOP=1 -f db/001.sql
psql "$MIGRATION_DATABASE_URL" -v ON_ERROR_STOP=1 -f db/002-text-nodes.sql
npm ci --prefix frontend --ignore-scripts
npm run build --prefix frontend
CGO_ENABLED=0 go build -tags nomsgpack,console -o metergate ./backend
cp config.example.json config.json
```

仅支持专用新库。在空 schema 依次执行 `db/001.sql` 和 `db/002-text-nodes.sql`，由 DBA 向运行角色授予目标 schema 的 USAGE、表的 SELECT/INSERT/UPDATE/DELETE 和序列 USAGE。已使用本项目拆分后的 001 结构且无 daily_budget 表时，备份数据库、停写并单独执行 002 一次，再授权新表并启动新版。002 需要锁表并从历史尝试回填，预留窗口和磁盘空间。不要混跑旧程序。更早的耦合版库和配置不能直接接入。切换时使用新连接串和新配置，保留原实例备份。

配置文件只放环境变量名。运行账号注入以下变量并从配置所在目录运行 `./metergate`。

| 变量 | 用途 |
| --- | --- |
| DATABASE_URL | 运行角色 PostgreSQL 连接串，开发测试库另用 TEST_DATABASE_URL |
| MG_CALL | 示范应用的调用密钥。每个应用使用独立随机密钥，至少 32 字节。只提供给可信业务后端 |
| MG_ADMIN_USER、MG_ADMIN_PASSWORD | 空管理员表首次启动时创建平台管理员，默认账号 admin，密码至少 10 字节。首次登录强制改密 |
| MG_MASTER_KEY | Base64 编码的随机 32 字节 AES 主密钥，用于加密后台维护的供应商凭证。独立备份，服务重启时提供相同值 |
| MG_SECURE_COOKIE | TLS 由反向代理终止时设为 1，管理会话 Cookie 仅经 HTTPS 发送 |
| MG_LISTEN | 默认 127.0.0.1:8080 |
| MG_AUDIT | 可选旧版平台只读审计接口密钥 |
| MG_UPSTREAM、MG_AUDIO | 对应连接的供应商密钥。未设置的连接不参与路由。音频地址与模型是占位示例 |

检查 `http://127.0.0.1:8080/health`，浏览器访问 `/console/`。登录后改初始密码，平台可新增供应商、模型、别名、应用与管理员。应用管理员只看所属工作区。首次启动将 config.json 导入 PostgreSQL，后续以数据库配置为准。空配置也可从后台建模。后续编辑保存即生效，已有请求持有捕获的配置版本。新密钥产生后只展示一次。后台输入的上游密钥加密保存，环境变量方式保留用于部署方管理凭证。新环境变量需采用 MG_PROVIDER_ 前缀，或使用已有 MG_UPSTREAM、MG_AUDIO。修改主密钥需要单独迁移。

使用企业受控 HTTPS 入口，转发原始 Host，保护 /admin、/console 和旧 /internal。管理员会话有效期 8 小时，改密、重置和停用会撤销旧会话。启动恢复已确认受理的媒体任务查询，遗留受理未知的 running 转 review。

## 配置语义

- Apps 的键为应用 ID。外部用户 ID 由业务后端验证，按应用隔离。同一逻辑请求重试使用同一个 Idempotency-Key，同一应用内相同编号但参数不同返回 409。调用方自行保存原始输出。
- Features 的键为功能编码。Routes 按公开别名列出有序连接 ID。默认只使用该功能 Lane 对应的 free、pass 或 paid 连接。新增文本凭证可使用平台和令牌同时批准的额外通道。连接独立配置真实模型、完整 HTTPS URL、密钥变量与 Kind。语音 Voices 把通用音色映射为供应商音色。平台只定义别名候选和应用授权。应用按功能和候选别名调整顺序。配置保存后新请求直接使用新版本。
- Daily、UserDaily、功能 Daily 是按 UTC 当日的估算成本上限，单位微美元。Cap 为单次预算预留值，Input/Output 是每千计量单位微美元。调用前在应用级短事务内同时检查三类预算，确认用量后以估算成本替代预留，未知用量仍占预留。Limit、UserLimit 控制在途数。必须按厂商的最大输入、输出和费率设置保守上界。这里没有实时账单同步，不能提供硬性现金上限。
- **免费与订阅标签仅约束连接选择**。必须在供应商侧禁用超额付费，确认模型可用与密钥预算，未确认时不要配置密钥。Vercel 为可选的 OpenAI 兼容上游。429 冷却 1 分钟，401、402、403 冷却 15 分钟，仅内存生效。对话遇这些明确拒绝最多尝试两个授权候选。超时、断流、未知响应不重投。
- 对话支持 messages、temperature、max_tokens、response_format 和 stream。已接入 OpenAI Chat Completions、Responses、Anthropic Messages 和 Gemini 的基础文本适配器，后两类等需按真实厂商验证能力，Anthropic 目前跳过 JSON 模式。JSON 模式检查输出是合法 JSON，严格业务 schema 由应用校验。资产为受限本地暂存，应用和外部用户共同决定访问范围。WAV 上传要求标准 44 字节头、PCM16、单声道 16 kHz。含 Base64 的 JSON 最多 1 MiB，建议录音不超过 20 秒。转写走 multipart，合成默认 MP3，其他格式取决于适配器，返回文件不超过 4 MiB。任务返回 202 后查状态，完成后凭 asset_id 下载或读取 text。文件一小时后禁止读取，后台每五分钟清理。需限制目录磁盘配额和权限，接入受控对象存储前只用于联调。
- 应用 Key 仅保存在可信后端，支持直接调用，也可在高级设置中开启用户 JWT 签发。受控智能体使用单独签发的限权 API Key。详见 [接入授权](admin-api.md#文本接入与令牌管理)。正文、原始音频和密钥不得进入代理日志。默认记录尝试的连接、模型、HTTP 状态、计量和估算成本。可选调用日志独立支持关闭、仅统计及统计与限长正文，默认 7 天到期。精确功能和别名规则覆盖应用默认值。只保存新请求，正文按字段脱敏，过期清理不影响调用明细与成本。

## 验收与发布边界

```sh
# TEST_DATABASE_URL 指向可创建临时 schema 的专用测试库
go test -count=1 -tags nomsgpack,console ./...
go vet -tags nomsgpack,console ./...
```

未设置 TEST_DATABASE_URL 时集成测试跳过。测试使用本地 TLS 替身，禁止把生产密钥交给测试。单机建议 1 核 1 GB，连接池最多 5 条（含实例锁），每进程默认 8 个文本在途，音频执行位 1 个。可从 GOMEMLIMIT=160MiB、GOMAXPROCS=1、PostgreSQL shared_buffers=64MB、work_mem=1MB 开始测量。软内存目标不能替代系统监控。


模型费率、成本预留与用量报表详见[统计说明](gateway-cost-boundary.md)。上线前需验证流式与媒体混合负载、峰值资源、上游实账核对、日志保留及备份恢复。

## 文本横向扩展

默认不设置 `MG_TEXT_NODE`，启动一个完整主节点。它持有实例锁，负责管理、配置、模型列表、JWT 签发、原生接口、媒体、日志清理与文本。数据库需要支持会话级锁，使用直连或会话级连接池，不能经过事务级连接复用。`GET /health` 探测数据库连接，不能代替模型可用性检查。

主节点初始化后，可在相同版本、相同主库、相同 `MG_MASTER_KEY` 和供应商、应用环境变量下启动额外进程。管理密码只需在主节点初始化时提供。

```sh
MG_TEXT_NODE=text-01 MG_LISTEN=127.0.0.1:8081 MG_TEXT_SLOTS=8 MG_DB_CONNECTIONS=5 ./metergate
# 第二个终端，沿用同一组连接和密钥变量
MG_TEXT_NODE=text-02 MG_LISTEN=127.0.0.1:8082 MG_TEXT_SLOTS=8 MG_DB_CONNECTIONS=5 ./metergate
```

- 负载均衡只将 POST 到 `/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1beta/models/{action}`、`/v1/models/{action}` 分配给文本池。应用核对接口 `GET /v1/requests/{id}`、`POST /v1/requests/{id}/close` 也可由任一文本节点处理，其他请求回主节点。关闭 SSE 代理缓冲和自动重投。尽量按会话粘滞，亲和与冷却只在单个进程内生效。
- 节点名称需稳定且唯一，字符规则与请求号相同。重名进程会退出。启动时只恢复本节点遗留的运行中请求并转待核对，绝不自动重新生成。缩容先摘流、等流式与普通请求结束，确认 `SELECT execution_node,count(*) FROM requests WHERE state='running' GROUP BY execution_node`。故障后用原名重启再核对。失去实例锁连接时进程会在心跳检查失败后退出，外部守护进程负责拉起。
- 每个文本节点在新调用鉴权前读取主库配置版本，变化时重新载入，数据库异常时拒绝新请求。在途请求仍使用原快照。不要连接异步只读副本。主节点仍为单实例，扩文本节点不会增加媒体并发或提供主节点自动故障转移。
- `MG_TEXT_SLOTS` 每进程默认 8，范围 1–4096。`MG_DB_CONNECTIONS` 默认 5，范围 3–512，包含 1 条实例锁连接。上限仅用于配置校验。所有节点共享应用、会员、功能及凭证预算与在途限制，同一应用的准入、追加预算、切换上游、凭证日 Token 校验和人工更正仍由数据库应用锁协调。普通文本完成且未超出预留、未启用凭证日 Token 上限时，只更新本次请求和尝试，日预算触发器仍会锁对应聚合行。调高执行位前先核查内存、上游限制与总连接预算。
- `daily_budget` 由 attempts 触发器同事务更新，维度为应用、会员、功能、密钥，按尝试发生日 UTC 累计核实金额、估算或未知预留。不能跨维度求和。不要禁用触发器、直接改请求归属或清空明细。按会员展示的报表仍以原始明细为准。

### 过载与异常核对

- 每个进程按应用散列分组，在获取数据库连接前限制准入，组内排队和等待写入名额共用 350 ms，超时返回 `429 busy`。散列碰撞可能让不同应用短暂排队。该期限不含后续数据库事务或上游耗时。监控 429、5xx、连接池等待、数据库锁等待和待核对数。
- 后台每分钟检查本节点运行超过 10 分钟的文本请求，每轮最多 200 笔，转为 `review` 并保留预算。节点离线需要以原名恢复。超时后业务端按[核对协议](integration.md)处理，查不到不能直接退分。只有确认未执行或已失败才走业务取消，未知结果交由人工核对。
- 可选调用日志使用每进程 1,024 条队列，最多 64 条成批写入，25 ms 定时刷新。队列满、写入失败或进程退出可能丢失日志。核账应使用同步落库的请求、尝试与预算明细。
