# 模型网关与积分管理

仓库包含两个可以分别复制、构建和部署的 Go 项目。每个项目独立维护依赖、前端、后端、数据库与接口文档。业务应用通过 HTTP 调用两个服务。

| 项目 | 管理台 | 后端 | 前端 | 数据库 | 接口文档 |
| --- | --- | --- | --- | --- | --- |
| [MeterGate 模型网关](gateway/README.md) | [会员用量](http://127.0.0.1:18180/console/) | [Go](gateway/backend/) | [Vue](gateway/frontend/) | [SQL](gateway/db/) | [API](gateway/docs/api.json) |
| [PointDesk 积分系统](points/README.md) | [积分管理](http://127.0.0.1:18181/) | [Go](points/backend/) | [原生 JavaScript](points/frontend/) | [SQL](points/db/schema.sql) | [API](points/docs/api.md) |

[松果文案社](example/copyshop/README.md) 是跨系统联调示例，演示充值、赠送、模型调用、按量结算和失败后释放预留。两个项目均可独立运行，无需启动示例。

## 先看这三份说明

1. [业务接入与验收](docs/integration.md)给出一次模型消费的完整调用顺序、编号规则、异常恢复和联调结果。
2. [单机部署与扩容评审](docs/capacity.md)列出已实现的多节点能力、百万及千万注册用户的容量估算、瓶颈和验收条件。参阅[本地压测基线](docs/local-benchmark.md)和[优化后对照](docs/benchmark-after.md)。
3. [网关业务接口](gateway/docs/integration.md)与[积分业务接口](points/docs/api.md)可随各自项目独立交付。网关新库按顺序执行 `gateway/db/001.sql` 和 `gateway/db/002-text-nodes.sql`。

默认在一台主机上运行两个独立服务和一套 PostgreSQL，各服务使用自己的库和账号。可仅部署其中一个服务。无需 Redis、消息队列或容器编排。下方脚本用于本地预览，正式部署请使用各项目的常规构建，排除模拟供应商和示例站。

## Windows 双系统预览

在仓库根目录启动 Docker Desktop，准备 Go 和 Node.js，首次执行 `npm ci --prefix gateway/frontend --ignore-scripts` 和 `npm run build --prefix gateway/frontend`。两个服务可以各自启动或重启。

```powershell
.\local-preview.ps1 -Service gateway
.\local-preview.ps1 -Service points
# 也可 .\local-preview.ps1 -Service both
# 停止指定管理台，保留数据库
.\local-preview.ps1 -Service points -Stop
```

脚本使用本机回环地址，网关端口 18180、积分端口 18181。独立容器 `metergate-pointdesk-local` 提供 PostgreSQL 18，端口 55548，两个数据库 `meter_demo` 和 `point_demo` 分别由不同用户持有。随机初始凭据在忽略目录 `.local-dual/credentials.json` 的 `gatewayAdmin` 和 `pointsAdmin`，两套系统的平台账号均为 `admin`，初始密码各自独立，网关初次登录需改密。脚本不会清空原有数据。预览服务需重新构建后才会反映嵌入式页面变更。

启动示例应用需 Python 3.10 及以上版本。在仓库根目录执行 `.\example\copyshop\start.ps1`，打开[会员创作演示](http://127.0.0.1:18182/)。如变更了平台密码，须同步更新本机 `.local-dual/credentials.json` 内对应的 `gatewayAdmin` 或 `pointsAdmin`，仅供预览配置脚本使用。

## 开发与验证

在各自项目根目录执行 Go 命令。网关需要先在 `gateway/frontend` 构建管理台，使用 `go test -tags nomsgpack,console ./...` 验证。积分项目直接执行 `go test ./...`。数据库测试分别读取 `TEST_DATABASE_URL` 和 `POINTS_TEST_DATABASE_URL`，连接各自的测试库。具体环境变量及部署步骤见上表的项目说明。
