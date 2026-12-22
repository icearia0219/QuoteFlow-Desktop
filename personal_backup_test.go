package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

const backupRoute = "personal/backup"

func TestPersonalBackupDoesNotOverwriteOrLeaveFailedCopy(t *testing.T) {
	base := filepath.Join(t.TempDir(), "base.json")
	a := &authService{store: &Store{path: base}}
	if err := os.Mkdir(base+".teams", 0700); err != nil {
		t.Fatal(err)
	}
	// The account file cannot replace a directory, so registry publication
	// must fail after the new workspace file has been written.
	if err := os.Mkdir(base+".accounts.json", 0700); err != nil {
		t.Fatal(err)
	}
	team := id("team")
	path := filepath.Join(base+".teams", team+".json")
	if a.publishPersonalCopy(t.Context(), team, []byte("snapshot"), accountBook{}) == nil {
		t.Fatal("publication should fail")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unregistered workspace retained")
	}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.publishPersonalCopy(t.Context(), team, []byte("snapshot"), accountBook{}) == nil {
		t.Fatal("collision should fail")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "original" {
		t.Fatal("existing file changed")
	}
}

func TestPersonalBackupIsolatedRestore(t *testing.T) {
	f := teamTestServer(t)
	owner := f.personalUser("source")
	account := decoded[accountView](t, owner.call("auth", nil, 200)).User
	q := owner.personalDraftQuote("仅此客户")
	change := func(user testAPI, q domain.Quote, action string) domain.Quote {
		return decoded[domain.Quote](t, user.call("quotes", Change{Action: action, Quote: q, Acknowledge: true}, 200))
	}
	sent := change(owner, change(owner, q, "confirm"), "sent")
	order := decoded[domain.Order](t, owner.call("orders", newOrder(sent, 10000), 200))
	draft := q
	draft.ID = ""
	draft.Version, draft.Revision = 0, 0
	draft = change(owner, draft, "save")
	// Reproduce a pre-upgrade pending record. New personal clients cannot
	// create this state, but restored copies must still be confirmable.
	pending := draft
	pending.Status, pending.SubmittedBy, pending.SubmitterName = "pending", owner.userID, account.Name
	pending.Revision++
	path := func(u *Member) string { return filepath.Join(f.store.path+".teams", u.TeamID+".json") }
	original := &Store{path: path(account)}
	const text = "先报总价，再说单价"
	if err := original.update(func(w *Workspace) error {
		idx, _ := w.quote(pending.ID)
		w.Quotes[idx] = pending
		w.History = []domain.Quote{draft}
		w.CollectionPlans = map[string]CollectionPlan{order.ID: {OwnerID: account.ID, OwnerName: account.Name}}
		w.chats = chatBook{Secrets: map[string]string{"room": "private-seal"}, Rooms: []chatRoom{{ID: "room", CustomerID: q.CustomerID, Owner: account.ID, Lease: now().Unix() + 900, Expires: now().Unix() + 900, Lines: []chatLine{{visitorLine: visitorLine{Text: text}, MessageID: "first", Nonce: "nonce-secret"}}}}}
		w.Messages = []inboxMessage{
			{ID: "first", CustomerID: q.CustomerID, Channel: "web", RoomID: "room", Text: text, Status: "open", Revision: 1},
			{ID: "second", CustomerID: q.CustomerID, Channel: "email", Connected: true, Delivery: "sending", SendID: "send-secret", Status: "open"},
		}
		w.conversations = map[string]*conversation{"room": {Latest: "first", CustomerID: q.CustomerID, Status: "pending", Drafts: map[string]personalDraft{account.ID: {Text: "私稿", For: "first"}, "other": {Text: "unrelated"}}}}
		w.channels = channelBook{Bindings: map[string]string{"second": "channel-secret"}, Pending: []channelItem{{Text: "pending-secret"}}}
		w.preferences = []preference{{ID: "p", MessageID: "first", Label: text, CustomerID: q.CustomerID, Status: "confirmed"}}
		w.open = []inquirySnapshot{{ActorID: "volatile-secret"}}
		w.pending = []RunRecord{{Action: "pending-trace-secret"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(original.path)
	if err != nil {
		t.Fatal(err)
	}
	call := func(in personalBackupInput) personalBackupResult {
		t.Helper()
		out := decoded[personalBackupResult](t, owner.call(backupRoute, in, 200))
		trace := readRecord(t, owner, out.TraceID)
		if trace.Operation != "personal_backup" || trace.Action != in.Action || trace.ActorID != owner.userID {
			t.Fatal("missing backup trace")
		}
		if b, _ := json.Marshal(trace); bytes.Contains(b, []byte("QF1.")) || bytes.Contains(b, []byte(fixturePass)) || bytes.Contains(b, []byte(text)) {
			t.Fatal("secret in backup trace")
		}
		return out
	}
	exported := call(personalBackupInput{Action: "export"})
	if !strings.HasPrefix(exported.Archive, "QF1.") || exported.Customers != 1 || exported.Products != 1 || exported.Orders != 1 || exported.Quotes != 2 || exported.Messages != 2 || strings.Contains(exported.Archive, "仅此客户") {
		t.Fatal("unexpected archive summary")
	}
	if _, err := time.Parse(time.RFC3339, exported.At); err != nil {
		t.Fatal(err)
	}
	preview := call(personalBackupInput{Action: "preview", Archive: exported.Archive})
	if preview.Check == "" || preview.At != exported.At || preview.Archive != "" {
		t.Fatal("invalid preview")
	}
	in := personalBackupInput{Action: "restore", Archive: exported.Archive, Check: preview.Check, Username: "Qf1", Password: "新副本1234📦"}
	result := call(in)
	if result.Username != "qf1" || result.Archive != "" {
		t.Fatal("restore did not return independent account")
	}
	if after, err := os.ReadFile(original.path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("original changed by backup")
	}
	if who := decoded[accountView](t, owner.call("auth", nil, 200)).User; *who != *account {
		t.Fatal("restore changed active login")
	}
	f.handler = routes(f.store)
	f.authCall(nil, "/login", testRegistration(result.Username), 401)
	restored, cookie := f.authCall(nil, "/login", gin.H{"username": result.Username, "password": in.Password}, 200)
	u := restored.User
	if !u.Personal || u.ID == account.ID || u.TeamID == account.TeamID {
		t.Fatal("identity reused")
	}
	clone := testAPI{t, f.handler, cookie, u.ID}
	clone.call(backupRoute, personalBackupInput{Action: "preview", Archive: exported.Archive}, 400)
	w, err := (&Store{path: path(u)}).read()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path(u))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-seal", "nonce-secret", "send-secret", "channel-secret", "pending-secret", "volatile-secret", "pending-trace-secret", "unrelated"} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatalf("copied temporary data: %s", private)
		}
	}
	room := w.chats.find("room")
	c := w.conversations["room"]
	if room == nil || !room.Closed || room.Owner != "" || room.Lease != 0 || room.Expires != 0 || len(w.chats.Secrets) != 0 || c.Status != "closed" || c.Drafts[u.ID].Text != "私稿" || len(w.preferences) != 1 || w.preferenceMessage(q.CustomerID, w.preferences[0].MessageID) == nil {
		t.Fatal("invalid restored conversation")
	}
	if w.Messages[1].Connected || w.Messages[1].Delivery != "" || w.CollectionPlans[order.ID].OwnerID != u.ID || len(w.History) != 1 || len(w.stock) == 0 || w.Products[0].Reserved != 100 {
		t.Fatal("restore lost durable records or inherited delivery state")
	}
	clone.call("chats", chatCommand{ID: "room", Action: "chat_take"}, 409)
	clone.call("traces/"+result.TraceID, nil, 404)
	_, q = w.quote(pending.ID)
	if q.AuthorID != u.ID || q.SubmittedBy != u.ID {
		t.Fatal("pending review cannot be completed")
	}
	q = change(clone, q, "confirm")
	clone.call("quotes/"+q.ID+"/export", nil, 200)
	clone.call("orders", orderChange{Action: "receive", OrderID: order.ID, Revision: order.Revision, Amount: 10000, Reference: "copy-deposit"}, 200)
	if after, _ := os.ReadFile(original.path); !bytes.Equal(before, after) {
		t.Fatal("copy operations changed original records")
	}
}

func TestPersonalBackupGuards(t *testing.T) {
	f := teamTestServer(t)
	owner := f.personalUser("source")
	other := f.personalUser("other")
	team := f.createTeamUser("team", nil, "")
	team.call(backupRoute, personalBackupInput{Action: "export"}, 403)
	owner.call(backupRoute, gin.H{"action": "export", "teamId": "legacy"}, 400)
	export := func() string {
		return decoded[personalBackupResult](t, owner.call(backupRoute, personalBackupInput{Action: "export"}, 200)).Archive
	}
	first, second := export(), export()
	if first == second {
		t.Fatal("two exports reused ciphertext")
	}
	other.call(backupRoute, personalBackupInput{Action: "preview", Archive: first}, 400)
	i := len(first) / 2
	changed := "A"
	if first[i] == 'A' {
		changed = "B"
	}
	for _, bad := range []string{"", "QF1.", "QF2." + first[4:], first[:i] + changed + first[i+1:], first[:i], first + "\n"} {
		owner.call(backupRoute, personalBackupInput{Action: "preview", Archive: bad}, 400)
	}
	check := decoded[personalBackupResult](t, owner.call(backupRoute, personalBackupInput{Action: "preview", Archive: first}, 200)).Check
	in := personalBackupInput{Action: "restore", Archive: first, Username: "restore", Password: fixturePass}
	owner.call(backupRoute, in, 400)
	in.Check = check
	_, another := f.authCall(nil, "/login", testRegistration("source"), 200)
	testAPI{t, f.handler, another, owner.userID}.call(backupRoute, in, 400)
	in.Archive = second
	owner.call(backupRoute, in, 400)
	in.Archive = first
	for _, name := range []string{"SOURCE", "other", "bad user", "ab", strings.Repeat("a", 21)} {
		in.Username = name
		owner.call(backupRoute, in, 400)
	}
	in.Username = "restore"
	for _, password := range []string{strings.Repeat("📦", 7), strings.Repeat("a", 65), strings.Repeat("　", 8)} {
		in.Password = password
		owner.call(backupRoute, in, 400)
	}
	f.authCall(nil, "/login", testRegistration("restore"), 401)
}

func TestPersonalRestoreExistingApprovalAndOpenOrder(t *testing.T) {
	f := teamTestServer(t)
	a := f.personalUser("prioruser")
	u := decoded[accountView](t, a.call("auth", nil, 200)).User
	q := a.personalDraftQuote("原客户")
	original := &Store{path: filepath.Join(f.store.path+".teams", u.TeamID+".json")}
	// Older confirmed versions recorded the same person in both fields.
	// Restoring them must not replace the historical actor with the new ID.
	if err := original.update(func(w *Workspace) error {
		q.Status = "approved"
		q.SubmittedBy, q.SubmitterName = u.ID, u.Name
		q.ReviewedBy, q.ReviewerName = u.ID, u.Name
		q.Revision += 2
		w.Quotes[0] = q
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.call("quotes/"+q.ID+"/export", nil, 200)
	sent := decoded[domain.Quote](t, a.call("quotes", Change{Action: "sent", Quote: q}, 200))
	o := decoded[domain.Order](t, a.call("orders", newOrder(sent, 10000), 200))
	paid := decoded[domain.Order](t, a.call("orders", orderChange{Action: "receive", OrderID: o.ID, Revision: o.Revision, Reference: "previous", Amount: o.Deposit}, 200))
	archive := decoded[personalBackupResult](t, a.call(backupRoute, personalBackupInput{Action: "export"}, 200)).Archive
	check := decoded[personalBackupResult](t, a.call(backupRoute, personalBackupInput{Action: "preview", Archive: archive}, 200)).Check
	a.call(backupRoute, personalBackupInput{Action: "restore", Archive: archive, Check: check, Username: "copy", Password: fixturePass}, 200)
	target, cookie := f.authCall(nil, "/login", testRegistration("copy"), 200)
	b := testAPI{t, f.handler, cookie, target.User.ID}
	w := b.state()
	if w.Quotes[0].ReviewedBy != u.ID || w.Quotes[0].SubmittedBy != u.ID || w.Orders[0].Paid != o.Deposit || w.Orders[0].Receipts[0].ActorID != u.ID {
		t.Fatal("historical approval or deposit altered")
	}
	b.call("quotes/"+q.ID+"/export", nil, 200)
	shipped := decoded[domain.Order](t, b.call("orders", orderChange{Action: "ship", OrderID: o.ID, Revision: paid.Revision, Tracking: "old-order"}, 200))
	done := decoded[domain.Order](t, b.call("orders", orderChange{Action: "receive", OrderID: o.ID, Revision: shipped.Revision, Amount: shipped.Total - shipped.Paid, Reference: "balance"}, 200))
	if done.Status != "completed" || done.ShippedBy != target.User.ID || done.Receipts[1].ActorID != target.User.ID || a.state().Orders[0].Status != "reserved" {
		t.Fatal("existing order did not complete independently")
	}
}
