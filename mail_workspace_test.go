package main

import (
	"context"
	"crypto/rand"
	"errors"

	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/mailbox"
)

const qaInquiry = "小号白色礼品盒100个多少钱？"

// Live and offline exercises use the same handlers, persistence and model-free
// calculation. No listening socket or desktop debug port is opened.
type mailTrial struct {
	cfg          mailbox.Config
	subject      string
	receive      func(context.Context) ([]mailbox.Item, error)
	review       func(string) bool
	confirm      func(string) bool
	progress     func(string)
	fixtureReply func(context.Context, string, string, string, string, string) error
}

// Keep the error output of testAPI.call free of response bodies in this trial.
func (q mailTrial) routes(s *Store, set channelSet) http.Handler {
	h := appRoutes(s, set, nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		for k, v := range rr.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rr.Code)
		if rr.Code < 400 {
			w.Write(rr.Body.Bytes())
		} else {
			w.Write([]byte(`{"error":"mail trial failed"}`))
		}
	})
}

// execute never retries a submission. Returning "" means no reply was sent.
func (q mailTrial) execute(t *testing.T) string {
	t.Helper()
	for _, k := range []string{"MODEL", "API_KEY", "BASE_URL", "CHANNEL_TEAM", "MAIL_ADDRESS", "MAIL_PASSWORD", "MAIL_USERNAME", "MAIL_IMAP", "MAIL_SMTP"} {
		t.Setenv("QUOTEFLOW_"+k, "")
	}
	f := teamTestServer(t)
	f.handler = q.routes(f.store, channelSet{})
	reg := personalRegistration("qftrial")
	reg.Password = rand.Text()
	registered, _ := f.authCall(nil, "/register", reg, 200)
	if registered.User == nil || !registered.User.Personal || registered.User.TeamID == "" {
		t.Fatal("personal registration failed")
	}
	source := mailDriver(q.cfg, func(ctx context.Context, cursor string, _ int) ([]mailbox.Item, string, error) {
		items, err := q.receive(ctx)
		if err != nil || len(items) != 1 {
			return nil, cursor, errors.New("expected one matching test message")
		}
		return items, items[0].ID, nil
	})
	deliveries := 0
	approved := ""
	allow := func(to, subj, body string) bool {
		if approved == "" || approved != body || deliveries != 0 || subj != q.subject || !strings.EqualFold(to, q.cfg.Address) {
			return false
		}
		deliveries++
		return true
	}
	send, reply := source.Send, source.Reply
	if q.fixtureReply != nil {
		reply = q.fixtureReply
		send = func(context.Context, string, string, string, string) error { return errors.New("missing reply header") }
	}
	source.Send = func(ctx context.Context, to, subj, body, id string) error {
		if !allow(to, subj, body) {
			return errors.New("blocked")
		}
		return send(ctx, to, subj, body, id)
	}
	source.Reply = func(ctx context.Context, to, subj, body, id, parent string) error {
		if !allow(to, subj, body) {
			return errors.New("blocked")
		}
		return reply(ctx, to, subj, body, id, parent)
	}
	set := channelSet{Team: registered.User.TeamID, Sources: []channelSource{source}}
	login := func() testAPI {
		f.handler = q.routes(f.store, set)
		user, c := f.authCall(nil, "/login", reg, 200)
		if user.User == nil || user.User.ID != registered.User.ID || c == nil {
			t.Fatal("isolated account mismatch")
		}
		return testAPI{t, f.handler, c, user.User.ID}
	}
	a := login()
	p := seed(true).Products[2]
	p.ID = ""
	a.call("products", p, 200)
	a.call("customers", domain.Customer{Name: "报价联调样例"}, 200)
	customer := a.state().Customers[0].ID
	q.progress("workspace")
	for _, expected := range []int{1, 0} {
		sync := decoded[struct{ Added, Skipped int }](t, a.call("channels", channelCommand{Action: "sync", Kind: "email"}, 200))
		if sync.Added != expected || sync.Skipped != 0 {
			t.Fatal("unexpected sync or deduplication result")
		}
	}
	pending := decoded[struct{ Pending []channelItem }](t, a.call("channels", nil, 200)).Pending
	if len(pending) != 1 || !strings.EqualFold(pending[0].Sender, q.cfg.Address) || pending[0].Text != qaInquiry || pending[0].Subject != q.subject {
		t.Fatal("unexpected pending message")
	}
	q.progress("synced")
	assign := channelCommand{Action: "assign", ID: pending[0].ID, CustomerID: customer, Text: qaInquiry, Confirmed: true}
	id := decoded[struct{ MessageID string }](t, a.call("channels", assign, 200)).MessageID
	a.call("channels", assign, 409)
	message := func() inboxMessage {
		state := a.state()
		m := state.inboxByID(id)
		if len(state.Messages) != 1 || m == nil || !m.Connected || m.CustomerID != customer || m.Channel != "email" || !strings.EqualFold(m.Sender, q.cfg.Address) || m.Text != qaInquiry || m.Subject != q.subject {
			t.Fatal("message binding mismatch")
		}
		return *m
	}
	m := message()
	res := decoded[domain.Result](t, a.call("analyze", map[string]any{"messageId": m.ID, "messageRevision": m.Revision, "message": m.Text, "customerId": customer}, 200))
	if res.Engine != "local" || res.MessageID != id || len(res.Draft.Items) != 1 || res.Draft.Total != 52000 || !strings.Contains(res.Reply, "520") || strings.ContainsAny(res.Reply, "@\x1b") {
		t.Fatal("unexpected local analysis")
	}
	if line := res.Draft.Items[0]; line.SKU != "BX-02" || line.Qty != 100 || line.Price != 520 {
		t.Fatal("unexpected catalog match")
	}
	saved := decoded[domain.Quote](t, a.call("quotes", Change{Action: "save", Quote: res.Draft, SourceTraceID: res.TraceID}, 200))
	linked := message()
	if saved.Status != "draft" || saved.ID == "" || saved.Total != 52000 || linked.QuoteID != saved.ID || linked.AnalysisID != res.TraceID {
		t.Fatal("quote missing link")
	}
	q.progress("priced")
	if !q.review(res.Reply) {
		return ""
	}
	confirmed := decoded[domain.Quote](t, a.call("quotes", Change{Action: "confirm", Quote: saved, Acknowledge: true}, 200))
	if confirmed.Status != "approved" || confirmed.Total != 52000 {
		t.Fatal("confirmation failed")
	}
	draft := decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "draft_reply", ID: id, Revision: message().Revision, Reply: res.Reply}, 200))
	action := channelCommand{Action: "deliver", ID: id, Revision: draft.Revision, Text: draft.Reply}
	a.call("channels", action, 400)
	if draft.Reply != res.Reply || deliveries != 0 {
		t.Fatal("draft guard failed")
	}
	q.progress("draft")
	if !q.confirm(draft.Reply) {
		return ""
	}
	approved = draft.Reply
	action.Confirmed = true
	a.call("channels", action, 200)
	q.progress("accepted")
	a.call("channels", action, 409)
	a = login()
	final := message()
	if deliveries != 1 || final.Delivery != "accepted" || final.Status != "replied" || final.SendID == "" || final.RepliedAt == "" || final.Reply != draft.Reply {
		t.Fatal("receipt missing")
	}
	checkJourneyTrace(t, a, a, final, draft.TraceID, linked.TraceID, m.TraceID)
	q.progress("trace")
	return final.Reply
}

