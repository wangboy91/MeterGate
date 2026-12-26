"""Independently verify the most recent demo via both local services."""
from connect import APP, GATE, POINTS, ORIGIN, Client
from setup_demo import admin


def verify():
    http = Client()
    r = http.send(ORIGIN, "/api/current")[1]
    print(r["phase"], r.get("member"), r.get("error", ""))
    assert r["phase"] == "done"
    call = admin()
    prefix = f"apps/{APP}/"
    user = r["member"]
    usage = call(GATE, prefix+"records/usage?period=all&by=member&member="+user)[0]
    print("Gateway", {k: usage.get(k) for k in ("requests", "attempts", "failed_requests",
                                                 "input", "output", "estimated_cost")})
    assert [usage[k] for k in ("requests","attempts","failed_requests","input","output",
                               "estimated_cost")] == [2,2,1,1500,700,3600]
    suffix = "?member="+user+"&currency=ink"
    a = call(POINTS, prefix+"accounts"+suffix)[0]
    assert (a["available"], a["frozen"], a["debt"]) == (77, 0, 0)
    lots = call(POINTS, prefix+"lots"+suffix)
    assert {x["source"]: x["remaining"] for x in lots} == {"gift": 0, "purchase": 77}
    orders = call(POINTS, prefix+"orders"+suffix)
    assert [(x["state"], x["due"]) for x in orders] == [("cancelled",0), ("settled",43)]
    ledger = call(POINTS, prefix+"movements"+suffix)[::-1]
    print("Points", [(m["action"],m["delta"],m["available"]) for m in ledger])
    assert [m["delta"] for m in ledger] == [100,20,-60,17,-60,60]
    assert [m["available"] for m in r["events"]] == [0,100,120,60,60,77,17,17,77,77]
    assert len(r["orders"][0]["items"]) == 2
    assert r["orders"][1]["id"] == orders[0]["id"]
    print("PASS", r["id"], "net points", r["spent"], "released", r["released"])


if __name__ == "__main__":
    verify()
