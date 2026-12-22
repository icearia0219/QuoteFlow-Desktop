package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/mailbox"
)

func testMailText(id, from, previous, body string) string {
	prev := ""
	if previous != "" {
		prev = "In-Reply-To: " + previous + "\r\n"
	}
	return "From: " + from + "\r\nMessage-ID: <" + id + "@example.org>\r\n" + prev + "Subject: Common subject\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body
}

func mailPreviewCapture(t *testing.T, a testAPI, customer, raw string) messageCommand {
	t.Helper()
	req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/mail/preview", strings.NewReader(raw))
	req.Header.Set("Content-Type", "message/rfc822")
	req.Header.Set("Origin", "http://127.0.0.1:8787")
	req.AddCookie(a.cookie)
	req.Header.Set("X-QuoteFlow-User", a.userID)
	resp := httptest.NewRecorder()
	a.handler.ServeHTTP(resp, req)
	if resp.Code != 200 {
		t.Fatal(resp.Code, resp.Body.String())
	}
	value := decoded[MailPreview](t, resp.Body.Bytes())
	if value.Proof == "" {
		t.Fatal("preview did not bind source text to the current session")
	}
	return messageCommand{Action: "capture", Channel: "email", CustomerID: customer, Sender: value.Sender, Subject: value.Subject, SentAt: value.SentAt, Text: value.Text, ExternalID: value.ExternalID,
		PreviewID: resp.Header().Get("X-Trace-ID"), MailSource: &mailSourceReceipt{Original: value.Text, Proof: value.Proof, References: value.References}}
}

func TestMailThreadOriginalProofAndIsolation(t *testing.T) {
	a := localAPI(t)
	const buyer = "buyer@example.org"
	capture := func(c messageCommand) inboxMessage { return decoded[inboxMessage](t, a.call("messages", c, 200)) }
	view := func(m inboxMessage) mailThreadView {
		return decoded[mailThreadView](t, a.call("mail/thread?id="+m.ID, nil, 200))
	}
	second := mailPreviewCapture(t, a, "c01", testMailText("two", buyer, "<one@example.org>", "改成 200 个。\r\n> 原文私有内容"))
	second.Text = "改成 200 个。"
	second.KeepOriginal = true
	altered := second
	altered.MailSource = &mailSourceReceipt{Original: "我伪造的正文", Proof: second.MailSource.Proof}
	a.call("messages", altered, 400)
	altered = second
	altered.PreviewID = strings.Repeat("f", 32)
	a.call("messages", altered, 400)
	child := capture(second)
	if got := view(child); len(got.IDs) != 1 || got.Original != second.MailSource.Original || !got.Trimmed {
		t.Fatal(got)
	}
	first := capture(mailPreviewCapture(t, a, "c01", testMailText("one", buyer, "", "100个")))
	third := mailPreviewCapture(t, a, "c01", testMailText("three", buyer, "<two@example.org>", "300 个。\r\n> 不保留的原文"))
	third.Text = "300 个。"
	last := capture(third)
	// Never group by shared subject, by cross-customer address, or by
	// untrusted reply headers from a different sender.
	unrelated := []inboxMessage{
		capture(mailPreviewCapture(t, a, "c01", testMailText("four", buyer, "", "新询价"))),
		capture(mailPreviewCapture(t, a, "c02", testMailText("five", buyer, "<one@example.org>", "别的客户"))),
		capture(mailPreviewCapture(t, a, "c01", testMailText("six", "other@example.org", "<one@example.org>", "另一封邮件"))),
	}
	for _, m := range unrelated {
		if got := view(m); !slices.Equal(got.IDs, []string{m.ID}) {
			t.Fatal("unrelated message grouped into thread")
		}
	}
	got := view(last)
	if !got.Trimmed || got.Original != "" || len(got.IDs) != 3 || !slices.Contains(got.IDs, first.ID) || !slices.Contains(got.IDs, child.ID) {
		t.Fatal(got)
	}
	for _, endpoint := range []string{"state", "traces?query=" + child.ID} {
		raw := string(a.call(endpoint, nil, 200))
		if strings.Contains(raw, "原文私有内容") || strings.Contains(raw, "不保留的原文") || strings.Contains(raw, second.MailSource.Proof) {
			t.Fatal("leaked original outside requested message")
		}
	}
	a.call("messages", messageCommand{ID: child.ID, Action: "archive_message", Revision: child.Revision}, 200)
	if got := view(first); len(got.IDs) != 1 {
		t.Fatal("archived message leaked", got)
	}
}

