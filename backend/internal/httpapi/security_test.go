package httpapi

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// In approval mode a sign-up for an address that already has an account
// gets the same answer as a new one; the owner is told by email instead.
func TestRegisterDoesNotRevealExistingEmail(t *testing.T) {
	e := newTestEnv(t, RegApproval)
	answer := func(email, username string) (int, string) {
		var body map[string]any
		code := e.do(t, e.client(), "POST", "/api/auth/register", m{"email": email, "username": username, "password": "hosszujelszo"}, &body)
		b, _ := json.Marshal(body)
		return code, string(b)
	}
	newCode, newBody := answer("anna@example.hu", "anna")
	dupCode, dupBody := answer("Anna@Example.hu", "anna2")
	if newCode != 202 || dupCode != newCode || dupBody != newBody {
		t.Fatalf("new = %d %s, existing email = %d %s; want identical 202", newCode, newBody, dupCode, dupBody)
	}
	if _, err := e.users.GetByUsername(t.Context(), "anna2"); err == nil {
		t.Fatal("an account was created for an address that already has one")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !e.mail.sentTo("anna@example.hu", "already has one") {
		if time.Now().After(deadline) {
			t.Fatal("the address's owner was not told about the attempt")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Open mode logs a new account in at once, so it reports the conflict.
	open := newTestEnv(t, RegOpen)
	open.do(t, open.client(), "POST", "/api/auth/register", m{"email": "b@example.hu", "username": "bela", "password": "hosszujelszo"}, nil)
	if code := open.do(t, open.client(), "POST", "/api/auth/register", m{"email": "b@example.hu", "username": "bela2", "password": "hosszujelszo"}, nil); code != 409 {
		t.Fatalf("open mode duplicate = %d, want 409", code)
	}
}

func (f *fakeMailer) sentTo(to, text string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sent {
		if strings.HasPrefix(s, to+"|") && strings.Contains(s, text) {
			return true
		}
	}
	return false
}

// An archived page is read-only through every route until it is
// restored; reading, restoring and deleting it still work.
func TestArchivedPageIsReadOnly(t *testing.T) {
	e := newTestEnv(t, RegOpen)
	a := e.client()
	e.do(t, a, "POST", "/api/auth/register", m{"email": "a@example.hu", "username": "anna", "password": "hosszujelszo"}, nil)
	sp := e.privateSpace(t, a)
	var doc, dbPage, row, other pageResponse
	var prop idResp
	e.do(t, a, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "Doc"}, &doc)
	e.do(t, a, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "DB", "kind": "database"}, &dbPage)
	e.do(t, a, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "Row", "parent_page_id": dbPage.ID}, &row)
	e.do(t, a, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "Other"}, &other)
	e.do(t, a, "POST", "/api/pages/"+dbPage.ID+"/properties", m{"name": "Note", "type": "text"}, &prop)
	for _, id := range []string{doc.ID, dbPage.ID} {
		if code := e.do(t, a, "DELETE", "/api/pages/"+id, nil, nil); code != 204 {
			t.Fatalf("archive = %d", code)
		}
	}

	p, d := "/api/pages/"+doc.ID, "/api/pages/"+dbPage.ID
	for _, w := range []struct {
		method, path string
		body         any
	}{
		{"PUT", p, m{"title": "edited"}},
		{"PUT", p + "/move", m{"space_id": sp.ID}},
		{"DELETE", p, nil},
		{"DELETE", p + "/cover", nil},
		{"PUT", p + "/cover/position", m{"position_y": 0.5}},
		{"POST", "/api/spaces/" + sp.ID + "/pages", m{"title": "child", "parent_page_id": doc.ID}},
		{"PUT", "/api/pages/" + other.ID + "/move", m{"space_id": sp.ID, "parent_page_id": doc.ID}},
		{"POST", d + "/properties", m{"name": "x", "type": "text"}},
		{"PUT", "/api/properties/" + prop.ID, m{"name": "x"}},
		{"DELETE", "/api/properties/" + prop.ID, nil},
		{"PUT", "/api/pages/" + row.ID + "/properties/" + prop.ID, m{"value": "x"}},
		{"PUT", d + "/board-order", m{"row_ids": []string{row.ID}}},
	} {
		if code := e.do(t, a, w.method, w.path, w.body, nil); code != 409 {
			t.Errorf("%s %s on archived = %d, want 409", w.method, w.path, code)
		}
	}
	if code, _ := uploadImage(t, e, a, doc.ID, testPNG); code != 409 {
		t.Errorf("image upload to archived = %d, want 409", code)
	}
	if code, _ := uploadFile(t, e, a, doc.ID, "a.txt", []byte("x")); code != 409 {
		t.Errorf("attachment upload to archived = %d, want 409", code)
	}

	var got pageResponse
	if code := e.do(t, a, "GET", p, nil, &got); code != 200 || got.Title != "Doc" {
		t.Fatalf("read archived = %d %q", code, got.Title)
	}
	if code := e.do(t, a, "POST", p+"/restore", nil, nil); code != 204 {
		t.Fatalf("restore = %d", code)
	}
	if code := e.do(t, a, "PUT", p, m{"title": "edited"}, nil); code != 200 {
		t.Fatalf("edit after restore = %d", code)
	}
	if code := e.do(t, a, "DELETE", "/api/archive/pages/"+dbPage.ID, nil, nil); code != 204 {
		t.Fatalf("permanent delete of archived = %d", code)
	}
}

