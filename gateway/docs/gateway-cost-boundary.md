# 按应用和会员统计模型用量与成本

会员以 `(app, member)` 标识。网关从凭证确定应用，从可信业务后端的 `X-External-User-Id`、智能体绑定用户或 JWT 的 `sub` 取得会员 ID。相同外部 ID 在不同应用里独立统计。会员资料、权益、定价和业务交付由接入方管理。

## 查询

使用管理会话访问 `GET /admin/apps/{app}/records/usage`。应用管理员只能看自己的用量，金额、费率、预算与缓存节省估算仅对平台管理员开放。

| 目标 | 示例查询参数 |
| --- | --- |
| 本月的每位会员 | `?by=member&period=month` |
| U1 今天使用过哪些模型 | `?member=U1&by=model&period=day` |
| U1 使用某个模型的逐次请求 | `?member=U1&model=example&by=request&period=all` |
| U1 某段时间内的功能汇总 | `?member=U1&by=feature&from=2025-01-01&to=2025-01-31` |
| 当前应用指定功能的合计 | `?feature=explain&by=total&period=all` |

- `by` 还支持 `key`、`alias`、`modality`、`session`。会话维度只列出有会话摘要的记录。`total` 按应用去重合计。
- `member`、`feature`、`model` 组合精确筛选。`q` 在会员、请求号、Key 编号、会话摘要、功能、别名、模型中精确匹配任一项。查询单一会员时使用 `member`。
- 按每次尝试的开始时间归属 UTC 自然日。默认本月，`from` 和 `to` 同时指定时覆盖 `period`，含起止日期。按最后一次尝试倒序，每页最多 100 行，`offset` 从 0 开始。无匹配时返回空数组。
- 请求详情使用 `GET /admin/apps/{app}/requests/{id}`，展示同一请求的全部尝试。正文日志关闭或过期后仍可查看用量和上游成本。

## 计量

`requests` 表的主键是应用与请求号。`attempts` 表按应用、请求号、尝试序号保存上游记录。客户端重复请求、SSE 分片、任务轮询不会增加生成次数。一次请求先被 A 限流，再由 B 成功响应，记 1 个请求、2 次尝试。按模型分组时两个模型各有一个请求，不能直接相加得到应用请求数。

| 字段 | 含义 |
| --- | --- |
| requests、attempts、failures | 去重请求数、尝试数、HTTP 状态码 ≥ 400 的尝试数 |
| failed_requests、running、review | 失败或取消的请求、执行中请求、结果待核对请求 |
| input、output、cached、written | 文本输入、输出、缓存读取、缓存写入 Token。后两项都包含在输入内 |
| images、video_seconds、speech_characters、audio_seconds | 图片张数、视频秒数、合成字符、转写秒数。原生媒体按厂商返回情况记量 |
| unknown | 用量缺失的尝试数，排除明确拒绝的请求。已知数量可累计，缺失部分仍待核对 |
| pinned、last | 命中会话亲和的去重请求数、最后尝试时间 |

## 成本与预算

金额以整数微美元存储，1 美元等于 1,000,000 微美元。费率单位为每千单位微美元。`CostUnit=units` 使用文本 Token 或媒体实际数量，媒体的 `tokens` 模式使用厂商报告的 Token 计价，原始数量仍按对应媒体单位展示。调用时冻结上游费率快照，后续调整费率不会改变既有明细。

每次尝试只进入下列一类。

1. 已核实金额 `confirmed_cost`，含核实为零的记录。
2. 没有核实金额且可以按用量估算时，计入 `estimated_cost`。缓存读写按各自费率，未单独配置则沿用输入费率。每次尝试计算后向上取整。
3. 无法估算且尚未核实的尝试计入 `unknown_cost`。`reserved` 只累计这些尝试的预留上限。订阅通道无分摊费率时保留待核对。

汇总中的 `cost = confirmed_cost + estimated_cost`。预算检查还计入 `reserved`。尝试详情的 `cost` 保留原始估算，`confirmed_cost` 单独列出，`reserved` 是调用时预留的上限。`savings` 只比较普通输入与缓存费率的估算差额。

平台可用 `POST /admin/apps/{app}/attempts/{id}/cost` 按尝试核实金额。用量和执行状态通过 `POST /admin/apps/{app}/reconcile/{id}` 核对。核实金额不会因补录用量被覆盖。失败或取消的执行仍可产生成本，成功也可能缺少用量。

## 可重复验算

[会员报表测试](../backend/usage_test.go)构造同一应用中两个会员，另一应用复用会员和请求号。U1 有 5 个请求、6 次上游尝试，文本输入 1,000、输出 100 Token，图片 2 张、视频 5 秒、语音合成 50 字符。初始已知成本 525 微美元，另有 1,000 微美元预留。将一笔 280 的估算核实为 260 后，已知成本为 505。另一笔核实为零后释放预留，再补录 12 秒转写时长，已知成本仍为 505。
