package httpapi

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

// User B must not read, change or delete anything in user A's private
// space through any route: every attempt answers 403 or 404 and A's
// data is unchanged afterwards. Also covers role boundaries inside a
// shared group, ended sessions and malformed input.
func TestCrossUserIsolation(t *testing.T) {
	e := newTestEnv(t, RegOpen)
	alice, bob := e.client(), e.client()
	e.do(t, alice, "POST", "/api/auth/register", m{"email": "alice@example.hu", "username": "alice", "password": "hosszujelszo"}, nil)
	e.do(t, bob, "POST", "/api/auth/register", m{"email": "bob@example.hu", "username": "bob", "password": "hosszujelszo"}, nil)

	// Alice's private data: a page with a secret word, a database with a
	// row and a column, an image, an attachment.
	sp := e.privateSpace(t, alice)
	const secret = "zebrapassword"
	content := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"` + secret + `"}]}]}`
	var page, dbPage, row pageResponse
	e.do(t, alice, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "Private " + secret}, &page)
	if code := e.do(t, alice, "PUT", "/api/pages/"+page.ID, m{"content_json": content}, nil); code != 200 {
		t.Fatalf("alice sets content = %d", code)
	}
	e.do(t, alice, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "DB", "kind": "database"}, &dbPage)
	e.do(t, alice, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "Row", "parent_page_id": dbPage.ID}, &row)
	var prop idResp
	if code := e.do(t, alice, "POST", "/api/pages/"+dbPage.ID+"/properties", m{"name": "Note", "type": "text"}, &prop); code != 201 {
		t.Fatalf("alice creates property = %d", code)
	}
	if code := e.do(t, alice, "PUT", "/api/pages/"+row.ID+"/properties/"+prop.ID, m{"value": "keep"}, nil); code != 204 {
		t.Fatalf("alice sets cell = %d", code)
	}
	code, img := uploadImage(t, e, alice, page.ID, testPNG)
	if code != 201 {
		t.Fatalf("alice uploads image = %d", code)
	}
	code, att := uploadFile(t, e, alice, page.ID, "notes.eml", []byte("Subject: hi\r\n\r\n"+secret))
	if code != 201 {
		t.Fatalf("alice uploads attachment = %d", code)
	}
	bobSpace := e.privateSpace(t, bob)
	var bobGroup idResp
	e.do(t, bob, "POST", "/api/groups", m{"name": "Bob's"}, &bobGroup)

	p, d, r := "/api/pages/"+page.ID, "/api/pages/"+dbPage.ID, "/api/pages/"+row.ID
	attempts := []struct {
		method, path string
		body         any
	}{
		{"GET", p, nil},
		{"PUT", p, m{"title": "pwned", "content_json": `{"type":"doc"}`}},
		{"PUT", p + "/move", m{"space_id": bobSpace.ID}},
		{"DELETE", p, nil},
		{"GET", p + "/export.md", nil},
		{"GET", p + "/versions", nil},
		{"GET", p + "/backlinks", nil},
		{"GET", p + "/activity", nil},
		{"GET", p + "/items", nil},
		{"GET", p + "/cover", nil},
		{"GET", p + "/cover/meta", nil},
		{"DELETE", p + "/cover", nil},
		{"PUT", p + "/cover/position", m{"position_y": 0.1}},
		{"GET", p + "/images/" + img.ID, nil},
		{"GET", p + "/attachments/" + att.ID, nil},
		{"GET", p + "/attachments/" + att.ID + "/view", nil},
		{"GET", p + "/attachments/" + att.ID + "/index", nil},
		{"GET", p + "/collab", nil},
		{"POST", p + "/restore", nil},
		{"DELETE", "/api/archive/pages/" + page.ID, nil},
		{"GET", d + "/rows", nil},
		{"GET", d + "/people", nil},
		{"POST", d + "/properties", m{"name": "x", "type": "text"}},
		{"PUT", d + "/columns/order", m{"property_ids": []string{prop.ID}}},
		{"PUT", d + "/board-order", m{"row_ids": []string{row.ID}}},
		{"PUT", d + "/board-columns", m{"property_id": prop.ID, "keys": []string{}}},
		{"PUT", "/api/properties/" + prop.ID, m{"name": "pwned"}},
		{"DELETE", "/api/properties/" + prop.ID, nil},
		{"PUT", r + "/properties/" + prop.ID, m{"value": "pwned"}},
		{"GET", "/api/spaces/" + sp.ID + "/pages", nil},
		{"POST", "/api/spaces/" + sp.ID + "/pages", m{"title": "planted"}},
		{"PUT", "/api/spaces/" + sp.ID + "/pages/order", m{"parent_page_id": nil, "page_ids": []string{page.ID, dbPage.ID}}},
		{"GET", "/api/spaces/" + sp.ID + "/activity", nil},
		{"PUT", "/api/spaces/" + sp.ID, m{"name": "pwned"}},
		{"PUT", "/api/spaces/" + sp.ID + "/move", m{"group_id": bobGroup.ID}},
		{"DELETE", "/api/spaces/" + sp.ID, nil},
		{"POST", "/api/spaces/" + sp.ID + "/restore", nil},
		{"DELETE", "/api/archive/spaces/" + sp.ID, nil},
		{"POST", "/api/spaces", m{"name": "x", "type": "shared", "group_id": sp.GroupID}},
		{"GET", "/api/groups/" + sp.GroupID + "/members", nil},
		{"POST", "/api/groups/" + sp.GroupID + "/members", m{"username": "bob", "role": "owner"}},
		{"PUT", "/api/groups/" + sp.GroupID, m{"name": "pwned"}},
		{"DELETE", "/api/groups/" + sp.GroupID, nil},
		{"DELETE", "/api/archive/groups/" + sp.GroupID, nil},
		// Bob's own page may not be nested under, or moved into, Alice's tree.
		{"POST", "/api/spaces/" + bobSpace.ID + "/pages", m{"title": "x", "parent_page_id": page.ID}},
		{"GET", "/api/admin/users", nil},
		{"PUT", "/api/admin/users/" + alicesID(t, e), m{"status": "disabled"}},
	}
	for _, a := range attempts {
		code := e.do(t, bob, a.method, a.path, a.body, nil)
		if code != 403 && code != 404 && !(code == 400 && strings.Contains(a.path, bobSpace.ID)) {
			t.Errorf("bob %s %s = %d, want 403/404", a.method, a.path, code)
		}
	}

	// Alice's data is untouched.
	var got pageResponse
	if code := e.do(t, alice, "GET", p, nil, &got); code != 200 || got.Title != "Private "+secret ||
		got.ContentJSON != content || got.SpaceID != sp.ID {
		t.Fatalf("alice's page changed: %d %+v", code, got)
	}
	var rows struct {
		Properties []propertyResponse `json:"properties"`
		Rows       []struct {
			ID     string         `json:"id"`
			Values map[string]any `json:"values"`
		} `json:"rows"`
	}
	e.do(t, alice, "GET", d+"/rows", nil, &rows)
	if len(rows.Properties) != 1 || rows.Properties[0].Name != "Note" || len(rows.Rows) != 1 || rows.Rows[0].Values[prop.ID] != "keep" {
		t.Fatalf("alice's database changed: %+v", rows)
	}
	var tree []treeNodeResponse
	e.do(t, alice, "GET", "/api/spaces/"+sp.ID+"/pages", nil, &tree)
	if len(tree) != 2 {
		t.Fatalf("alice's tree has %d top-level pages, want 2", len(tree))
	}

	// Search and export show Bob nothing of Alice's.
	var hits []searchResultResponse
	e.do(t, bob, "GET", "/api/search?q="+secret, nil, &hits)
	if len(hits) != 0 {
		t.Fatalf("bob's search found %+v", hits)
	}
	if strings.Contains(zipText(t, e, bob), secret) {
		t.Fatal("bob's export contains alice's page")
	}
	if !strings.Contains(zipText(t, e, alice), secret) {
		t.Fatal("alice's own export lacks her page (test is not checking anything)")
	}

	// Role boundaries in a shared group: a viewer reads only, an editor
	// edits pages but can't manage the space or the group.
	carol, dave := e.client(), e.client()
	e.do(t, carol, "POST", "/api/auth/register", m{"email": "carol@example.hu", "username": "carol", "password": "hosszujelszo"}, nil)
	e.do(t, dave, "POST", "/api/auth/register", m{"email": "dave@example.hu", "username": "dave", "password": "hosszujelszo"}, nil)
	var team, shared idResp
	var doc pageResponse
	e.do(t, alice, "POST", "/api/groups", m{"name": "Team"}, &team)
	e.do(t, alice, "POST", "/api/groups/"+team.ID+"/members", m{"username": "carol", "role": "viewer"}, nil)
	e.do(t, alice, "POST", "/api/groups/"+team.ID+"/members", m{"username": "dave", "role": "editor"}, nil)
	e.do(t, alice, "POST", "/api/spaces", m{"name": "Shared", "type": "shared", "group_id": team.ID}, &shared)
	e.do(t, alice, "POST", "/api/spaces/"+shared.ID+"/pages", m{"title": "Team doc"}, &doc)
	tp := "/api/pages/" + doc.ID
	expect := func(c *http.Client, who, method, path string, body any, want ...int) {
		t.Helper()
		code := e.do(t, c, method, path, body, nil)
		for _, w := range want {
			if code == w {
				return
			}
		}
		t.Errorf("%s %s %s = %d, want %v", who, method, path, code, want)
	}
	expect(carol, "viewer", "GET", tp, nil, 200)
	expect(carol, "viewer", "PUT", tp, m{"title": "x"}, 403, 404)
	expect(carol, "viewer", "DELETE", tp, nil, 403, 404)
	expect(carol, "viewer", "POST", "/api/spaces/"+shared.ID+"/pages", m{"title": "x"}, 403, 404)
	expect(carol, "viewer", "POST", "/api/groups/"+team.ID+"/members", m{"username": "bob", "role": "viewer"}, 403, 404)
	expect(dave, "editor", "PUT", tp, m{"title": "Edited"}, 200)
	expect(dave, "editor", "DELETE", "/api/spaces/"+shared.ID, nil, 403, 404)
	expect(dave, "editor", "PUT", "/api/groups/"+team.ID+"/members/"+alicesID(t, e), m{"role": "viewer"}, 403, 404)
	expect(dave, "editor", "POST", "/api/groups/"+team.ID+"/members", m{"username": "bob", "role": "viewer"}, 403, 404)
	expect(bob, "outsider", "GET", tp, nil, 404)
	// Removing Carol from the group ends her access at once.
	expect(alice, "owner", "DELETE", "/api/groups/"+team.ID+"/members/"+userID(t, e, "carol"), nil, 204)
	expect(carol, "removed viewer", "GET", tp, nil, 404)

	// Ended sessions: logged out, and expired.
	old := cookieOf(t, e, bob)
	expect(bob, "bob", "POST", "/api/auth/logout", nil, 200)
	reuse := &http.Client{}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
	req.AddCookie(old)
	if res, err := reuse.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("logged-out cookie reused = %v %v, want 401", res.StatusCode, err)
	}
	e.do(t, bob, "POST", "/api/auth/login", m{"login": "bob", "password": "hosszujelszo"}, nil)
	if _, err := e.db.Exec(`UPDATE sessions SET expires_at = '2000-01-01T00:00:00.000Z' WHERE user_id = ?;`, userID(t, e, "bob")); err != nil {
		t.Fatal(err)
	}
	expect(bob, "expired bob", "GET", "/api/me", nil, 401)

	// Malformed and oversized input, and fields the server owns.
	expect(alice, "alice", "PUT", p, "not an object", 400)
	raw, _ := http.NewRequest("PUT", e.srv.URL+p, strings.NewReader(`{"title": `))
	if res, _ := alice.Do(raw); res.StatusCode != 400 {
		t.Errorf("truncated JSON = %d, want 400", res.StatusCode)
	}
	big := `{"title":"` + strings.Repeat("a", pageUpdateBodyLimit) + `"}`
	raw, _ = http.NewRequest("PUT", e.srv.URL+p, strings.NewReader(big))
	if res, _ := alice.Do(raw); res.StatusCode != 413 {
		t.Errorf("oversized body = %d, want 413", res.StatusCode)
	}
	e.do(t, alice, "PUT", p, m{"title": "Renamed", "space_id": bobSpace.ID, "created_by": "someone", "id": "x"}, &got)
	if got.ID != page.ID || got.SpaceID != sp.ID || got.CreatedBy != alicesID(t, e) {
		t.Fatalf("server-owned fields changed through PUT: %+v", got)
	}
	expect(alice, "alice", "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "x", "kind": "admin"}, 400)
	expect(alice, "alice", "POST", "/api/groups/"+team.ID+"/members", m{"username": "bob", "role": "superuser"}, 400)
}

func alicesID(t *testing.T, e *testEnv) string { return userID(t, e, "alice") }

func userID(t *testing.T, e *testEnv, username string) string {
	t.Helper()
	u, err := e.users.GetByUsername(t.Context(), username)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func cookieOf(t *testing.T, e *testEnv, c *http.Client) *http.Cookie {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL, nil)
	for _, ck := range c.Jar.Cookies(req.URL) {
		return ck
	}
	t.Fatal("no session cookie")
	return nil
}

// zipText is every file of c's export ZIP concatenated.
func zipText(t *testing.T, e *testEnv, c *http.Client) string {
	t.Helper()
	res, err := c.Get(e.srv.URL + "/api/export.zip")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("export.zip = %d, not a zip: %v", res.StatusCode, err)
	}
	var all strings.Builder
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		all.WriteString(f.Name + "\n" + string(b))
	}
	return all.String()
}
