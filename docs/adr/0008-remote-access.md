# ADR 0008: Remote access — Cloudflare Tunnel + Cloudflare Access, app hardened for the internet

Status: Accepted — 2026-10-02

## Context

Until 2026-10-02 Nook was reachable only on the home LAN
(`http://<server-ip>:8080`).

**Requirement:** notes must be reachable from a phone or laptop away
from home, through an ordinary browser, without installing anything on
the device. A notes app that only works on one network is not usable
day to day.

**Security requirements that come with it:**

- No inbound port on the home router and no published home IP: an
  exposed home server widens the attack surface to the whole machine
  (SSH, other services) and the network behind it.
- An edge network in front that absorbs volumetric attacks, which no
  application code can do (ROADMAP, "Security posture").
- Two independent gates: an identity check before anyone reaches the
  app, and Nook's own login behind it, so a weakness in one does not
  open the other.
- The app itself hardened for internet exposure before it is exposed,
  not afterwards.

Constraint from earlier decisions: single process, no extra services
in the app itself (ADR 0001).

## Options considered

1. **Port forwarding + reverse proxy (Caddy, Let's Encrypt).** Classic
   and fully self-owned. But it opens a port on the router, publishes
   the home IP, puts no edge in front (so no DDoS absorption, against
   the requirement above), and depends on the ISP giving a reachable
   public IPv4 (often CGNAT on Hungarian residential lines).
2. **VPN only (Tailscale / WireGuard).** The safest: nothing is public
   at all. But every device needs the VPN app connected, it doesn't
   work from a borrowed computer, and sharing with a non-technical
   person means installing and explaining a VPN. It fails the
   "ordinary browser, nothing installed" requirement.
3. **Cloudflare Tunnel + Cloudflare Access.** `cloudflared` on the
   server makes an *outbound* connection to Cloudflare; the edge serves
   `https://notes.<domain>` and forwards through it. No router port, no
   published home IP, TLS and DDoS absorption at the edge, free tier.
   Cloudflare Access adds an identity check (email one-time code, or an
   SSO provider) in front of the whole hostname, so only listed people
   ever reach Nook's own login.

## Decision

Option 3. Concretely (full steps in [docs/DEPLOY.md](../DEPLOY.md)):

- Nook runs as a Docker container (`nook:latest`, built from the repo)
  with a read-only filesystem, no capabilities and no privilege
  escalation; data in `~/applications/nook/data`. Its port is
  published on `127.0.0.1` only, since Docker-published ports bypass
  ufw. (First drafted as a systemd service; switched to Docker the
  same day so the running instance is separate from the source tree.)
- `cloudflared` runs as a second container in the same compose project
  and reaches Nook as `http://nook:8080`; Nook trusts
  `X-Forwarded-For` only from its fixed address.
- The tunnel is dashboard-managed; only its token lives on the server
  (in `.env`).
- A Cloudflare Access application covers the hostname: allow-list of
  email addresses, one-time PIN login, 1-month Access session.
- Nook's own login stays fully in force behind it. Two independent
  gates: compromising one doesn't open the other.

App-side changes made for this (all on by default where it's safe):

- **Per-account login throttling** (`auth.AccountGuard`): 5 free wrong
  passwords per account name, then 1, 2, 4 … up to 30 minutes locked.
  The per-IP limiter can't see a distributed guess spread across many
  IPs; this can. Same answer for real and nonexistent names.
- **Absolute session lifetime** of 90 days on top of the 30-day sliding
  expiry, so a stolen cookie can't be kept alive forever by use.
- **Cross-site write rejection** (`sameOriginWrites`): state-changing
  requests whose `Sec-Fetch-Site` isn't `same-origin` (or whose
  `Origin` doesn't match) get 403. Closes the gap ADR 0003 left open
  for multipart uploads and for sibling subdomains.
- **HSTS, Permissions-Policy, COOP** headers; HSTS only when
  `NOOK_PUBLIC_URL` is https, never on the plain-HTTP LAN setup.
- **Server timeouts** (`ReadHeaderTimeout`, `IdleTimeout`,
  `MaxHeaderBytes`) instead of `http.ListenAndServe`'s none; graceful
  shutdown on SIGTERM.
- **Safe defaults for public URLs**: with an https `NOOK_PUBLIC_URL`,
  registration defaults to `approval` (anyone may sign up, an admin
  approves each account before it can log in; it stays `open` only on
  a LAN/dev setup, or if set explicitly, with a warning), and
  `NOOK_COOKIE_SECURE=false` refuses to start.
- **`nook backup`**: consistent snapshot (SQLite `VACUUM INTO`) of the
  database plus uploads into one `.tar.gz`, with pruning; cron runs it
  daily through the container. Offline/off-machine copies are a documented
  manual step.
- Dependencies scanned (`govulncheck`, `npm audit`);
  `golang.org/x/crypto` upgraded past two advisories.

## Consequences

- **Cloudflare sees the traffic.** TLS ends at Cloudflare's edge, so it
  can technically read requests, notes included. Accepted for now in
  exchange for no open ports and DDoS protection; revisit (e.g. a
  Tailscale-only mode) if that trade stops being acceptable.
- **Dependency on Cloudflare's free tier.** If it changes, the app is
  unaffected; only the access path changes (options 1 or 2 remain).
- **LAN access goes through the internet too**, since Nook no longer
  listens on the LAN address. Simpler and one consistent URL; slightly
  more latency at home.
- **Access lockout risk:** losing the email account on the allow-list
  means losing remote access until the policy is edited in the
  Cloudflare dashboard. The server itself stays reachable on the LAN
  (SSH), so this is recoverable.
- **Account-lock nuisance:** someone who knows a username could keep it
  locked for up to 30 minutes at a time. With Access in front,
  strangers can't reach the login form, so this needs an allow-listed
  attacker.
- The Raspberry Pi / Docker step (ROADMAP Phase 6) is unaffected: the
  same tunnel and Access setup moves with the app.

## Amendment — 2026-10-02: approval instead of invite-only

Sign-ups on a public instance default to `approval`, not `invite`. Anyone can register; the
account stays "awaiting approval" and cannot log in until an admin
approves (or rejects) it. Admins see a "N waiting" badge in the tab bar
(polled every minute and on window focus) that opens Settings → Users.
Rationale: invite links add friction for every new person, and with
Cloudflare Access in front only allow-listed emails reach the sign-up
form at all. Since 2026-10-18 a sign-up for an address that already has
an account gets the same answer as a new one (the owner is emailed
instead), so approval mode does not reveal which addresses have
accounts even without Access in front.

