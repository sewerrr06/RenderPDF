# RenderPDF API

All request bodies are JSON. The local origin is `http://127.0.0.1:18080`. Keep access keys, bearer tokens, document data and download links out of logs. Local HTTP is for loopback development only.

## Render

Send `X-API-Key` on all `/v1` endpoints. A direct request takes a `content` string and a `data` JSON value. A saved template takes `data` and uses the current version. Omitting data passes an empty object. The sample saved in the dashboard is only used for previews.

| Method and route | Behavior |
|---|---|
| POST /v1/render/typst | Compile a self-contained Typst source |
| POST /v1/render/html | Execute a Go HTML template and convert through private Gotenberg |
| POST /v1/templates/{slug}/render | Use a saved template |
| POST /v1/batch/render | Submit 1–100 documents and receive 202 with `job_ids` in input order |
| GET /v1/jobs/{id} | Read status, engine, duration, size, error and URL if available |

For a single document the default is synchronous binary PDF with header `X-Job-ID`. Use `?output=url` for JSON containing `job_id` and `url`. Use `?async=true` or `?sync=false` for HTTP 202 and `job_id`. Async results always use storage. Conflicting options return 400. A binary-only job has no download URL. Polling returns `queued`, `completed` or `failed`. Poll with backoff. Expired downloads set `expired: true` and cannot be renewed by polling.

### Direct HTML

```json
{
  "content": "<!doctype html><html><head><meta charset='utf-8'><style>h1 {color: teal}</style></head><body><h1>{{.title}}</h1></body></html>",
  "data": {"title": "Звіт за грудень"}
}
```

Use offline HTML and inline CSS. Go html/template escapes values. External resources, scripts, active markup, CSS URLs and remote fonts are disabled. Raster images may use inline base64 PNG, JPEG, GIF or WebP. Typst sources read `json(sys.inputs.data)`. An optional top-level `data.qr_text` string of up to 2048 bytes generates a local `qr.png`. Imports, includes, eval and plugins are disabled.

### Batch

```json
{
  "documents": [
    {"engine": "typst", "content": "#let d = json(sys.inputs.data)\n#d.number", "data": {"number": "A-1"}},
    {"engine": "html", "content": "<h1>{{.title}}</h1>", "data": {"title": "Receipt"}}
  ]
}
```

A batch entry can instead use `{"slug":"my-template","data":{}}`. Input size is limited to 5 MiB for both the entire body and total expanded template sources, data and webhooks. The PDF cap is 25 MiB per document. The render deadline including the slot wait is 5 seconds for Typst and 15 seconds for HTML. Sync upload has a separate 12-second deadline.

### Webhook delivery

An async document or batch may include `webhook_url`; a document-level URL overrides the batch default. Only public HTTPS destinations on port 443 are allowed. Private, local and mixed-address DNS results and redirects are blocked. The receiver gets one JSON event per job with `job_id`, `status` and optional `url`.

Verify `X-RenderPDF-Signature` in constant time against `sha256=` followed by the lowercase hexadecimal HMAC-SHA256 of the **original body bytes**. Use the workspace webhook secret, not an API key. The bootstrap workspace uses `WEBHOOK_SECRET`. Deduplicate on job ID before acting and acknowledge with 2xx. Delivery is at least once. A failed callback retries from encrypted state for up to 24 hours. Events do not include signed timestamps. A retry after a client loses an HTTP response can create a new job and charge quota again.

## Management

`POST /api/v1/login` accepts `{"password":"…"}` for the bootstrap owner or `{"workspace_id":"…","password":"…"}` for a provisioned workspace. Send the returned token as `Authorization: Bearer …` for one hour. The dashboard keeps this token in memory. For a second workspace open `/?workspace=<uuid>`.

| Route under /api/v1 | Methods | Input or response |
|---|---|---|
| /workspaces | POST | Owner only. Send name and positive monthly_limit. Store the returned workspace_id, generated password and webhook_secret securely. Credentials are issued once. |
| /templates | GET, POST | List templates or create with slug, name, engine, content, sample_data |
| /templates/{id} | GET, PUT, DELETE | Read, replace (increments version) or delete with version history |
| /templates/{id}/versions | GET | Versions newest first. Save an older version via PUT to restore it as a new version. |
| /templates/{id}/preview | POST | Empty body or overrides for engine, content and sample_data. Returns PDF without saving. |
| /keys | GET, POST | List prefixes, timestamps and state. POST returns id and complete key once. |
| /keys/{id} | DELETE | Revoke key and invalidate cached access |
| /usage | GET | used, monthly_limit, completed, failed, queued and error_rate from 0 to 1 |
| /jobs | GET | Latest 200 workspace-scoped job metadata records; excludes payloads |
| /qr-preview | POST | Generate a PNG QR from a `text` value (maximum 2048 bytes); not persisted |

Use a lowercase slug up to 80 characters, starting with a letter or digit and continuing with letters, digits, underscores or hyphens. Saved template sources and sample data, including old versions, are durable. Use fictitious sample data. Deleting a template does not cancel already queued work.

## Accounting and errors

Each accepted document consumes one unit in its workspace's UTC calendar month, including subsequent rendering failures. Validation and quota rejections do not consume quota. A batch reserves all its units together. Worker retries do not increment usage. Rate limiting counts requests including polling. Previews have a separate limit of 60 per minute.

Error responses contain a short `error` string. Expect 400 for malformed input, 401 for invalid credentials, 403 for owner-only operations, 404 for unavailable resources, 409 for duplicates, 413 for oversized input, 422 for invalid templates or render failures, 429 for exhausted limits and 503 for unavailable dependencies. Restrict `/metrics` to your monitoring network at the reverse proxy. `/healthz` checks PostgreSQL, Redis, the bucket and Gotenberg.
