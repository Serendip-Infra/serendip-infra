"""Spec 029 T018: log what the built-in runner and the model exchange.

python proxy.py LISTEN_PORT TARGET_PORT LOGDIR
Forwards to 127.0.0.1:TARGET_PORT; writes each request body and response
body (SSE kept as is) to LOGDIR/NNNN-req.json and NNNN-resp.txt.
"""
import itertools
import os
import sys
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LISTEN, TARGET, LOG = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
os.makedirs(LOG, exist_ok=True)
seq = itertools.count(1)


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def _fwd(self, method):
        n = next(seq)
        body = self.rfile.read(int(self.headers.get("Content-Length", 0) or 0)) if method == "POST" else None
        if body:
            open(os.path.join(LOG, "%04d-req.json" % n), "wb").write(body)
        hdr = {k: v for k, v in self.headers.items() if k.lower() in ("authorization", "content-type", "accept")}
        req = urllib.request.Request("http://127.0.0.1:%d%s" % (TARGET, self.path), data=body, method=method, headers=hdr)
        try:
            r = urllib.request.urlopen(req, timeout=3600)
            status = r.status
        except urllib.error.HTTPError as e:
            r, status = e, e.code
        self.send_response(status)
        for k, v in r.headers.items():
            if k.lower() in ("content-type",):
                self.send_header(k, v)
        self.send_header("Connection", "close")
        self.end_headers()
        with open(os.path.join(LOG, "%04d-resp.txt" % n), "wb") as out:
            while True:
                chunk = r.read1(65536) if hasattr(r, "read1") else r.read(65536)
                if not chunk:
                    break
                out.write(chunk)
                self.wfile.write(chunk)
                self.wfile.flush()

    def do_GET(self):
        self._fwd("GET")

    def do_POST(self):
        self._fwd("POST")


ThreadingHTTPServer(("127.0.0.1", LISTEN), H).serve_forever()
