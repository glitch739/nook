# API authorization matrix

Every rule here is enforced on the server; the web UI only hides
controls the server would refuse anyway. Covered by the cross-user,
role-boundary, archive and realtime tests in
`backend/internal/httpapi/*_test.go`.

**Roles:** V viewer, E editor, A admin, O owner. A user's role in a
space is the stronger of a direct space membership and a membership of
the space's group. An archived space or group grants nothing.

**Answers:** a missing resource and one the caller may not see both
answer `404`, so IDs can't be probed. A role that is too weak for a
visible resource answers `403` or `404`. Any write to an archived page
answers `409` until it is restored. Bodies are decoded into fixed
request structs, so server-owned fields (`id`, `space_id`,
`created_by`, roles) can't be set through extra JSON fields.

| Route | Who | Resource rule |
|---|---|---|
| `GET /healthz`, `GET /api/auth/config` | public | none |
| `POST /api/auth/login`, `register`, `invite/check`, `verify-email`, `forgot`, `reset` | public, strict per-IP limit | password / one-time token; `forgot` and approval-mode `register` answer the same whether or not the address has an account |
| `POST /api/auth/logout` | session cookie | deletes that session |
| `GET/PUT /api/me`, `GET/PUT /api/me/preferences`, `POST /api/me/verify-email` | signed in | own account; changing the e-mail needs the current password |
| `PUT /api/me/password` | signed in, strict limit | current password; ends the other sessions |
| `GET/DELETE /api/me/sessions[/{id}]` | signed in | own sessions only |
| `/api/admin/users…`, `/api/admin/invites…` | instance admin | the last active admin can't be demoted or disabled; only disabled accounts can be deleted; group invites only into the admin's own groups, up to their own role |
| `GET /api/spaces`, `GET /api/sidebar`, `GET /api/groups`, `GET /api/archive` | signed in | filtered to the caller's memberships |
| `POST /api/spaces` | group E | |
| `PUT /api/spaces/{id}` | space E | |
| `DELETE /api/spaces/{id}`, `PUT /api/spaces/{id}/move` | space O (and target group E) | |
| `PUT /api/spaces/order`, `PUT /api/groups/order` | signed in | must be exactly the caller's own list |
| `POST /api/spaces/{id}/restore`, `DELETE /api/archive/spaces/{id}` | space O or group O | |
| `POST /api/groups` | signed in | creator becomes owner |
| `PUT /api/groups/{id}` | group A | |
| `DELETE /api/groups/{id}`, `POST …/restore`, `DELETE /api/archive/groups/{id}` | group O | archiving needs a group without live spaces |
| `GET /api/groups/{id}/members` | group V | |
| `POST /api/groups/{id}/members`, `PUT …/members/{user}` | group A | can't grant above own role or change someone above own role |
| `DELETE /api/groups/{id}/members/{user}` | self, or group A for others | the last owner can't leave or be removed |
| `POST /api/spaces/{id}/pages` | space E | parent must be a live page in the same space |
| `GET /api/spaces/{id}/pages`, `GET /api/spaces/{id}/activity` | space V | |
| `PUT /api/spaces/{id}/pages/order` | space E | exactly the current siblings |
| `GET /api/pages/{id}`, `…/items`, `…/export.md`, `…/versions[/{v}]`, `…/backlinks`, `…/activity` | space V | backlinks filtered per source space |
| `PUT /api/pages/{id}`, `DELETE /api/pages/{id}` | space E | page not archived; content writes refused while the page is edited live |
| `PUT /api/pages/{id}/move` | E in both spaces | new parent live, in the target space, not inside the page |
| `POST /api/pages/{id}/restore`, `DELETE /api/archive/pages/{id}` | space E | page must be archived |
| `GET /api/search` | signed in | only pages in the caller's live spaces |
| `GET /api/export.zip` | signed in | only the caller's spaces |
| `GET /api/pages/{id}/rows`, `…/people` | space V | must be a database |
| `POST /api/pages/{id}/properties`, `PUT …/columns/order`, `…/board-order`, `…/board-columns` | space E | database not archived; property belongs to it |
| `PUT/DELETE /api/properties/{id}` | E on the property's database | |
| `PUT /api/pages/{row}/properties/{prop}` | space E | row not archived; property belongs to the row's database; a person value must be a member of the space |
| `PUT/DELETE /api/pages/{id}/cover`, `PUT …/cover/position` | space E | page not archived |
| `GET /api/pages/{id}/cover`, `…/cover/meta` | space V | |
| `POST /api/pages/{id}/images`, `POST …/attachments` | space E | page not archived; type checked (images by content), size limits |
| `GET /api/pages/{id}/images/{img}`, `…/attachments/{att}[/view, /index]` | space V | the file must belong to that page; downloads are sandboxed |
| `GET /api/pages/{id}/collab` (WebSocket) | space V read-only, E read-write | same-origin; access re-checked right after any change that can remove it, and every 25 s; presence names set by the server |
| `GET /api/events` (SSE) | signed in | carries "something changed" signals only, no content |

Cross-site writes are rejected (`Sec-Fetch-Site` / `Origin`), session
cookies are `HttpOnly`, `SameSite=Lax` and `Secure` behind https; see
[SECURITY.md](../SECURITY.md) and [ADR 0003](adr/0003-csrf-strategy.md).
