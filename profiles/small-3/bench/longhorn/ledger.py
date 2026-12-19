"""Records what the writer was told is saved (spec 032 T002).

Runs on the primary, which the trial doesn't kill. One JSON line per
message in the file given as the first argument, flushed before the answer.
A start that reports less than was acknowledged, or damage, is LOSS.

A killed machine leaves half-open connections behind, so each connection
has its own thread and a read timeout. Restarted, it carries on from the
file.
"""
import json, os, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

acked = 0
if os.path.exists(sys.argv[1]):
    for text in open(sys.argv[1]):
        acked = max(acked, json.loads(text).get("seq", 0))
out = open(sys.argv[1], "a")
lock = threading.Lock()


class Handler(BaseHTTPRequestHandler):
    timeout = 5

    def do_POST(self):
        global acked
        msg = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        with lock:
            msg["t"] = round(time.time(), 2)
            if msg["event"] == "start":
                msg["acked"] = acked
                msg["verdict"] = "LOSS" if msg["last"] < acked or msg["bad"] else "ok"
            else:
                acked = max(acked, msg["seq"])
            out.write(json.dumps(msg) + "\n")
            out.flush()
        self.send_response(204)
        self.end_headers()

    def log_message(self, *args):
        pass


ThreadingHTTPServer(("0.0.0.0", 9099), Handler).serve_forever()
