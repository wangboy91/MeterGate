# 第三方依赖与发布状态

MeterGate 尚未选定开源许可证。此文件只记录依赖来源，不授予项目使用许可。未获确认前不对外发布源码、镜像或二进制。

| 依赖 | 用途 | 上游许可 |
| --- | --- | --- |
| [golang-jwt/jwt](https://github.com/golang-jwt/jwt) | 短期令牌签发和验证 | MIT |
| [Gin](https://github.com/gin-gonic/gin) | HTTP 路由 | MIT |
| [pgx](https://github.com/jackc/pgx) | PostgreSQL 驱动和连接池 | MIT |
| [PostgreSQL](https://www.postgresql.org/) | 独立数据库服务 | PostgreSQL License |
| [Vue](https://github.com/vuejs/core)、[Element Plus](https://github.com/element-plus/element-plus) | 前端运行库 | MIT |
| [Vite](https://github.com/vitejs/vite)、[Vue TypeScript 工具](https://github.com/vuejs/language-tools) | 构建与类型检查 | MIT |
| [TypeScript](https://github.com/microsoft/TypeScript) | 前端类型系统 | Apache-2.0 |

版本见 go.mod、go.sum 和 frontend/package-lock.json。正式分发前需根据实际产物生成完整物料清单，复核间接依赖和 Go 运行时的许可，随包保留适用版权与许可全文。上游模型服务遵守各自服务条款。