func TestIsolatedMailWorkspace(t *testing.T) {
	for _, expected := range []string{"priced", "draft", "trace"} {
		t.Run(expected, func(t *testing.T) {
			cfg := mailbox.Config{Address: "qa@example.org", Password: "fixture", IMAP: "imap.example.org:993", SMTP: "smtp.example.org:465"}
			subject := "QuoteFlow QA ABCDEFGHIJKLMNOPQRSTUVWXYZ"
			raw := "From: qa@example.org\r\nTo: qa@example.org\r\nSubject: " + subject + "\r\nMessage-ID: <trial@example.org>\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + qaInquiry + "\r\n"
			progress := ""
			q := mailTrial{cfg: cfg, subject: subject, receive: func(context.Context) ([]mailbox.Item, error) {
				return []mailbox.Item{{ID: "test", Raw: []byte(raw)}}, nil
			}, progress: func(code string) { progress = code }, review: func(string) bool { return expected != "priced" }, confirm: func(string) bool { return expected == "trace" }}
			sent := 0
			q.fixtureReply = func(_ context.Context, to, subj, body, id, parent string) error {
				sent++
				if to != cfg.Address || subject != subj || !strings.Contains(body, "520") || parent != "<trial@example.org>" || id == "" {
					t.Error("reply mismatch")
				}
				return nil
			}
			result := q.execute(t)
			if progress != expected || (result != "") != (expected == "trace") || (expected == "trace" && sent != 1) || (expected != "trace" && sent != 0) {
				t.Fatal("unexpected confirmation state")
			}
		})
	}
}
