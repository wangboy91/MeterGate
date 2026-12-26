"""Business orchestration for a local copywriting shop. Uses only public APIs."""
from datetime import datetime, timedelta, timezone
import secrets
import time
from urllib.parse import urlencode

from connect import APP, GATE, POINTS, Client

BRIEF = "请为松间咖啡的春季新品青柚冷萃写一条周末促销文案，第二杯半价。"
BUDGET = 60


class Retryable(Exception):
    """Retry from the same durable operation IDs."""


class Review(Exception):
    """No final outcome was confirmed. Do not assume the model was rejected."""


def new_run():
    code = secrets.token_hex(4).upper()
    now = datetime.now(timezone.utc)
    return dict(id=code, member="M-"+code, app=APP, payment="PAY-"+code,
                started=now.isoformat(), expires=(now+timedelta(days=7)).isoformat(),
                phase="running", model_steps={}, events=[], traces=[], brief=BRIEF,
                account={"available": 0, "frozen": 0}, orders=[])


class Flow:
    def __init__(self, run, keys, publish, delay=0.0):
        self.run, self.keys, self.publish = run, keys, publish
        self.http = Client()
        self.delay = delay
        self.start = len(run["traces"])

    def event(self, title, detail, kind, status="ok"):
        a = self.run["account"]
        self.run["events"].append(dict(title=title, detail=detail, kind=kind,
            available=a["available"], frozen=a["frozen"], status=status,
            start=self.start, end=len(self.run["traces"])))
        self.start = len(self.run["traces"])
        self.publish(self.run)
        if self.delay:
            time.sleep(self.delay)

    def request(self, path, body=None, key="", scope="spend"):
        is_model = scope == "gateway"
        base = GATE if is_model else POINTS
        headers = {}
        if key:
            headers["Idempotency-Key"] = key
        if is_model:
            headers.update({"X-Feature-Code": "write", "X-MeterGate-Application": APP,
                            "X-External-User-Id": self.run["member"]})
        auth = {"Authorization": "Bearer " + self.keys[scope]}
        before = time.monotonic()
        code, data = self.http.send(base, path, body, {**auth, **headers})
        self.run["traces"].append(dict(
            service="MeterGate" if is_model else "PointDesk",
            method="GET" if body is None else "POST", path=path, status=code,
            headers=headers, body=body, response=data,
            ms=round((time.monotonic()-before)*1000)))
        if not is_model:
            if code >= 500:
                raise Retryable(f"{path} 暂时不可用")
            if code != 200:
                raise Review(f"{path} 返回 {code} · {data.get('error', '需核实')}")
            if isinstance(data, dict) and "account" in data:
                self.run["account"] = data["account"]
        return code, data

    def write(self, action, key, **payload):
        scope = "fund" if action == "grant" else "spend"
        return self.request("/api/v1/"+action, payload, key, scope)[1]

    def read(self, action, **filters):
        suffix = "?" + urlencode(filters) if filters else ""
        return self.request("/api/v1/"+action+suffix)[1]

    def generate(self, order_id, prompt):
        payload = {"model": "pine-writer", "messages": [{"role": "user", "content": prompt}]}
        steps = self.run["model_steps"]
        # Persist the intent BEFORE sending. After a crash the only allowed
        # model operation is to inspect/fence, never another generation.
        if order_id not in steps:
            steps[order_id] = {"state": "submitting"}
            self.publish(self.run)
            code, result = self.request("/v1/chat/completions", payload, order_id, "gateway")
            if code == 200 and not result.get("replay") and result.get("usage"):
                steps[order_id] = {"state": "succeeded", "result": result}
                self.publish(self.run)
        step = steps[order_id]
        if step["state"] == "succeeded":
            return step["result"]
        if step["state"] in ("failed", "cancelled"):
            return None
        # The same operation also returns existing status. A close which wins
        # the race prevents a late POST from consuming the released hold.
        code, info = self.request(f"/v1/requests/{order_id}/close",
                                  {"model": payload["model"]}, order_id, "gateway")
        if code >= 500 or code == 429:
            raise Retryable("暂时无法核实请求状态")
        if code != 200:
            raise Review(f"{order_id} 核实失败，保留预留，请检查权限与编号")
        state = info.get("state")
        if state in ("failed", "cancelled"):
            steps[order_id] = {"state": state}
            self.publish(self.run)
            return None
        if state == "running":
            raise Retryable(f"{order_id} 仍在执行")
        if state == "succeeded":
            raise Review(f"{order_id} 已执行但本地无可交付结果，保留预留，请核实交付")
        raise Review(f"{order_id} 结果待核实，保留预留")

    def checkout(self, order_id, prompt, label):
        member = self.run["member"]
        pre = self.run["account"]["available"]
        held = self.write("open", order_id+"-hold", id=order_id, member=member,
                          currency="ink", plan="copy", version=self.run["plan"]["version"],
                          mode="pre", amount=BUDGET, note=label)
        self.event(label+" · 预留 "+str(held["amount"])+" 分", order_id, "points")
        result = self.generate(order_id, prompt)
        if result is None:
            state = self.run["model_steps"][order_id]["state"]
            self.event("模型请求未完成", f"核实状态为 {state}，未再次生成",
                       "model", "rejected")
            cancelled = self.write("cancel", order_id+"-release", order_id=order_id,
                                   member=member, note="模型确定失败，释放原预留")
            if cancelled["state"] != "cancelled":
                raise Review("取消结果未确认")
            self.run["released"] = cancelled["delta"]
            self.run["orders"].append(self.read("order", id=order_id))
            self.event(f"取消订单 · 退回 {cancelled['delta']} 分",
                       f"回到原批次，失败单实扣 {pre-cancelled['account']['available']} 分",
                       "points", "returned")
            return

        usage = result["usage"]
        self.run["output"] = result["choices"][0]["message"]["content"]
        self.run["usage"] = usage
        self.event("文案生成成功", f"输入 {usage['prompt_tokens']:,} · 输出 {usage['completion_tokens']:,} Token",
                   "model")
        items = [{"id": order_id+"-"+metric, "metric": metric, "quantity": usage[field]}
                 for metric, field in (("input", "prompt_tokens"), ("output", "completion_tokens"))
                 if usage[field] > 0]
        if not items:
            raise Review("用量为空，需核对")
        settled = self.write("settle", order_id+"-settle", order_id=order_id,
                             member=member, items=items)
        if settled["state"] != "settled":
            raise Review("订单未结算，检查用量与预算")
        detail = self.read("order", id=order_id)
        self.run["orders"].append(detail)
        self.run["spent"] = detail["due"]
        self.event(f"按量结算 · 实扣 {detail['due']} 分",
                   f"按方案 v{detail['version']} 计价，释放剩余 {settled['delta']} 分", "points")

    def execute(self):
        r = self.run
        member = r["member"]
        # A simulated confirmed payment. Only its stable external number is
        # sent to the points service. All amounts are selected server-side.
        receipt = {"id": r["payment"], "member": member, "total_fen": 1000,
                   "status": "paid", "channel": "local-simulation"}
        r["payment_receipt"] = receipt
        self.event("会员支付 ¥10.00", receipt["id"]+" · 模拟支付已确认", "shop")
        paid = self.write("grant", receipt["id"], id=receipt["id"], member=member,
                          currency="ink", source="purchase", amount=100, note="模拟支付 10 元")
        self.event(f"充值到账 {paid['amount']} 分", "充值批次 · 长期有效", "points")
        gift = "GIFT-"+r["id"]
        bonus = self.write("grant", gift, id=gift, member=member, currency="ink",
                           source="gift", amount=20, expires_at=r["expires"], note="首充赠送")
        self.event(f"首充赠送 {bonus['amount']} 分", "7 天有效 · 优先使用赠送积分", "points")
        if "plan" not in r:
            r["plan"] = next(p for p in self.read("plans") if p["code"] == "copy")
            self.publish(r)
        self.checkout("A-"+r["id"], BRIEF, "第一单")
        if r["orders"][0]["state"] == "cancelled":
            r.update(phase="cancelled", error="第一单未生成，已取消预留。本次演示终止。")
            self.publish(r)
            return
        self.checkout("B-"+r["id"], "[simulate:reject]", "第二单")
        filters = {"member": member, "currency": "ink"}
        r["account"] = self.read("accounts", **filters)[0]
        r["lots"] = self.read("lots", **filters)
        r["movements"] = self.read("movements", **filters)
        if [o["state"] for o in r["orders"]] != ["settled", "cancelled"]:
            raise Review("上游实际执行状态与预期场景不一致，请查看订单")
        a = r["account"]
        if (a["frozen"] or a["debt"] or a["inflight"] or r["released"] != BUDGET or
            sum(l["remaining"] for l in r["lots"]) != a["available"] or
            a["available"] != paid["amount"] + bonus["amount"] - r["spent"]):
            raise Review("余额、批次或预留未对平")
        r["phase"] = "done"
        self.event("账目核对通过", "账户、批次及两笔订单一致，冻结已清零", "shop")
