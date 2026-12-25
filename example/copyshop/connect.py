"""Local demo HTTP client. No admin credentials are needed at runtime."""
import json
import urllib.error
import urllib.request
from http.cookiejar import CookieJar
from pathlib import Path

LOCAL = Path(__file__).resolve().parents[2] / ".local-dual"
KEYS = LOCAL / "copyshop-keys.json"
APP = "copyshop"
GATE = "http://127.0.0.1:18180"
POINTS = "http://127.0.0.1:18181"
ORIGIN = "http://127.0.0.1:18182"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Client:
    def __init__(self):
        self.http = urllib.request.build_opener(
            NoRedirect(), urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(CookieJar()))

    def send(self, base, path, body=None, headers=None, method=None):
        req = urllib.request.Request(
            base + path, method=method,
            data=None if body is None else json.dumps(body, ensure_ascii=False).encode(),
            headers={"Content-Type": "application/json", **(headers or {})})
        try:
            res = self.http.open(req, timeout=12)
        except urllib.error.HTTPError as exc:
            res = exc
        with res:
            return res.status, json.load(res)
