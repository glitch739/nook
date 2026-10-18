# Roadmap

Status as of 2026-10-18. Detailed history lives in the git log; design
decisions live in [adr/](adr/).

## Current priorities

1. **Production hardening follow-ups**: off-machine backup copies,
   recurring dependency scanning in CI, and the remaining items under
   "Security posture" below.
2. **Raspberry Pi (arm64)**: the image already builds for arm64 in CI;
   a real-device run is still to do.
3. Open performance items: [REVIEW-2026-10.md](REVIEW-2026-10.md).
4. 2FA (TOTP) is deferred while Cloudflare Access provides the second
   factor in front of the app (ADR 0008); required before any instance
   runs without Access.

## Phase 1 — Core MVP (done)

- Go backend with SQLite (pure-Go driver), embedded migrations, single
  binary with the web UI embedded (`internal/webui`).
- Session-cookie auth with argon2id, per-IP rate limiting on login and
  on every route, request body limits, per-request timeouts,
  structured JSON logs (`log/slog`), security headers, CSRF strategy
  ([ADR 0003](adr/0003-csrf-strategy.md)).
- Spaces, nested page tree, Tiptap editor with content stored as
  ProseMirror JSON ([ADR 0002](adr/0002-page-content-as-prosemirror-json.md)).
- Central permission check (`internal/permissions`) used by every
  space/page route.

A per-block drag handle was tried and removed: it could only attach to
top-level ProseMirror nodes, so a whole list got one handle.

## Phase 2 — Multi-user (done, except TOTP)

- Groups → spaces → pages; roles owner/admin/editor/viewer, granted per
  group (and optionally per space), strongest role wins.
- Accounts ([ADR 0005](adr/0005-accounts-invites-profiles.md)):
  registration modes `open`/`approval`/`invite`/`closed`, invites,
  email verification, password reset (SMTP optional; admin-generated
  reset links without it), profile and password changes, session list
  and revoke, admin panel with a last-admin guard, activity log.
- **TOTP**: deferred (see priorities). Planned as RFC 6238 codes with a
  per-user secret stored encrypted; no external service.

## Phase 3 — Realtime (done)

- WebSocket transport, Yjs (y-tiptap), one Y.Doc per page, durable
  update log and snapshots in SQLite, ack-based sync with offline
  edits kept in IndexedDB ([ADR 0006](adr/0006-realtime-collaboration.md)).
- Presence (cursors), with names set by the server.
- Live sidebar and database updates over SSE.
- Access is re-checked right after any change that can remove it, and
  every 25 seconds as a backstop.

## Phase 4 — Search & structure (done)

- Drag and drop in the tree, Move up/down for touch.
- SQLite FTS5 search over titles, page text, database cells and
  attachment text, with substring matching
  ([ADR 0007](adr/0007-sidebar-search.md), [ADR 0009](adr/0009-attachment-search.md)).
- Command palette (Cmd/Ctrl+K).
- Database pages and collections ([ADR 0004](adr/0004-database-pages.md)):
  text, number, date, checkbox, select and person columns, table and
  board views, sort and filter.

## Phase 5 — Polish (mostly done)

- [x] Export: page Markdown, whole-account ZIP (Markdown + JSON + files).
- [x] Covers, images in text, file attachments with previews
      (PDF/images/text inline; e-mail and Office documents converted
      and sanitized).
- [x] `nook backup` (database + uploads) and `nook sweep-uploads`.
- [x] Archive view with restore and permanent delete; archived pages
      are read-only.
- [x] Toasts with undo, role-aware UI, themes, phone layout, installable
      web app with an offline app shell.
- [ ] Storage quota per user or per instance.
- [ ] Monitoring beyond logs and the health check.

## Phase 6 — Deployment

- [x] Docker image (multi-stage, tests gate the build, non-root,
      read-only root filesystem) and Compose file with resource limits
      and pinned images; see [DEPLOY.md](DEPLOY.md).
- [x] Remote access through Cloudflare Tunnel + Cloudflare Access
      ([ADR 0008](adr/0008-remote-access.md)); no inbound port.
- [x] CI: Go vet/staticcheck/race tests/govulncheck, frontend lint,
      typecheck, tests, build and `npm audit`, Docker build for
      amd64 and arm64.
- [x] Backup restore drill scripted (`scripts/restore-drill.sh`).
- [ ] Raspberry Pi real-device run.
- [ ] Off-machine backup destination (documented as a manual step).

## Security posture (cross-cutting)

Decisions that shape every phase:

- **No Redis.** Redis earns its place when several app instances share
  state behind a load balancer. Nook is one process on one machine, so
  an in-memory map gives the same guarantees with one fewer service to
  run and secure. Revisit only if more than one instance ever runs.
- **NIS2** is a legal framework for qualifying organizations, not a
  technical checklist an app satisfies, and does not apply to a
  personal or small-team instance. Nook adopts the same technical
  discipline (access control, logging, vulnerability management,
  incident readiness) and documents it as such, without claiming
  compliance.
- **DDoS:** a volumetric flood saturates the network link before any
  code on the server runs. The defense is the edge network in front
  (ADR 0008). Nook's own code defends against application-layer abuse:
  rate limits, timeouts, body limits, account lockout.

Status of the hardening items:

- [x] Per-account login lockout on top of per-IP limits.
- [x] Absolute 90-day session lifetime; password change/reset and
      account disabling revoke sessions.
- [x] Registration in approval mode does not reveal which e-mail
      addresses have accounts.
- [x] Full backend audits (2026-10-11, 2026-10-18), with cross-user
      authorization tests in CI.
- [x] Dependency scanning on every CI run.
- [x] Restore drill scripted and run.
- [ ] Off-machine or immutable backup copy (ransomware scenario).
- [ ] Session rotation on privilege change.
- [ ] A dedicated vulnerability-reporting contact in SECURITY.md.

## Not scoped yet

- Page history retention policy and restore while editing live.
- Shared saved database views.
- Comments, @mentions, notifications; per-page sharing and public
  links; import (Markdown, Notion); avatars; virtualized rows for very
  large databases.
- Notion-style `Toggle heading`, `Callout`, `Columns` and `Synced block`
  nodes (each needs a new Tiptap node type).
- Mobile: real-device testing (iOS Safari), toolbar above the
  on-screen keyboard, a phone layout for databases.
