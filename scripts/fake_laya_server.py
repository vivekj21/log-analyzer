#!/usr/bin/env python3
"""A fake Laya server, only for scripts/check-laya-probe.sh. It answers like the real laya-serve
(GET /health, POST /v1/systemone: same fields, same refusal codes) but decides from a marker in the text:

    [laya:default=OOM_KILLED@0.95;wide=DNS_FAIL@0.6;truncated]

"default" and "wide" say what to answer for each way of asking (wide = the request has head_max_len).
No marker: CANNOT_DETERMINE at 0.5. It needs no model, no network and no Python packages."""
import argparse
import json
import os
import re
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG = None
KEY = os.environ.get("FAKE_LAYA_KEY", "")


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def _send(self, code, obj):
        data = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _authorized(self):
        return not KEY or self.headers.get("Authorization") == "Bearer " + KEY

    def do_GET(self):
        if self.path == "/health":
            self._send(200, {"status": "ok", "loaded": ["english"], "revisions": {"english": "fakerev123"}, "device": "cpu"})
        else:
            self._send(404, {"detail": "not found"})

    def do_POST(self):
        if self.path != "/v1/systemone":
            return self._send(404, {"detail": "not found"})
        if not self._authorized():
            return self._send(401, {"detail": "unauthorized"})
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        with open(LOG, "a") as f:
            f.write(json.dumps({"auth": self.headers.get("Authorization"), "body": body}) + "\n")
        state = body.get("state") or ""
        if len(state) > 50000:
            return self._send(413, {"detail": "state is longer than 50000 characters"})
        if max(body.get("max_len", 0), body.get("head_max_len", 0)) > 8192:
            return self._send(422, {"detail": "max_len above the server budget"})
        cats = list((body["questions"]["cause"]["criteria"]).keys())
        way = "wide" if "head_max_len" in body else "default"
        label, conf, truncated = "CANNOT_DETERMINE", 0.5, False
        m = re.search(r"\[laya:([^\]]*)\]", state)
        if m:
            for part in m.group(1).split(";"):
                if part == "truncated":
                    truncated = True
                elif part.startswith(way + "="):
                    label, conf = part.split("=", 1)[1].split("@")
                    conf = float(conf)
        rest = (1.0 - conf) / max(1, len(cats) - 1)
        probs = {c: (conf if c == label else round(rest, 4)) for c in cats}
        self._send(200, {"model": "laya-rl-agent", "answers": {"cause": {
            "type": "choice", "choice": label, "probabilities": probs, "confidence": 0.5, "answer_confidence": conf}},
            "usage": {"input_tokens": 100, "output_tokens": 0, "state_tokens": 50,
                      "state_tokens_dropped": 7 if truncated else 0, "truncated": truncated, "truncated_questions": ["cause"] if truncated else []},
            "routing": {"model": "english", "repo": "convaiinnovations/laya", "reason": "English Latin text"}})


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--port-file", required=True)
    ap.add_argument("--log", required=True)
    a = ap.parse_args()
    LOG = a.log
    srv = ThreadingHTTPServer(("127.0.0.1", 0), H)
    with open(a.port_file, "w") as f:
        f.write(str(srv.server_address[1]))
    srv.serve_forever()
