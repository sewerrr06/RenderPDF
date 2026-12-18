"""Run against the local Compose stack. Generate a throwaway key and synthetic data."""
import json
import os
import secrets
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CONFIG = dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines()
              if "=" in line and not line.startswith("#"))
BASE = "http://127.0.0.1:" + os.getenv("API_PORT", CONFIG.get("API_PORT", "18080"))
PDF_DIR = ROOT / "tmp" / "pdfs"


def call(path, body=None, *, headers=None, code=200, method=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data, {"Content-Type": "application/json", **(headers or {})}, method=method)
    try:
        response = urllib.request.urlopen(req, timeout=40)
    except urllib.error.HTTPError as e:
        response = e
    with response:
        payload = response.read()
        assert response.status == code, (path, response.status, code)
        if response.headers.get_content_type() == "application/pdf":
            assert payload.startswith(b"%PDF-") and b"%%EOF" in payload
            return payload
        return json.loads(payload)


def login():
    token = call("/api/v1/login", {"password": CONFIG["ADMIN_PASSWORD"]})["token"]
    return {"Authorization": "Bearer " + token}


def download(link):
    assert link.startswith("http://127.0.0.1:")
    with urllib.request.urlopen(link, timeout=10) as res:
        assert res.status == 200 and res.read().startswith(b"%PDF-")


def poll(key, job, expect="completed"):
    for _ in range(200):
        result = call("/v1/jobs/" + job, headers=key)
        if result["status"] != "queued":
            assert result["status"] == expect, (job, result["status"])
            if expect == "completed":
                download(result["url"])
            return
        time.sleep(.1)
    raise TimeoutError(job)


def smoke(fast_only=False):
    if not fast_only:
        assert call("/healthz")["status"] == "ok"
    call("/api/v1/templates", code=401)
    call("/v1/render/typst", {}, code=401)
    admin = login()
    key = call("/api/v1/keys", {}, headers=admin)
    auth = {"X-API-Key": key["key"]}
    test_id = None
    try:
        assert all("key" not in row and "key_hash" not in row for row in call("/api/v1/keys", headers=admin))
        templates = call("/api/v1/templates", headers=admin)
        PDF_DIR.mkdir(exist_ok=True, parents=True)
        for t in templates:
            if t["slug"] not in {"invoice", "act-of-completion", "certificate", "analytical-report", "shipping-label"}:
                continue
            pdf = call("/api/v1/templates/" + t["id"] + "/preview", {}, headers=admin)
            (PDF_DIR / (t["slug"] + ".pdf")).write_bytes(pdf)
        print("Starter previews:", len(templates), flush=True)
        data = {"name": "Привіт, світе!"}
        doc = {"content": "#let d = json(sys.inputs.data)\n#d.name", "data": data}
        sample = {"slug": "smoke-" + secrets.token_hex(5), "engine": "typst", "name": "Test",
                  "content": doc["content"], "sample_data": data}
        saved = call("/api/v1/templates", sample, headers=admin)
        test_id = "/api/v1/templates/" + saved["id"]
        assert call(test_id, {**sample, "name": "Second"}, headers=admin, method="PUT")["version"] == 2
        assert [v["version"] for v in call(test_id + "/versions", headers=admin)] == [2, 1]
        (PDF_DIR / "direct.pdf").write_bytes(call("/v1/render/typst", doc, headers=auth))
        result = call("/v1/templates/" + sample["slug"] + "/render?output=url", {"data": data}, headers=auth)
        download(result["url"])
        call("/v1/render/typst?async=true&sync=true", doc, headers=auth, code=400)
        call("/v1/render/typst", {"content": "x" * (5 * 1024**2)}, headers=auth, code=413)
        call("/v1/render/html", {"content": '<img src="http://169.254.169.254/"> '}, headers=auth, code=422)
        call("/v1/render/typst?async=true", {**doc, "webhook_url": "http://localhost/"}, headers=auth, code=422)
        call("/v1/batch/render", {"documents": [doc] * 101}, headers=auth, code=400)
        print("CRUD, versions, binary, presigned download, payload limit and SSRF checks passed", flush=True)
        job = call("/v1/render/typst?async=true", doc, headers=auth, code=202)
        poll(auth, job["job_id"])
        batch = call("/v1/batch/render", {"documents": [{"slug": sample["slug"], "data": data},
                  {"engine": "typst", **doc}]}, headers=auth, code=202)
        for job_id in batch["job_ids"]:
            poll(auth, job_id)
        bad = call("/v1/render/typst?async=true", {"content": "#unknown-function()"}, headers=auth, code=202)
        poll(auth, bad["job_id"], "failed")
        print("Async, batch and failed job passed", flush=True)
        if not fast_only:
            html = {"content": '<!doctype html><html><head><meta charset="utf-8"></head><body><h1>{{.name}}</h1></body></html>', "data": data}
            (PDF_DIR / "html.pdf").write_bytes(call("/v1/render/html", html, headers=auth))
            print("HTML passed", flush=True)
        usage = call("/api/v1/usage", headers=admin)
        assert usage["completed"] >= 5 and usage["failed"] >= 1
    finally:
        if test_id:
            call(test_id, method="DELETE", headers=admin)
        call("/api/v1/keys/" + key["id"], method="DELETE", headers=admin)
    call("/v1/render/typst", doc, headers=auth, code=401)
    print("Usage and key revocation passed")


if __name__ == "__main__":
    smoke("--fast-only" in sys.argv)
