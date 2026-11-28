import argparse, json, os, time
from http.server import BaseHTTPRequestHandler, HTTPServer

p = argparse.ArgumentParser()
p.add_argument("--port", type=int, default=0)
a = p.parse_args()

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/health":
            body = b"ok"
        elif self.path == "/info":
            body = json.dumps({
                "ok": True,
                "extension": os.environ.get("RC_EXT_ID", ""),
                "port": os.environ.get("RC_EXT_PORT", ""),
                "data": os.environ.get("RC_EXT_DATA", ""),
                "time": int(time.time()),
            }).encode()
        else:
            body = b"runtime-inspector"
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *args):
        pass

HTTPServer(("127.0.0.1", a.port), H).serve_forever()
