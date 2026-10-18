# Status — 2026-10-18

A short snapshot. The detail lives in [ROADMAP.md](ROADMAP.md).

## Live

The reference instance runs on its own domain since 2026-10-03, behind
Cloudflare Tunnel + Access (ADR 0008), with nightly verified
`nook backup` and upload sweep.

- Pages with a collaborative editor (Yjs over WebSocket): text, lists,
  to-dos, code, tables, images, file attachments, covers, icons.
- Database pages (text, number, date, checkbox, select, person columns)
  and collections.
- Groups → spaces → page tree, drag and drop plus Move up/down, archive
  with restore, Markdown/ZIP/JSON export.
- Accounts: registration modes, invites, email verification, password
  reset, sessions, admin panel, roles (viewer/editor/admin/owner).
- Live sidebar and database updates (SSE), search (FTS5), command
  palette, tab restore, themes, phone layou## Hardened on 2026-10-18 (security audit)

- Realtime editing: access is re-checked right after any change that
  can remove it (not only every 25 s); presence names come from the
  server; the live-update stream ends at logout.
- Archived pages are read-only until restored.
- Approval-mode sign-up no longer reveals registered e-mail addresses.
- Backups verify database integrity and that every referenced file is
  in the archive; restore and failure drills are scripted and run in CI
  (restore) and by hand (failure conditions).
- Graceful shutdown now drains requests before exiting.
- Compose: localhost-only port by default, memory and process limits,
  pinned cloudflared; Dockerfile base images pinned to minor versions.
- CI with race-enabled tests, static analysis and vulnerability scans.
- Smaller fixes: rate-limiter cleanup cost, preference size cap,
  attachment links validated when shown, Go 1.27.2 minimum.

d like the
  sidebar search.

## Still open

- **Deferred:** TOTP (Cloudflare Access is the second factor for now).
- **Operations:** off-machine backups (destination to pick), account
  setup in one transaction, a one-off check of existing data for pages
  split across spaces (from before the subtree-move fix).
- **Needs a decision:** page history (retention, restore vs live
  editing), shared saved database views.
- **Mobile:** real-device testing (iOS Safari), toolbar above the
  on-screen keyboard, a phone layout for databases, a visual check of the
  maskable icon. Reading pages fully offline would need cached API data.
- **Not started:** comments and @mentions, notifications, per-page
  sharing and public links, import, avatars, storage quotas, metrics,
  virtualized rows for very large databases.
- The Raspberry Pi target (arm64 image builds in CI).
