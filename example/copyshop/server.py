"""Single-user, loopback-only demo. Only the latest run is shown on this page."""
import json
import os
import threading
import traceback
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from connect import KEYS, LOCAL, ORIGIN
from flow import Flow, Review, new_run

HERE = Path(__file__).resolve().parent
REPORT = LOCAL / "copyshop-last.json"
ASSETS = {"/": ("index.html", "text/html"), "/style.css": ("style.css", "text/css"),
          "/ui.js": ("ui.js", "application/javascript")}
lock = threading.RLock()
snapshot = REPORT.read_bytes() if REPORT.exists() else b'{"phase":"idle"}'


def publish(run):
    global snapshot
    data = json.dumps(run, ensure_ascii=False).encode()
    with lock:
        tmp = REPORT.with_suffix(".tmp")
        tmp.write_bytes(data)
        os.replace(tmp, REPORT)
        snapshot = data


def perform(run):
    try:
        Flow(run, json.loads(KEYS.read_bytes()), publish, delay=.7).execute()
    except Exception as exc:
        traceback.print_exc()
        run.update(phase="review", error=str(exc) if isinstance(exc, Review)
                   else "流程中断。请按该会员及订单编号核对原始记录。")
        publish(run)


class Handler(BaseHTTPRequestHandler):
    def reply(self, data, code=200, media="application/json"):
        self.send_response(code)
        self.send_header("Content-Type", media+"; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.headers.get("Host") != ORIGIN.split("//")[1]:
            return self.reply(b"{}", 403)
        if self.path in ASSETS:
            filename, mime = ASSETS[self.path]
            return self.reply((HERE / filename).read_bytes(), media=mime)
        if self.path == "/api/current":
            with lock:
                data = snapshot
            return self.reply(data)
        if self.path == "/health":
            return self.reply(b'{"service":"copyshop"}')
        self.reply(b"{}", 404)

    def do_POST(self):
        if (self.headers.get("Host") != ORIGIN.split("//")[1] or
            self.headers.get("Origin") != ORIGIN or self.headers.get("X-Demo") != "copyshop"):
            return self.reply(b"{}", 403)
        if self.path != "/api/run":
            return self.reply(b"{}", 404)
        with lock:
            previous = json.loads(snapshot)
            # Ignore double clicks and stale requests from another tab.
            if (previous["phase"] != "running" and
                previous.get("id", "") == self.headers.get("If-Run", "")):
                run = new_run()
                publish(run)
                threading.Thread(target=perform, args=(run,), daemon=True).start()
            data = snapshot
        self.reply(data, 202)


if __name__ == "__main__":
    previous = json.loads(snapshot)
    if previous["phase"] == "running":
        previous.update(phase="review", error="上次运行意外中断，请按订单编号核对。")
        publish(previous)
    ThreadingHTTPServer(("127.0.0.1", 18182), Handler).serve_forever()
