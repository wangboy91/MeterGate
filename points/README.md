# PointDesk 积分管理系统

独立的 Go 服务、嵌入式中文管理台和 PostgreSQL 数据库。可单独复制本目录构建。业务应用负责用户身份、支付渠道、活动资格和会员周期，在支付确认或满足赠送条件后调用积分接口。模型成本只在模型网关内统计。两个系统没有共享表、服务调用或共同登录态。

## 目录

- `backend/` 存放 Go 服务。`main.go` 负责启动，`router.go` 与 `auth.go` 处理 HTTP 和鉴权，`transaction.go` 处理事务和幂等，`configuration.go` 管理应用配置，`ledger.go` 和 `queries.go` 分别负责账本操作与查询。
- `frontend/` 存放管理台入口，`src/` 包含接口客户端、页面逻辑、组件和样式，无需 npm 构建。
- `db/` 存放数据库结构，`docs/` 存放业务接口指南与契约。`assets.go` 负责将前端、文档和建表脚本嵌入服务。

## 独立启动

准备专用的空 PostgreSQL 数据库及具有建表权限的所有者。使用 Go 1.27.1 或更高版本，在本目录执行以下命令。

```sh
export POINTS_DATABASE_URL='postgres://pointdesk:YOUR_DB_PASSWORD@127.0.0.1:5432/pointdesk?sslmode=disable'
export POINTS_ADMIN_PASSWORD="$(openssl rand -hex 24)"
export POINTS_LISTEN=127.0.0.1:18181
go build -o pointdesk ./backend
./pointdesk
```

安全保存生成的管理密码。首次启动自动执行 [db/schema.sql](db/schema.sql)。打开 [管理台](http://127.0.0.1:18181/)，使用平台账号 `admin` 和初始化密码登录。在「应用」创建应用 → 配置「积分类型」 → 配置可选的「计价方案」 → 在「接口接入」签发密钥。首次发放或授信消费后自动出现会员账户。健康检查为 `GET /health`。

- [接入指南和 curl 示例](docs/api.md)
- [OpenAPI 3.0](docs/openapi.json)
- 管理台和接口使用相同的事务逻辑。接口密钥只展示一次，服务端存储摘要。管理会话保存在积分库，有效期 8 小时。密码为 12 至 72 字节。请在可信内网运行，HTTPS 反代须保留原始 Host，并设 `POINTS_SECURE_COOKIE=1`。
- 执行 `POINTS_TEST_DATABASE_URL=... go test -count=1 ./...` 会在专用测试库创建独立的临时 schema 并在结束时清理。未设置该变量时集成测试跳过。另可执行 `go vet ./...` 和 `node --check frontend/src/app.js`。

## 后台权限

平台账号和模型网关分开管理。只有管理员表为空时才会使用 `POINTS_ADMIN_PASSWORD` 初始化平台账号 `admin`。已设置的密码以数据库中的 bcrypt 哈希为准，重启不会覆盖。该初始化账号使用既有管理密码，其他新建或重置密码的账号必须先改密再重新登录。

| 权限 | 平台管理员 | 应用管理员 |
| --- | --- | --- |
| 查看与切换应用 | 全部应用 | 仅一个绑定应用 |
| 新建应用、管理后台账号 | 允许 | 禁止 |
| 会员、发放、消费、退款、计价、业务密钥 | 全部应用 | 仅绑定应用 |
| 修改本人密码 | 允许 | 允许 |

在「平台管理 → 后台管理员」选择「新增管理员」，选择角色、绑定应用，设置临时密码。编辑账号时可以改角色、转移应用、停用、重置密码。不能通过账号管理编辑本人。资料变更立即撤销该账号的全部会话。账号管理和改密事件写入 `admin_audit`，积分操作在流水中标记 `admin:用户名`。业务密钥与账号分开授权，停用管理员时如需撤销其已签发的业务密钥，请在「接口接入」单独撤销。

管理接口要求同源会话。`POST /admin/login` 使用 `{"username":"admin","password":"..."}`，`GET /admin/me` 查询当前身份，`POST /admin/password` 接收 `current` 和 `password`。平台管理员使用 `GET /admin/administrators` 查询账号，`POST /admin/administrators` 新建，`POST /admin/administrators/{username}` 编辑。字段为 `username`、`role`（`platform` 或 `application`）、`app`、`disabled`、`password`。平台角色的 `app` 留空，编辑时留空 `password` 保留原密码。

## 核对账目

应用、会员编号和积分类型共同标识账户。余额按当前批次和未完成订单计算。消费时按来源优先级、到期时间和发放时间分摊。退回时先冲减该订单的授信，再按相反顺序回到原批次。有效期不会延长。授信仅后付可用。停用积分类型后禁止新发放、新消费与追加，仍可完成结算或退回。

按项目方案可定义例如 `text_input`、`image_hd`、`video_1080p` 的单价，业务按约定上报数量。单价单位为千分之一积分，整单只向上取整一次。可指定结算必填项目。修改方案生成新版本，建单后锁定版本与来源顺序。手动金额和固定价也可直接扣减。

同一应用的业务写入先锁定幂等键，再按实际所属会员串行记账。不同会员可以并行，变更规则使用应用独占锁。成功结果和幂等键一起提交。大流量应用上线前应压测写入吞吐，规划管理权限分工、备份和流水保留周期。积分发放按业务确认的积分数入账，无实钱收付、支付验签或定时营销任务。

## 单机与多实例

默认一个进程。小机器可在 `POINTS_DATABASE_URL` 连接串加入 `pool_max_conns=5`，按实际负载调整。另启进程时使用相同主库、不同监听地址，例如在另一个终端执行 `POINTS_LISTEN=127.0.0.1:18183 ./pointdesk`。所有实例使用同一构建版本，管理会话、业务密钥、账本和幂等结果存在 PostgreSQL 中。建表过程持有数据库事务锁，新增索引需评估已有数据量并安排维护窗口。不要混跑采用不同锁策略的版本。

负载均衡器转发原 Host 和 Cookie，统一限制登录频率。应用层登录限速为进程级。检查 `GET /health` 返回 200 再接入流量。总连接数按每个进程的连接池上限累计。故障切换后先确认主库唯一和已提交记录完整，再按原键重试。数据库可用性、全量报表开销与热点会员写入仍须单独评估。