// Realtime editing: removing a member closes their open editor at once
// (not at the next ping) and nothing they send afterwards is stored; and
// nobody can show a cursor under another person's name.
func TestCollabRevocationAndPresence(t *testing.T) {
	e := newTestEnv(t, RegOpen)
	alice, bob, carol := e.client(), e.client(), e.client()
	for _, u := range []struct {
		c    *http.Client
		name string
	}{{alice, "alice"}, {bob, "bob"}, {carol, "carol"}} {
		e.do(t, u.c, "POST", "/api/auth/register", m{"email": u.name + "@example.hu", "username": u.name, "display_name": strings.ToUpper(u.name[:1]) + u.name[1:], "password": "hosszujelszo"}, nil)
	}
	var team, sp idResp
	var doc pageResponse
	e.do(t, alice, "POST", "/api/groups", m{"name": "Team"}, &team)
	e.do(t, alice, "POST", "/api/groups/"+team.ID+"/members", m{"username": "bob", "role": "editor"}, nil)
	e.do(t, alice, "POST", "/api/groups/"+team.ID+"/members", m{"username": "carol", "role": "viewer"}, nil)
	e.do(t, alice, "POST", "/api/spaces", m{"name": "Shared", "type": "shared", "group_id": team.ID}, &sp)
	e.do(t, alice, "POST", "/api/spaces/"+sp.ID+"/pages", m{"title": "Doc"}, &doc)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/api/pages/" + doc.ID + "/collab"
	dial := func(c *http.Client) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: c})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.CloseNow() })
		return ws
	}
	// next returns the next text message's "t", or the binary payload.
	next := func(ws *websocket.Conn) (string, []byte, error) {
		typ, data, err := ws.Read(ctx)
		if err != nil || typ == websocket.MessageBinary {
			return "", data, err
		}
		var msg struct{ T string }
		json.Unmarshal(data, &msg)
		return msg.T, nil, nil
	}
	waitFor := func(ws *websocket.Conn, want string) {
		t.Helper()
		for {
			got, _, err := next(ws)
			if err != nil {
				t.Fatalf("waiting for %q: %v", want, err)
			}
			if got == want {
				return
			}
		}
	}

	// An outsider can't even open the socket.
	outsider := e.client()
	e.do(t, outsider, "POST", "/api/auth/register", m{"email": "o@example.hu", "username": "outsider", "password": "hosszujelszo"}, nil)
	if _, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: outsider}); err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("outsider dial: err=%v", err)
	}

	bws := dial(bob)
	waitFor(bws, "synced")
	bws.Write(ctx, websocket.MessageBinary, []byte{1, 'u', '1'})
	waitFor(bws, "ack")

	aws := dial(alice)
	waitFor(aws, "synced")
	cws := dial(carol)
	waitFor(cws, "synced")

	// Carol (viewer) claims to be Alice and tries to clear Bob's cursor.
	spoof := awarenessFrame(map[uint64]string{
		42: `{"user":{"name":"Alice","color":"#e03e3e"},"cursor":null}`,
		7:  `null`,
	})
	cws.Write(ctx, websocket.MessageBinary, spoof)
	for {
		_, data, err := next(aws)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) == 0 || data[0] != 2 {
			continue
		}
		states := decodeAwarenessFrame(t, data)
		if len(states) != 1 || !strings.Contains(states[42], `"name":"Carol"`) || strings.Contains(states[42], "Alice") {
			t.Fatalf("relayed presence = %v; want only Carol's own entry, under her name", states)
		}
		break
	}

	// Removing Bob closes his socket right away.
	start := time.Now()
	if code := e.do(t, alice, "DELETE", "/api/groups/"+team.ID+"/members/"+userID(t, e, "bob"), nil, nil); code != 204 {
		t.Fatalf("remove bob = %d", code)
	}
	bws.Write(ctx, websocket.MessageBinary, []byte{1, 'u', '2'}) // too late
	for {
		if _, _, err := next(bws); err != nil {
			break
		}
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("bob's socket closed after %v; want immediately", took)
	}
	_, _, updates, err := e.collab.Load(ctx, doc.ID)
	if err != nil || len(updates) != 1 || string(updates[0].Data) != "u1" {
		t.Fatalf("stored updates = %+v %v; want only the one sent before removal", updates, err)
	}
}

func awarenessFrame(states map[uint64]string) []byte {
	b := binary.AppendUvarint([]byte{2}, uint64(len(states)))
	for id, s := range states {
		b = binary.AppendUvarint(b, id)
		b = binary.AppendUvarint(b, 1)
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	return b
}

func decodeAwarenessFrame(t *testing.T, data []byte) map[uint64]string {
	t.Helper()
	b := data[1:]
	read := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			t.Fatalf("bad awareness frame %v", data)
		}
		b = b[n:]
		return v
	}
	out := map[uint64]string{}
	for range read() {
		id := read()
		read() // clock
		size := read()
		out[id] = string(b[:size])
		b = b[size:]
	}
	return out
}

// The live-update stream ends once its session is gone.
func TestEventsStreamEndsAfterLogout(t *testing.T) {
	defer func(old time.Duration) { sseHeartbeat = old }(sseHeartbeat)
	sseHeartbeat = 50 * time.Millisecond
	e := newTestEnv(t, RegOpen)
	c := e.client()
	e.do(t, c, "POST", "/api/auth/register", m{"email": "s@example.hu", "username": "sara", "password": "hosszujelszo"}, nil)
	res, err := c.Get(e.srv.URL + "/api/events")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("open stream: %v", err)
	}
	ended := make(chan struct{})
	go func() {
		io.Copy(io.Discard, res.Body)
		close(ended)
	}()
	e.do(t, c, "POST", "/api/auth/logout", nil, nil)
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		res.Body.Close() // so the test server can shut down
		t.Fatal("stream still open 3 s after logout")
	}
}
