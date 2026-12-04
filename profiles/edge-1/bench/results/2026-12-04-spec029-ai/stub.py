"""Spec 029 T018: a fake OpenAI-compatible endpoint for criterion 10's failures.

  python3 stub.py text PORT   answers every chat request with plain text and no
                              tool call (a model that never sends a report)
  python3 stub.py hang PORT   accepts each request and never answers (a timeout)

Loopback only. Logs one line per request to stdout.
"""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MODE, PORT = sys.argv[1], int(sys.argv[2])
TEXT = "The pods look unhealthy. I think something is wrong with the deployment."


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        self._json({"object": "list", "data": [{"id": "stub", "object": "model"}]})

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        print(time.strftime("%H:%M:%S"), MODE, self.path, "stream" if body.get("stream") else "",
              "tool_choice=" + str(body.get("tool_choice")), "tools=%d" % len(body.get("tools") or []), flush=True)
        if MODE == "hang":
            time.sleep(10 ** 6)
            return
        if body.get("stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            for part in (TEXT[:30], TEXT[30:]):
                chunk = {"id": "s", "object": "chat.completion.chunk", "model": "stub",
                         "choices": [{"index": 0, "delta": {"content": part}, "finish_reason": None}]}
                self.wfile.write(b"data: " + json.dumps(chunk).encode() + b"\n\n")
            end = {"id": "s", "object": "chat.completion.chunk", "model": "stub",
                   "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                   "usage": {"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120}}
            self.wfile.write(b"data: " + json.dumps(end).encode() + b"\n\ndata: [DONE]\n\n")
            return
        self._json({"id": "s", "object": "chat.completion", "model": "stub",
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": TEXT}, "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120}})

    def _json(self, v):
        b = json.dumps(v).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)


ThreadingHTTPServer(("127.0.0.1", PORT), H).serve_forever()