func TestMailThreadConnectedPersonalAndArchive(t *testing.T) {
	f := teamTestServer(t)
	const account = "local-test@example.org"
	const buyer = "buyer@example.org"
	const original = "<parent-private@example.org>"
	const binding = "private-binding"
	var outgoing string
	page := 0
	d := channelSource{Kind: "email", Name: "邮件", Account: account, Key: binding}
	d.Fetch = func(_ context.Context, cursor string) ([]channelItem, string, int, error) {
		page++
		if page == 1 {
			return []channelItem{{Sender: buyer, Text: "询价\n> 历史来信", MessageID: original, External: mailExternalID(buyer, original)}}, "first", 0, nil
		}
		if outgoing == "" || cursor != "first" {
			t.Fatal("unexpected cursor")
		}
		return []channelItem{{Sender: buyer, Text: "改成300个", MessageID: "<next@example.org>", External: mailExternalID(buyer, "<next@example.org>"), References: []string{outgoing}}}, "last", 0, nil
	}
	d.Send = func(_ context.Context, _, _, _, _ string) error { t.Fatal("lost original reply header"); return nil }
	d.Reply = func(_ context.Context, to, _, body, sendID, parent string) error {
		if parent != original || body != "已收到" || to != buyer {
			t.Fatal("wrong reply binding")
		}
		outgoing = mailExternalID(buyer, mailbox.MessageID(account, sendID))
		return nil
	}
	u := f.personalUser("mailowner")
	user := decoded[accountView](t, u.call("auth", nil, 200)).User
	// Retain the very same personal identity across a simulated restart with
	// only this account's mailbox bound.
	f.handler = appRoutes(f.store, channelSet{Team: user.TeamID, Sources: []channelSource{d}}, nil)
	_, cookie := f.authCall(nil, "/login", personalRegistration("mailowner"), 200)
	a := testAPI{t, f.handler, cookie, user.ID}
	other := f.personalUser("otherowner")
	a.call("customers", domain.Customer{Name: "测试客户", Email: buyer}, 200)
	customer := a.state().Customers[0].ID
	sync := func(text string) inboxMessage {
		a.call("channels", channelCommand{Action: "sync", Kind: "email"}, 200)
		items := decoded[struct{ Pending []channelItem }](t, a.call("channels", nil, 200)).Pending
		if len(items) != 1 {
			t.Fatal("unassigned message missing")
		}
		a.call("channels", channelCommand{Action: "assign", ID: items[0].ID, CustomerID: customer, Text: text, Confirmed: true, KeepOriginal: true}, 200)
		return a.state().Messages[0]
	}
	first := sync("询价")
	if outgoing != "" {
		t.Fatal("assignment sent an email")
	}
	draft := decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "draft_reply", ID: first.ID, Revision: first.Revision, Reply: "已收到"}, 200))
	a.call("channels", channelCommand{Action: "deliver", ID: first.ID, Revision: draft.Revision, Text: draft.Reply, Confirmed: true}, 200)
	second := sync("改成300个")
	thread := decoded[mailThreadView](t, a.call("mail/thread?id="+first.ID, nil, 200))
	if !slices.Equal(thread.IDs, []string{first.ID, second.ID}) || !strings.Contains(thread.Original, "历史来信") {
		t.Fatal(thread)
	}
	other.call("mail/thread?id="+first.ID, nil, 409)
	if raw := string(a.call("state", nil, 200)); strings.Contains(raw, original) || strings.Contains(raw, "历史来信") {
		t.Fatal("private metadata leaked")
	}
	backup := func(in personalBackupInput) personalBackupResult {
		t.Helper()
		return decoded[personalBackupResult](t, a.call("personal/backup", in, 200))
	}
	archive := backup(personalBackupInput{Action: "export"})
	preview := backup(personalBackupInput{Action: "preview", Archive: archive.Archive})
	copyAccount := backup(personalBackupInput{Action: "restore", Archive: archive.Archive, Check: preview.Check, Username: "mailarchive", Password: fixturePass})
	view, cookie := f.authCall(nil, "/login", personalRegistration(copyAccount.Username), 200)
	reader := testAPI{t, f.handler, cookie, view.User.ID}
	readOnly := decoded[mailThreadView](t, reader.call("mail/thread?id="+first.ID, nil, 200))
	if !readOnly.Restored || !slices.Equal(readOnly.IDs, thread.IDs) || readOnly.Original != thread.Original {
		t.Fatal("restore lost the original transcript")
	}
	clone := reader.state().Messages[0]
	if clone.Connected || clone.SendID != "" || clone.Delivery != "" {
		t.Fatal("restored active mail transport")
	}
	reader.call("channels", channelCommand{Action: "deliver", ID: clone.ID, Revision: clone.Revision, Confirmed: true, Text: "已收到"}, 409)
	// Verify the portable projection no longer holds the binding, delivery ID
	// or raw reply header. No SMTP/IMAP service is contacted.
	w := a.state()
	w.channels = channelBook{Mail: map[string]mailEvidence{
		first.ID:  {MessageID: original, Outgoing: outgoing, Original: thread.Original, Trimmed: true},
		second.ID: {MessageID: "<next@example.org>", References: []string{outgoing}},
	}, Bindings: map[string]string{first.ID: binding, second.ID: binding}}
	w.channels.Bindings[second.ID] = "different-mailbox"
	if got := w.mailThread(w.inboxByID(first.ID)); len(got.IDs) != 1 {
		t.Fatal("cross-mailbox leak")
	}
	w.channels.Bindings[second.ID] = binding
	snapshot := personalData(w, user.ID)
	b, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(b), original) || strings.Contains(string(b), binding) || strings.Contains(string(b), account) {
		t.Fatal("archive preserved transport metadata")
	}
	copy := snapshot.Workspace
	copy.channels = snapshot.Channels
	restored := copy.mailThread(copy.inboxByID(first.ID))
	if !restored.Restored || len(restored.IDs) != 2 || restored.Original != thread.Original || copy.inboxByID(first.ID).Connected || len(copy.channels.Bindings) > 0 {
		t.Fatal("invalid read-only projection", restored)
	}
}

func TestMailReferencesAndLimits(t *testing.T) {
	raw := testMailText("child", "test@example.com", "<b@example.org>", "inquiry")
	raw = strings.Replace(raw, "Subject:", "References: <a@example.org>\r\n <b@example.org>\r\nSubject:", 1)
	v, e := parseMail([]byte(raw))
	expected := []string{mailExternalID(v.Sender, "<b@example.org>"), mailExternalID(v.Sender, "<a@example.org>")}
	if e != nil || !slices.Equal(v.References, expected) {
		t.Fatal(e, v.References)
	}
	altered := strings.Replace(raw, "In-Reply-To:", "In-Reply-To: <b@example.org>\r\nIn-Reply-To:", 1)
	altered = strings.Replace(altered, "References:", "References: forged ", 1)
	if v, e := parseMail([]byte(altered)); e != nil || len(v.References) != 0 {
		t.Fatal("malformed headers could influence the thread")
	}
}
