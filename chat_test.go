package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/domain"
)

type testChatInvite struct {
	ID    string
	Token string
}

func inviteGuest(a testAPI, customer string) testChatInvite {
	a.t.Helper()
	invite := decoded[testChatInvite](a.t, a.call("chats", chatCommand{Action: "chat_new", CustomerID: customer}, 200))
	parts := strings.Split(invite.Token, ".")
	if len(parts) != 3 || parts[1] != invite.ID || len(parts[2]) != 43 {
		a.t.Fatal("invalid visitor invitation")
	}
	return invite
}

// A visitor has neither an account cookie nor an X-QuoteFlow-User header.
func visitChat(ctx context.Context, h http.Handler, token, path string, body any) *httptest.ResponseRecorder {
	verb := http.MethodGet
	if body != nil {
		verb = http.MethodPost
	}
	data, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	req := httptest.NewRequestWithContext(ctx, verb, "http://127.0.0.1:8787/api/"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Chat-Invite", token)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	return out
}

func guestChat(a testAPI, token string, body any, want int) []byte {
	a.t.Helper()
	out := visitChat(a.t.Context(), a.handler, token, "visitor", body)
	if out.Code != want {
		a.t.Fatalf("visitor status %d, want %d", out.Code, want)
	}
	if body != nil && !traceKeyRE.MatchString(out.Header().Get("X-Trace-ID")) {
		a.t.Fatal("visitor POST lost trace ID")
	}
	return out.Body.Bytes()
}

func TestChatExclusiveTakeoverAndTeamIsolation(t *testing.T) {
	f := teamTestServer(t)
	admin := f.createTeamUser("leader", nil, "")
	a := f.createTeamUser("first", &admin, "sales")
	b := f.createTeamUser("second", &admin, "sales")
	other := f.createTeamUser("outside", nil, "")
	a.call("customers", domain.Customer{Name: "客户甲"}, 200)
	invite := inviteGuest(a, a.state().Customers[0].ID)
	guestChat(a, invite.Token, map[string]string{"text": "private-visitor-question", "nonce": "visitor_nonce_100"}, 200)
	msg := b.state().Messages[0]
	if msg.CustomerID != a.state().Customers[0].ID || msg.RoomID != invite.ID || msg.Channel != "web" || msg.Status != "open" {
		t.Fatal("missing web inbox link")
	}

	other.call("chats", chatCommand{Action: "chat_take", ID: invite.ID}, 409)
	if len(decoded[chatBook](t, other.call("chats", nil, 200)).Rooms) != 0 || len(other.state().Messages) != 0 {
		t.Fatal("cross-team chat")
	}
	other.call("traces/"+msg.TraceID, nil, 404)
	other.call("customers", domain.Customer{Name: "客户乙"}, 200)
	foreign := inviteGuest(other, other.state().Customers[0].ID)
	tampered := strings.Split(foreign.Token, ".")[0] + "." + strings.SplitN(invite.Token, ".", 2)[1]
	guestChat(other, tampered, nil, 403)
	guestChat(other, tampered, map[string]string{"text": "foreign", "nonce": "visitor_nonce_200"}, 403)
	if visitChat(t.Context(), a.handler, invite.Token, "chats", nil).Code != 401 ||
		visitChat(t.Context(), a.handler, invite.Token, "state", nil).Code != 401 {
		t.Fatal("invite authorized a staff route")
	}

	// Two staff members can see the same unowned room before either writes.
	start := make(chan struct{})
	type result struct {
		staff testAPI
		code  int
	}
	results := make(chan result, 2)
	take := chatCommand{Action: "chat_take", ID: invite.ID}
	payload, _ := json.Marshal(take)
	for _, staff := range []testAPI{a, b} {
		go func() {
			req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/chats", bytes.NewReader(payload))
			req.AddCookie(staff.cookie)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-QuoteFlow-User", staff.userID)
			out := httptest.NewRecorder()
			<-start
			f.handler.ServeHTTP(out, req)
			results <- result{staff, out.Code}
		}()
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.code != 200 {
		winner, loser = loser, winner
	}
	if winner.code != 200 || loser.code != 400 {
		t.Fatalf("takeover statuses %d, %d", winner.code, loser.code)
	}
	room := decoded[chatBook](t, admin.call("chats", nil, 200)).Rooms[0]
	if room.Owner != winner.staff.userID || room.Lease <= now().Unix() {
		t.Fatal("claim not persisted")
	}
	for _, action := range []string{"chat_renew", "chat_release", "chat_close"} {
		loser.staff.call("chats", chatCommand{Action: action, ID: invite.ID, Confirm: true}, 400)
	}
	reply := chatCommand{Action: "chat_reply", ID: invite.ID, MessageID: msg.ID, Revision: msg.Revision, Text: "已收到", Nonce: "sales_reply_100", Confirm: true}
	loser.staff.call("chats", reply, 400)
	winner.staff.call("chats", chatCommand{Action: "chat_release", ID: invite.ID}, 200)
	loser.staff.call("chats", take, 200)
	admin.call("chats", take, 200)
	loser.staff.call("chats", reply, 400)
	// Force just the staff lease to expire. The customer link remains valid.
	if err := f.store.update(func(w *Workspace) error {
		w.chats.find(invite.ID).Lease = now().Add(-time.Minute).Unix()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	admin.call("chats", reply, 400)
	if decoded[struct{ Staff bool }](t, guestChat(a, invite.Token, nil, 200)).Staff {
		t.Fatal("expired staff shown online")
	}
	a.call("chats", take, 200)
	a.call("chats", reply, 200)
	if len(other.state().Messages) != 0 {
		t.Fatal("foreign team received message")
	}
}

func TestChatGuestAndReplyIdempotency(t *testing.T) {
	a := localAPI(t)
	one, two := inviteGuest(a, "c01"), inviteGuest(a, "c02")
	a.call("chats", chatCommand{Action: "chat_new", CustomerID: "c01"}, 400)
	guestChat(a, "", nil, 403)
	guestChat(a, strings.Replace(one.Token, one.ID, two.ID, 1), nil, 403)
	guestChat(a, one.Token, map[string]any{"text": "fake reply", "nonce": "visitor_nonce_333", "reply": true}, 400)
	guestChat(a, one.Token, map[string]string{"text": "hello", "nonce": "too-short"}, 400)
	guestChat(a, one.Token, map[string]string{"text": strings.Repeat("盒", 3001), "nonce": "visitor_nonce_333"}, 400)
	if len(a.state().Messages) != 0 {
		t.Fatal("invalid visitor input persisted")
	}
	ask := map[string]string{"text": "客户甲要一百个小号礼品盒", "nonce": "visitor_nonce_333"}
	guestChat(a, one.Token, ask, 200)
	before := a.state()
	guestChat(a, one.Token, ask, 200)
	ask["text"] = "客户乙的不同消息"
	guestChat(a, one.Token, ask, 409)
	if got := a.state(); len(got.Messages) != 1 || got.Revision != before.Revision {
		t.Fatal("retry edited workspace")
	}
	guestChat(a, two.Token, ask, 200)
	msg := before.Messages[0]
	if len(a.state().Messages) != 2 {
		t.Fatal("nonce should be scoped to the room")
	}
	reply := chatCommand{ID: one.ID, Action: "chat_reply", Nonce: "staff_nonce_333", MessageID: msg.ID, Revision: msg.Revision, Text: "您好，单价 5.20 元。", Confirm: true}
	a.call("messages", messageCommand{Action: "record_reply", ID: msg.ID, Revision: msg.Revision, Reply: reply.Text, Confirmed: true}, 400)
	a.call("chats", reply, 400)
	a.call("chats", chatCommand{Action: "chat_take", ID: one.ID}, 200)
	bad := reply
	bad.MessageID = a.state().Messages[0].ID
	a.call("chats", bad, 409)
	bad = reply
	bad.Confirm = false
	a.call("chats", bad, 400)
	bad = reply
	bad.Revision++
	a.call("chats", bad, 409)
	a.call("chats", reply, 200)
	rev := a.state().Revision
	a.call("chats", reply, 200)
	reply.Text = "重复点击后改变了文案"
	a.call("chats", reply, 409)
	final := a.state()
	responded := final.inboxByID(msg.ID)
	if final.Revision != rev || responded.Status != "replied" || responded.Revision != msg.Revision+1 {
		t.Fatal("reply committed multiple times")
	}
	raw := guestChat(a, one.Token, nil, 200)
	guest := decoded[struct {
		Staff bool
		Lines []visitorLine
	}](t, raw)
	if !guest.Staff || len(guest.Lines) != 2 || guest.Lines[0].Reply || !guest.Lines[1].Reply || guest.Lines[1].Text != responded.Reply {
		t.Fatal("unexpected visitor transcript")
	}
	for _, private := range []string{msg.ID, one.ID, msg.CustomerID, msg.TraceID, ask["nonce"], reply.Nonce, ask["text"], a.userID, responded.RepliedBy} {
		if private == "" || bytes.Contains(raw, []byte(private)) {
			t.Fatal("visitor received private fields")
		}
	}
}

func TestChatRotateExpireCloseAndWakeReader(t *testing.T) {
	s, err := openStore(filepath.Join(t.TempDir(), "chat.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	first := inviteGuest(a, "c01")
	input := map[string]string{"nonce": "nonce_visitor_100", "text": "请确认库存"}
	// Subscribe first. If the POST instead wins the race, the revision check
	// must still return immediately instead of waiting through the long poll.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	out := make(chan *httptest.ResponseRecorder, 1)
	go func() { out <- visitChat(ctx, a.handler, first.Token, "visitor?since=0", nil) }()
	guestChat(a, first.Token, input, 200)
	select {
	case <-ctx.Done():
		t.Fatal("missed chat update")
	case rec := <-out:
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), input["text"]) {
			t.Fatal("long poll lost visitor message")
		}
	}
	renew := chatCommand{ID: first.ID, Action: "chat_renew"}
	second := decoded[testChatInvite](t, a.call("chats", renew, 200))
	if first.Token == second.Token || second.ID != first.ID {
		t.Fatal("token not rotated")
	}
	guestChat(a, first.Token, nil, 403)
	guestChat(a, first.Token, input, 403)
	if !bytes.Contains(guestChat(a, second.Token, nil, 200), []byte(input["text"])) {
		t.Fatal("rotation lost transcript")
	}
	if err := s.update(func(w *Workspace) error { w.chats.find(first.ID).Expires = now().Add(-time.Second).Unix(); return nil }); err != nil {
		t.Fatal(err)
	}
	guestChat(a, second.Token, nil, 403)
	guestChat(a, second.Token, input, 403)
	third := decoded[testChatInvite](t, a.call("chats", renew, 200))
	closeRoom := chatCommand{ID: first.ID, Action: "chat_close"}
	a.call("chats", closeRoom, 400)
	guestChat(a, third.Token, nil, 200)
	closeRoom.Confirm = true
	a.call("chats", closeRoom, 200)
	guestChat(a, third.Token, nil, 403)
	guestChat(a, third.Token, input, 403)
	a.call("chats", renew, 409)
	workspace, err := s.read()
	if err != nil || workspace.chats.Secrets[first.ID] != "" {
		t.Fatal("closed invite digest retained")
	}
	next := inviteGuest(a, "c01")
	if next.ID == first.ID || bytes.Contains(guestChat(a, next.Token, nil, 200), []byte(input["text"])) {
		t.Fatal("new invite exposed previous chat")
	}
}

func TestChatRestartTraceAndSecretBoundaries(t *testing.T) {
	f := teamTestServer(t)
	f.createTeamUser("original", nil, "")
	staff := f.createTeamUser("another", nil, "")
	staff.call("customers", domain.Customer{Name: "独立客户"}, 200)
	invite := inviteGuest(staff, staff.state().Customers[0].ID)
	parts := strings.Split(invite.Token, ".")
	digest := tokenHash(parts[2])
	ask := map[string]string{"text": "CHAT_PRIVATE_INQUIRY_501", "nonce": "CHAT_PRIVATE_NONCE_501"}
	guestChat(staff, invite.Token, ask, 200)
	msg := staff.state().Messages[0]
	staff.call("chats", chatCommand{ID: invite.ID, Action: "chat_take"}, 200)
	reply := chatCommand{ID: invite.ID, Action: "chat_reply", MessageID: msg.ID, Revision: msg.Revision, Text: "CHAT_PRIVATE_ANSWER_501", Nonce: "CHAT_PRIVATE_NONCE_502", Confirm: true}
	staff.call("chats", reply, 200)
	answered := staff.state().Messages[0]
	// A new Store, registry, journal and auth service re-open the actual files.
	reopened, err := openStore(f.store.path, "", false)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = routes(reopened)
	visitor := testAPI{t: t, handler: f.handler}
	if !bytes.Contains(guestChat(visitor, invite.Token, nil, 200), []byte(reply.Text)) {
		t.Fatal("chat lost at restart")
	}
	view, cookie := f.authCall(nil, "/login", testRegistration("another"), 200)
	after := testAPI{t, f.handler, cookie, view.User.ID}
	guestChat(after, invite.Token, ask, 200)
	if len(after.state().Messages) != 1 {
		t.Fatal("guest nonce did not survive restart")
	}
	for _, resource := range []string{"state", "chats"} {
		raw := after.call(resource, nil, 200)
		if bytes.Contains(raw, []byte(parts[2])) || bytes.Contains(raw, []byte(digest)) {
			t.Fatal("staff API disclosed invitation")
		}
	}
	in := decoded[RunRecord](t, after.call("traces/"+msg.TraceID, nil, 200))
	out := decoded[RunRecord](t, after.call("traces/"+answered.TraceID, nil, 200))
	if in.Operation != "visitor" || in.Action != "chat_message" || in.ActorRole != "visitor" || in.ParentTraceID == "" ||
		out.Operation != "chat" || out.Action != "chat_reply" || out.ActorID != staff.userID || in.MessageID != msg.ID || out.MessageID != msg.ID || !out.Committed || !in.Committed {
		t.Fatal("unlinked chat trace")
	}
	data, err := os.ReadFile(filepath.Join(f.store.path+".teams", view.User.TeamID+".json"))
	if err != nil || !bytes.Contains(data, []byte(digest)) || bytes.Contains(data, []byte(parts[2])) {
		t.Fatal("expected only token digest on disk")
	}
	traces, err := filepath.Glob(filepath.Join(f.store.path+".traces", "*", "*.jsonl"))
	if err != nil || len(traces) == 0 {
		t.Fatal("missing journal")
	}
	for _, file := range traces {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{parts[2], digest, ask["nonce"], ask["text"], reply.Nonce, reply.Text} {
			if bytes.Contains(raw, []byte(private)) {
				t.Fatal("sensitive data in journal")
			}
		}
	}
}
