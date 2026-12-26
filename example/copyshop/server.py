"""Single-user, loopback-only demo. Only the latest run is shown on this page."""
import json
import os
import threading
import time
import traceback
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from connect import KEYS, LOCAL, ORIGIN
from flow import Flow, Review, Retryable, new_run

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
        with tmp.open("wb") as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, REPORT)
        snapshot = data


def perform(run):
    # One active business run per demo. Keep the original payment ID,
    # plan version and model checkpoints across process restarts.
    if "model_steps" not in run:
        run.update(phase="review", error="旧版流程缺少检查点，请按原订单核对。")
        publish(run)
        return
    for pause in (0, 1, 2, 4, 8, 16):
        if pause:
            time.sleep(pause)
        try:
            run.update(phase="running", events=[], orders=[], error="",
                       account={"available": 0, "frozen": 0})
            Flow(run, json.loads(KEYS.read_bytes()), publish, delay=.7 if not pause else 0).execute()
            return
        except (Retryable, OSError, json.JSONDecodeError) as exc:
            run["error"] = f"正在用原编号恢复，{type(exc).__name__}"
            publish(run)
        except Exception as exc:
            traceback.print_exc()
            run.update(phase="review", error=str(exc) if isinstance(exc, Review)
                       else "流程中断。请按该会员及订单编号核对原始记录。")
            publish(run)
            return
    run.update(phase="review", error="自动核对已达上限。请按原编号核对，暂不重新生成。")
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
                if previous["phase"] == "review" and "model_steps" in previous:
                    run = previous
                    run["phase"] = "running"
                else:
                    run = new_run()
                publish(run)
                threading.Thread(target=perform, args=(run,), daemon=True).start()
            data = snapshot
        self.reply(data, 202)


if __name__ == "__main__":
    previous = json.loads(snapshot)
    if previous["phase"] == "running":
        threading.Thread(target=perform, args=(previous,), daemon=True).start()
    ThreadingHTTPServer(("127.0.0.1", 18182), Handler).serve_forever()
