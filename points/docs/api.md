# PointDesk 业务接入指南

访问管理台，创建应用和积分类型，在「接口接入」创建密钥。服务端以 Authorization: Bearer <key> 调用，应用由密钥决定。业务后端必须从已验证的用户身份取得 member，不能让客户端指定别人的会员编号或直接持有密钥。所有时间为 RFC 3339。积分数为整数，数量或单价单次上限 10 亿。编号为 1 至 128 个英文字母、数字或 `_ . : @ -`，不能为单独的 `.` 和 `..`。POST 请求体上限 128 KiB。

所有写入使用 POST、Content-Type: application/json 和应用内唯一的 Idempotency-Key。网络重试必须复用原键和参数。成功时返回 HTTP 200。重放返回第一次的结果及 Idempotent-Replay: true，余额是当时的快照。相同键不同参数返回 409。失败会回滚，业务状态 pending 除外。新的业务操作必须换键，特别是追加预算和多次部分退款。

## 示例

假设已创建创作积分 creative，使用 all 密钥验证全流程。实际接入建议拆分 fund、spend 和 read。

```sh
base=http://127.0.0.1:18181/api/v1
auth="Authorization: Bearer $POINTS_KEY"
post() {
  curl -sS "$base/$1" -H "$auth" -H 'Content-Type: application/json' -H "Idempotency-Key: $2" -d "$3"
}
post grant pay-001 '{"id":"payment-001","member":"M001","currency":"creative","amount":100,"source":"purchase"}'
post open hold-001 '{"id":"order-001","member":"M001","currency":"creative","amount":60,"mode":"pre"}'
post settle done-001 '{"order_id":"order-001","amount":43}'
curl -sS "$base/order?id=order-001" -H "$auth"
post refund refund-001 '{"order_id":"order-001","amount":43}'
curl -sS "$base/accounts?member=M001" -H "$auth"
```

示例的可用积分依次为 100、40、57、100。再次执行同一组命令只重放。换一组业务编号和幂等键才会产生新流水。

## 按量结算

在控制台创建方案 studio，使用 creative，预扣，按项目定义 {"script_in":2,"script_out":4,"image":4000,"video":6000}。每单位单价为千分之一积分，在整个订单内求和后向上取整。以下以新建的版本 1 为例。

```sh
curl -sSG "$base/quote" -H "$auth" --data-urlencode 'plan=studio' --data-urlencode 'quantities={"script_in":1500,"script_out":500,"image":2,"video":5}'
post open hold-002 '{"id":"order-002","member":"M001","plan":"studio","version":1,"amount":60}'
post item item-a '{"id":"a","order_id":"order-002","metric":"script_in","quantity":1500}'
post item item-b '{"id":"b","order_id":"order-002","metric":"script_out","quantity":500}'
post item item-c '{"id":"c","order_id":"order-002","metric":"image","quantity":2}'
post item item-d '{"id":"d","order_id":"order-002","metric":"video","quantity":5}'
post settle done-002 '{"order_id":"order-002"}'
```

试算为 43 分。建单时传试算返回的 version，价格已改变时需重新试算。已建单会使用原价格和原扣减顺序。若方案指定了必填项目 required，每个项目至少登记一次才能结算。订单 allocations 中 original 表示从该批次最初划入的数量，amount 表示扣除释放和退款后仍占用或扣减的数量。用量由业务服务确认并上报，系统不会调用模型网关。

## 一次登记用量并结算

用量已完整时，建议在 `settle` 中携带 `items`。以下命令接续上面的 studio 方案，采用新订单号。按序执行，保留同一组参数和键用于重试。

```sh
post open hold-003 '{"id":"order-003","member":"M001","plan":"studio","version":1,"amount":60}'
post settle finish-003 '{"order_id":"order-003","member":"M001","items":[{"id":"003-a","metric":"script_in","quantity":1500},{"id":"003-b","metric":"script_out","quantity":500},{"id":"003-c","metric":"image","quantity":2},{"id":"003-d","metric":"video","quantity":5}]}'
```

- `items` 仅适用于有效的按量方案和 open 订单。传入时为 1–60 条新增项目，按建单版本定价，与已登记用量共同向上取整一次。不要重复提交已用 `item` 登记过的明细。每条 ID 在应用内唯一。
- 用量明细、余额、结算流水及回执同一事务提交。缺少必填项、重复 ID、数量非法或超预算时全部回滚。可先 increase 后重试原结算。只生成一笔 settle 流水，明细从 order 的 items 读取。
- 响应丢失时，使用原幂等键和完全一致的项目、顺序重放。成功以 state=settled 为准。分阶段上报时原有单条接口继续有效，手动结算和 pending 重试不要传 items。

## 接口清单

相对路径均位于 /api/v1。可下载 [OpenAPI](openapi.json)。所有密钥都有查询权限。

