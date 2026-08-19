# ocr-sidecar/test_contract.py
# Runs without the model: monkeypatches the recognizer so /recognize returns a
# canned answer, proving the HTTP contract (status codes, JSON shape, error handling).
import json, threading, urllib.request, urllib.error
from http.server import HTTPServer

import server  # the module under test


def _start(handler_cls):
    httpd = HTTPServer(("127.0.0.1", 0), handler_cls)
    threading.Thread(target=httpd.serve_forever, daemon=True).start()
    return httpd, httpd.server_address[1]


def test_healthz_and_recognize(monkeypatch):
    # Stub inference so the test needs no torch/model.
    server.RECOGNIZE = lambda img_bytes: ("4ArFq", 0.99)
    server.READY.set()
    httpd, port = _start(server.Handler)
    try:
        # /healthz -> 200
        with urllib.request.urlopen(f"http://127.0.0.1:{port}/healthz") as r:
            assert r.status == 200
        # /recognize -> {"text","score"}
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/recognize", data=b"imgbytes", method="POST")
        with urllib.request.urlopen(req) as r:
            body = json.loads(r.read())
        assert body["text"] == "4ArFq"
        assert 0.0 <= body["score"] <= 1.0
    finally:
        httpd.shutdown()


def test_recognize_empty_body_is_4xx(monkeypatch):
    server.RECOGNIZE = lambda img_bytes: ("x", 0.5)
    server.READY.set()
    httpd, port = _start(server.Handler)
    try:
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/recognize", data=b"", method="POST")
        try:
            urllib.request.urlopen(req)
            assert False, "expected 4xx"
        except urllib.error.HTTPError as e:
            assert 400 <= e.code < 500
    finally:
        httpd.shutdown()


def test_recognize_raises_is_422(monkeypatch):
    def _boom(img_bytes):
        raise ValueError("bad image")
    server.RECOGNIZE = _boom
    server.READY.set()
    httpd, port = _start(server.Handler)
    try:
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/recognize", data=b"imgbytes", method="POST")
        try:
            urllib.request.urlopen(req)
            assert False, "expected 422"
        except urllib.error.HTTPError as e:
            assert e.code == 422
    finally:
        httpd.shutdown()


def test_healthz_red_before_ready():
    server.READY.clear()
    httpd, port = _start(server.Handler)
    try:
        try:
            urllib.request.urlopen(f"http://127.0.0.1:{port}/healthz")
            assert False, "expected 503 before ready"
        except urllib.error.HTTPError as e:
            assert e.code == 503
    finally:
        httpd.shutdown()
        server.READY.set()
