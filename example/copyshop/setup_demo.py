"""Provision just the example application's settings on the local previews."""
import json
import os
import secrets
from connect import APP, GATE, POINTS, LOCAL, KEYS, Client


def admin():
    config = json.loads((LOCAL / "credentials.json").read_text(encoding="utf-8-sig"))
    http = Client()

    def call(base, path, data=None, method=None):
        code, value = http.send(base, "/admin/" + path, data, method=method)
        if code not in (200, 201):
            raise RuntimeError(f"{path} HTTP {code}: {value.get('error')}")
        return value

    user = {"username": "admin", "password": config["gatewayAdmin"]}
    account = call(GATE, "login", user)
    if account.get("MustChange") or account.get("must_change"):
        raise RuntimeError("请先登录本地网关完成初始改密，并在本地 credentials.json 更新 gatewayAdmin")
    call(POINTS, "login", {"username":"admin", "password": config["pointsAdmin"]})
    return call


def setup():
    call = admin()
    keys = json.loads(KEYS.read_text()) if KEYS.exists() else {}

    def save():
        tmp = KEYS.with_suffix(".tmp")
        tmp.write_text(json.dumps(keys), encoding="utf-8")
        os.replace(tmp, KEYS)

    cfg = call(GATE, "configuration")
    revision = cfg["revision"]

    def gate(path, value, method="PUT"):
        nonlocal revision
        result = call(GATE, path, {"Revision": revision, "Value": value}, method)
        revision = result["revision"]
        return result

    supplier, model, alias = "pine-preview", "pine-copy-v1", "pine-writer"
    if supplier not in cfg["suppliers"]:
        gate("platform/suppliers/" + supplier, {
            "Name": "松果 · 本地模拟", "BaseURL": "https://writer.preview.invalid",
            "Secret": secrets.token_urlsafe(32)})
    elif cfg["suppliers"][supplier]["BaseURL"] != "https://writer.preview.invalid":
        raise RuntimeError("预览供应商名称已占用")
    if model not in cfg["models"]:
        gate("platform/models/" + model, {
            "Name": "松果文案 · 模拟", "Supplier": supplier, "Model": model,
            "Kind": "chat", "Protocol": "openai-chat", "Lane": "paid",
            "Path": "/v1/chat/completions", "Cap": 10000,
            "Input": 1000, "Output": 3000, "CostUnit": "units"})
    if alias not in cfg["aliases"]:
        gate("platform/aliases/" + alias, {
            "Name": "文案助手", "Kind": "chat", "Models": [model]})
    name = "松果文案社"
    if APP not in cfg["apps"]:
        gate("platform/apps/" + APP, {
            "Name": name, "Daily": 10000000, "UserDaily": 100000,
            "Limit": 6, "UserLimit": 2, "Grants": [alias]})
    elif cfg["apps"][APP]["Name"] != name:
        raise RuntimeError("网关应用编码已占用")
    prefix = f"apps/{APP}/"
    features = cfg["apps"].get(APP, {}).get("Features", {})
    if "write" not in features:
        gate(prefix+"features/write", {
            "Name": "营销文案", "Lane": "paid", "Limit": 4, "Daily": 10000000})
    if alias not in (features.get("write", {}).get("Routes") or {}):
        gate(prefix+"routes/write", {"Alias": alias, "Order": [model]})
    if not keys.get("gateway"):
        keys["gateway"] = gate(prefix+"keys", {
            "Name": "松果文案服务", "Features": ["write"], "Aliases": [alias]
        }, "POST")["token"]
        save()

    apps = {a["id"]: a["name"] for a in call(POINTS, "apps")}
    if APP not in apps:
        call(POINTS, "apps", {"id": APP, "name": name})
    elif apps[APP] != name:
        raise RuntimeError("积分应用编码已占用")
    if not any(c["code"] == "ink" for c in call(POINTS, prefix+"currencies")):
        call(POINTS, prefix+"currencies", {
            "id": "ink", "name": "创作积分", "credit_limit": 0,
            "priority": "gift,membership,purchase"})
    if not any(p["code"] == "copy" for p in call(POINTS, prefix+"plans")):
        call(POINTS, prefix+"plans", {
            "id": "copy", "name": "文案按量结算", "currency": "ink", "mode": "pre",
            "rates": {"input": 10, "output": 40}, "required": ["input", "output"]})
    for scope, label in (("fund", "模拟支付入账"), ("spend", "创作订单")):
        if not keys.get(scope):
            keys[scope] = call(POINTS, prefix+"keys", {
                "id": "copy-" + scope, "name": label, "scope": scope})["token"]
            save()
    print("Ready: copyshop / ink / pine-writer")


if __name__ == "__main__":
    setup()