- GET currencies、plans 查积分类型和最新方案。GET quote?plan=...&quantities=... 试算，固定价可省略 quantities。
- GET accounts、orders、lots、movements 必传 member，可传 currency、q（精确会员或关联编号）和 offset（每页最多 100 条）。没有账户时返回空数组。GET order?id=... 获取应用内订单、计价快照、用量和当前分摊。
- fund 权限可调用 grant 和 reverse。grant 的 id 为唯一发放批次，充值用支付单号，source 为 gift、membership 或 purchase，可带 expires_at。支付验签、实收金额、赠送条件及会员周期由业务处理，付款确认后方可发放。reverse 传 id，仅能撤销剩余完整的批次。该接口不处理现金退款。
- spend 权限可调用 charge、open、increase、item、settle、cancel、refund。charge 直接结算，open 预留。手动传 currency、amount、mode（默认 pre），或指定 plan，固定价可省略 amount，按量必须先 open 并传预算。建单 id、用量 id 各自在应用内唯一。后续操作均带 order_id，可带 member 和 currency 校验归属。
- increase 的 amount 为新增预算。item 数量为正整数，累计金额超过预算时整条拒绝，需先追加。settle 手动传实际 amount，按方案自动计算，零消费用 cancel。余额不足以补差时返回 200 和 state=pending，应扣额锁定，原额度保留。入账后用新幂等键再次 settle，或 cancel 释放。必须判断 state，只有 settled 表示结算完成。
- refund 按 amount 部分退款，省略或传 0 表示退回全部未退金额。退款抵减原订单未偿授信，再按扣减相反顺序退回原批次。过期积分退回后不可再次使用。所有写操作可附 note，最多 512 字节。
- 查询结果中的 available 为可用积分，frozen 为预扣冻结，inflight 为后付在途（含占用授信 credit_held），debt 为已结算欠款，capacity 为后付可用额度，balance 为扣除欠款后的净余额。后付先占可用积分再占授信，发放或释放的积分优先还欠款。过期按查询时刻生效，已预留部分仍可结算。
- 流水 amount 是操作涉及的积分，登记用量时为累计试算数，delta 是可用积分变动。过期不会单独生成操作流水，不能靠流水求和替代余额查询。错误返回 {"error":"原因"}，400 参数错误，401 无效密钥，403 权限不足，404 资源不存在，409 冲突或额度不足。

## 写入回执与状态

成功写入的通用回执示例如下。`seq` 是全表流水序号，不能据此要求某个会员序号连续。`reference` 在发放与撤销时为批次号，消费操作为订单号，登记项目时同样为订单号。查询 `GET order?id=...` 核对 items 和 allocations。

```json
{
  "seq": 23, "reference": "order-001", "action": "settle",
  "member": "M001", "currency": "creative", "amount": 43,
  "state": "settled", "due": 43, "refunded": 0, "version": 0, "delta": 17,
  "account": {"available":57,"frozen":0,"inflight":0,"credit_held":0,
              "credit_limit":0,"debt":0,"capacity":57,"balance":57}
}
```

| 当前状态 | 合法操作 | 结果 |
| --- | --- | --- |
| 尚未建单 | charge 或 open | 直接 settled 或 open |
| open | increase、item | 保持 open，追加的是增量，item 独立编号 |
| open | settle、cancel | settled、pending 或 cancelled |
| pending | settle、cancel | 不改应扣额，仍可能 pending |
| settled、partial | refund | partial 或 refunded |
| cancelled、refunded | 无新消费动作 | 已完成，原键可重放历史回执 |

发放和撤销不产生消费订单，回执 state 为空字符串。`account` 是操作后的账户快照。`available` 可以因还债、过期而小于退回金额。`balance = available + frozen + inflight - credit_held - debt`。`capacity = available + max(0, credit_limit - credit_held - debt)`。查询账户另含 `expiring`，表示七天内将过期的可用积分。

## 补充场景

以下命令沿用第一个示例的 post 函数和 creative 账户，按顺序在最初有 100 可用分的情况下执行。请检查每步的 HTTP 状态及回执。

```sh
post open h3 '{"id":"o3","member":"M001","currency":"creative","amount":40}'
post increase add3 '{"order_id":"o3","member":"M001","amount":10}'
post cancel release3 '{"order_id":"o3","member":"M001"}'
post charge charge4 '{"id":"o4","member":"M001","currency":"creative","amount":25}'
post refund r4a '{"order_id":"o4","member":"M001","amount":5}'
post refund r4b '{"order_id":"o4","member":"M001"}'
post grant bonus5 '{"id":"lot5","member":"M001","currency":"creative","source":"gift","amount":8}'
post reverse undo5 '{"id":"lot5","member":"M001","currency":"creative"}'
curl -sSG "$base/movements" -H "$auth" --data-urlencode member=M001 --data-urlencode offset=0
```

业务系统应验证 `GET order` 返回的 member。按应用签发的业务密钥可查询该应用内任意订单。服务器返回 415 时检查 Content-Type，500 或响应丢失时保留原参数和幂等键退避重试。分页使用 offset，数据实时变化时按业务编号或 seq 去重。没有定时自动取消冻结的承诺，业务需定期核对 open 和 pending。
