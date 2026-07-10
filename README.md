# webdrop

AirDrop for the web — live, stateless file sharing between two browsers.

The sender picks a file and gets a link. The receiver opens the link. Once both are connected, the sender hits **Send**, the receiver hits **Accept**, and the file streams from one browser through the server straight into the other — through a bounded in-memory buffer of a few megabytes. Nothing ever touches the server's disk, nothing is retained, and if either side disconnects mid-transfer the transfer simply fails.

## How it works

```
sender browser                Go server                 receiver browser
──────────────                ─────────                 ────────────────
POST /api/sessions  ───────►  create one-shot session
SSE /events?role=sender ────► presence + progress  ◄──── SSE /events?role=receiver
POST /upload (fetch streams   ┌─────────────────┐       GET /download (native
the File from disk) ────────► │ bounded pipe    │ ────► browser download)
                              │ 4 MiB max       │
                              └─────────────────┘
```

- **Rendezvous**: the upload and download handlers meet on a bounded pipe (64 KiB chunks, 4 MiB cap by default). Whichever side arrives first blocks — backpressure is inherent, memory use is strictly bounded, `io.Copy` never sees a disk.
- **Presence**: an open SSE connection *is* presence. Both UIs are driven by full state snapshots pushed on every change, so reconnects and refreshes resolve themselves.
- **Progress**: counted server-side where bytes are written to the receiver — the only honest number — and pushed to both peers.
- **One-shot**: one file, one sender, one receiver, then the session is gone. Disconnects, stalls (60 s), unanswered rendezvous (30 s), and expiry (1 h) all fail the transfer loudly.
- The server is stdlib-only Go; the web app is SvelteKit (Svelte 5 + Tailwind 4) served by its own node container.

## Development

```sh
# terminal 1 — Go API on :8080
go run ./cmd/webdrop

# terminal 2 — web UI on :5173 (vite proxies /api to :8080)
cd web && bun install && bun run dev
```

Tests and checks:

```sh
go vet ./... && go test -race ./...
cd web && bun run lint && bun run check
```

## Configuration

### Server (`ghcr.io/hinkolas/webdrop/server`)

| Variable                  | Default | Meaning                                                     |
| ------------------------- | ------- | ----------------------------------------------------------- |
| `WEBDROP_ADDR`            | `:8080` | Listen address                                              |
| `WEBDROP_BUFFER_BYTES`    | `4194304` | Max bytes in flight per transfer (the relay buffer)        |
| `WEBDROP_SESSION_TTL`     | `1h`    | Lifetime of a session that never completes                  |
| `WEBDROP_PEER_TIMEOUT`    | `30s`   | Max wait for the second data connection after the first     |
| `WEBDROP_STALL_TIMEOUT`   | `60s`   | Abort a transfer after this long without delivered bytes    |
| `WEBDROP_MAX_FILE_SIZE`   | `4294967296` | Max declared file size in bytes; `0` = unlimited       |
| `WEBDROP_MAX_SESSIONS`    | `100`   | Concurrent session cap                                      |
| `WEBDROP_ALLOWED_ORIGINS` | *(empty)* | Comma-separated CORS origins for split-origin deployments; empty = same-origin only |

Durations use Go syntax (`30s`, `5m`, `1h`). Health probe: `GET /healthz`.

### Web (`ghcr.io/hinkolas/webdrop/web`)

| Variable         | Default | Meaning                                                        |
| ---------------- | ------- | -------------------------------------------------------------- |
| `PORT`           | `3000`  | Listen port                                                     |
| `ORIGIN`         | —       | Public origin (e.g. `https://drop.example.com`); required by SvelteKit behind a proxy |
| `PUBLIC_API_URL` | *(empty)* | API origin for split-origin setups; empty = same-origin `/api` |

## Deployment

Run both containers and put one reverse proxy in front: route `/api/*` to the server, everything else to the web app.

```sh
docker run -d -p 8080:8080 ghcr.io/hinkolas/webdrop/server:latest
docker run -d -p 3000:3000 -e ORIGIN=https://drop.example.com ghcr.io/hinkolas/webdrop/web:latest
```

Caddy needs nothing special:

```caddyfile
drop.example.com {
    handle /api/* {
        reverse_proxy localhost:8080
    }
    handle {
        reverse_proxy localhost:3000
    }
}
```

### Reverse-proxy pitfalls (read this if transfers hang)

webdrop streams in **both** directions, which default proxy buffering breaks:

- **nginx** buffers the entire request body to its own disk before forwarding (`proxy_request_buffering on` by default) — that silently defeats "nothing touches disk" and stalls the rendezvous until the whole file is uploaded. You must disable it for `/api/`:

  ```nginx
  location /api/ {
      proxy_pass http://localhost:8080;
      proxy_http_version 1.1;
      proxy_request_buffering off;   # stream uploads through
      client_max_body_size 0;        # the server enforces its own limit
      proxy_read_timeout 300s;
      proxy_send_timeout 300s;
  }
  ```

  Response buffering (SSE, downloads) needs no nginx config — the server sends `X-Accel-Buffering: no`, which nginx honors per-response.

- **Traefik** streams by default; just make sure `respondingTimeouts.readTimeout` is `0` or longer than your longest upload.
- **Caddy** streams both directions out of the box.

Never let an intermediary compress or transform `/api/` responses (the server also sends `Cache-Control: no-store, no-transform`).

## Releases

Pushing a tag like `v0.1.0` builds and publishes multi-arch (amd64 + arm64) images to GHCR:

- `ghcr.io/hinkolas/webdrop/server` — the Go relay (distroless, ~15 MB)
- `ghcr.io/hinkolas/webdrop/web` — the SvelteKit UI

Tags: `0.1.0`, `0.1`, `latest`. After the very first publish, flip the two packages to public in their GitHub package settings.

## API

| Endpoint | Description |
| --- | --- |
| `POST /api/sessions` | `{fileName, fileSize, mimeType}` → `{sessionId, senderToken, expiresAt}` |
| `GET /api/sessions/{id}` | Session snapshot (state, metadata, progress) |
| `GET /api/sessions/{id}/events?role=sender\|receiver&token=…` | SSE stream: `state` snapshots, `peer-joined`/`peer-left`, `transfer-started`, `progress`, `completed`, `failed`, `expired` |
| `POST /api/sessions/{id}/upload?token=…` | Raw file bytes; requires `Content-Length` = declared size |
| `GET /api/sessions/{id}/download` | Streams the file as an attachment |
| `POST /api/sessions/{id}/cancel?token=…` | Sender-initiated cancel (sendBeacon-compatible) |
| `GET /healthz` | Liveness |

The `senderToken` is returned only at creation: holders of the share link (receivers) can't upload, cancel, or impersonate the sender.
