# Architecture

The current map of the system. The reasoning behind the main decisions
is in the ADRs: [0001](adr/0001-go-sqlite-monolith.md) (Go + SQLite
monolith), [0002](adr/0002-page-content-as-prosemirror-json.md) (page
content as ProseMirror JSON), [0006](adr/0006-realtime-collaboration.md)
(realtime), [0008](adr/0008-remote-access.md) (remote access).

## Shape

One Go binary with the web UI embedded (`internal/webui`, `go:embed`),
one SQLite database file, one uploads directory. No other service is
required; Apache Tika is optional, for text inside attached files.

```
browser ──https──> Cloudflare edge + Access ──tunnel──> cloudflared ──> nook :8080
                                                                      │
                     SQLite (WAL) /data/nook.db  <───────────────────┤
                     uploads      /data/uploads  <───────────────────┤
                     Tika (optional, internal network) <─────────────┘
```

Request path inside the binary, outermost first:

1. per-IP ceiling and per-session general rate limit (static assets exempt)
2. security headers (CSP, frame-ancestors, HSTS behind https, ...)
3. cross-site write rejection (`Sec-Fetch-Site` / `Origin`)
4. long-lived and file routes (WebSocket, SSE, uploads, downloads)
   outside the request timeout; everything else under a 5 s timeout and
   gzip for JSON
5. `RequireAuth` / `RequireAdmin`, per-route body limits
6. handler → resource permission check (`internal/permissions`) → store
   (SQL lives in the domain package) → SQLite

## Backend packages (`backend/internal/`)

| Package | Responsibility |
|---|---|
| `config` | Environment configuration, safe defaults for https deployments |
| `db`, `dbtest` | Connection and pragmas, embedded forward-only migrations, IDs; test databases |
| `auth` | argon2id passwords, hashed sessions, login lockout, `RequireAuth` |
| `authtokens`, `mail` | One-time links (verify, reset, invite) and their delivery |
| `users`, `groups`, `spaces` | Accounts, groups, spaces and their memberships |
| `permissions` | The one access rule: strongest of direct and group role |
| `pages`, `databases`, `activity`, `archive` | Page tree and content, database columns and cells, activity log, archive listing |
| `collab` | WebSocket hub, Yjs update log and snapshots, page history and links |
| `events` | "Something changed" signals for the SSE stream |
| `search`, `extract`, `mailview` | FTS5 search, Tika text extraction worker, e-mail parsing and HTML sanitizing |
| `assets` | Covers, images and attachments on disk; unused-file sweep |
| `export`, `backup` | Markdown/ZIP export; verified database + uploads backups |
| `ratelimit`, `httpx` | Token-bucket limiter; client IP, JSON helpers |
| `httpapi` | Routes, middleware, handlers |
| `webui` | Embedded frontend, precompressed assets |

## Data model

Groups contain spaces; spaces contain a page tree. Roles
(owner/admin/editor/viewer) are granted on a group (`group_members`,
applies to all its spaces) or on a single space (`space_members`).

- `pages` holds every page kind (`document`, `database`, `collection`).
  `content_json` is the whole ProseMirror document; there is no blocks
  table. A database's rows are its child pages; its columns are
  `database_properties` and cells `database_property_values`.
- Pages under realtime editing keep their Yjs state in
  `page_ydoc` (snapshot) and `page_yupdates` (log); `content_json` is the
  projection kept up to date from snapshots, used by search and export.
- Files: `page_covers`, `page_images`, `page_attachments` rows; the
  bytes live in the uploads directory under the row's ID. Attachment
  text for search is in `file_text`; page versions and links in
  `page_versions` and `page_links`.
- Accounts: `users`, `sessions` (SHA-256 of the token), `auth_tokens`,
  `activity`.
- Archiving sets `archived_at` on a page and its subtree, a space or a
  group; archived pages are read-only until restored.

Migrations are `backend/internal/db/migrations/*.sql`, embedded and
applied in filename order at startup inside a transaction each, with a
foreign-key check before commit. They only go forward: a rollback to an
older image needs the backup taken before the upgrade.

## Authorization

Enforced on the server only; the UI just hides what the server would
refuse. Every route and its rule: [AUTHORIZATION.md](AUTHORIZATION.md).

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `NOOK_ADDR` | `:8080` | Listen address |
| `NOOK_DB_PATH` | `nook.db` | SQLite file (`/data/nook.db` in the image) |
| `NOOK_UPLOADS_DIR` | `uploads` | Uploaded files (`/data/uploads` in the image) |
| `NOOK_PUBLIC_URL` | empty | Base URL for e-mailed links. https turns on HSTS, forces secure cookies and makes `approval` the default sign-up mode |
| `NOOK_REGISTRATION` | `open`, or `approval` with an https URL | `open`, `approval`, `invite` or `closed` |
| `NOOK_COOKIE_SECURE` | `true` | `false` only for plain-HTTP LAN use; refused with an https URL |
| `NOOK_TRUSTED_PROXIES` | empty | IPs/CIDRs allowed to set `X-Forwarded-For` |
| `NOOK_REQUEST_TIMEOUT` | `5s` | Timeout for ordinary API requests |
| `NOOK_ADMIN_USERNAME`, `NOOK_ADMIN_PASSWORD` | empty | **Secret.** Creates the first admin on an empty database; remove afterwards |
| `NOOK_SMTP_HOST`, `_PORT` (587), `_USER`, `_FROM` | empty | Outgoing mail; without it, admins generate reset links |
| `NOOK_SMTP_PASS` | empty | **Secret.** SMTP password |
| `NOOK_DEV_MAIL` | empty | `log` writes mails (with their links) to the log: never on the internet |
| `NOOK_TIKA_URL`, `NOOK_EXTRACT_TIMEOUT` (60m) | empty | Optional Tika server for attachment text and document previews |
| `CLOUDFLARE_TUNNEL_TOKEN` (compose only) | empty | **Secret.** Token of the Cloudflare tunnel |
| `NOOK_PUBLISH`, `NOOK_UID`, `NOOK_GID`, `TZ` (compose only) | `127.0.0.1:8080`, 1000, 1000 | Published port, file owner of `data/`, time zone for logs and backup names |

Secrets belong in `deploy/.env` (mode 600), which is ignored by git.

## Operations

- Logs: one JSON line per event on stdout (`docker compose logs`);
  logins, lockouts, rate limits, sign-ups and errors are logged without
  passwords or tokens.
- Health: `GET /healthz`, used by the image's `HEALTHCHECK`.
- Shutdown: SIGTERM stops accepting connections, drains requests for
  up to 10 s, then logs `stopped`.
- Backups, restore, upgrades and resource limits: [DEPLOY.md](DEPLOY.md).

## Running locally

```sh
cd backend && NOOK_COOKIE_SECURE=false go run ./cmd/nook   # API on :8080
cd frontend && npm run dev                                 # UI with hot reload
```
