package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

// Only the transport boundary is fake. Both providers return the same external
// ID and replay it on every page so deduplication must be scoped to the source.
type journeySource struct {
	kind, sender, subject string
	cursors               []string
	sends                 []journeySubmission
}

type journeySubmission struct{ to, subject, body, id string }

const journeyText = "要一百个小号礼品盒白色的多少钱"
const journeyExternal = "synthetic-external-1"

func (d *journeySource) source() channelSource {
	return channelSource{
		Kind: d.kind, Name: d.kind, Account: "private-account-" + d.kind, Key: "private-key-" + d.kind,
		Fetch: func(_ context.Context, cursor string) ([]channelItem, string, int, error) {
			d.cursors = append(d.cursors, cursor)
			item := channelItem{Sender: d.sender, Subject: d.subject, Text: journeyText, External: journeyExternal, SentAt: "2026-12-14T10:00:00+08:00"}
			return []channelItem{item}, d.kind + "-cursor", 0, nil
		},
		Send: func(_ context.Context, to, subject, body, id string) error {
			d.sends = append(d.sends, journeySubmission{to, subject, body, id})
			return nil
		},
	}
}

func TestOmniJourney(t *testing.T) {
	t.Setenv("QUOTEFLOW_MODEL", "")
	t.Setenv("QUOTEFLOW_BASE_URL", "")
	f := teamTestServer(t)
	email := &journeySource{kind: "email", sender: "buyer@example.invalid", subject: "包装报价"}
	wecom := &journeySource{kind: "wecom", sender: "private-wecom-buyer"}
	f.handler = appRoutes(f.store, channelSet{Team: "legacy", Sources: []channelSource{email.source(), wecom.source()}}, nil)
	admin := f.createTeamUser("owner", nil, "")
	seller := f.createTeamUser("seller", &admin, "sales")
	other := f.createTeamUser("stranger", nil, "")
	product := seed(true).Products[2]
	product.ID = ""
	admin.call("products", product, 200)

	syncSource := func(d *journeySource, expected int) {
		t.Helper()
		in := channelCommand{Action: "sync", Kind: d.kind}
		res := decoded[struct{ Added, Skipped int }](t, admin.call("channels", in, 200))
		if res.Added != expected || res.Skipped != 0 {
			t.Fatalf("%s sync: expected %d new, got %+v", d.kind, expected, res)
		}
	}
	drivers := []*journeySource{email, wecom}
	for _, d := range drivers {
		in := channelCommand{Action: "sync", Kind: d.kind}
		seller.call("channels", in, 403)
		other.call("channels", in, 400)
		syncSource(d, 1)
		syncSource(d, 0)
	}

	type overview struct {
		Pending  []channelItem
		Channels []struct {
			Configured bool
			Account    string
			Waiting    int
		}
	}
	for _, a := range []testAPI{seller, other} {
		view := decoded[overview](t, a.call("channels", nil, 200))
		if len(view.Pending) != 0 || len(a.state().Messages) != 0 {
			t.Fatal("unassigned messages leaked")
		}
		for _, c := range view.Channels {
			if c.Configured || c.Account != "" || c.Waiting != 0 {
				t.Fatal("bound account leaked")
			}
		}
	}
	pending := decoded[overview](t, admin.call("channels", nil, 200)).Pending
	if len(pending) != 2 {
		t.Fatalf("expected one pending item per source, got %d", len(pending))
	}

	for _, d := range drivers {
		n := slices.IndexFunc(pending, func(p channelItem) bool { return p.Kind == d.kind })
		if n < 0 || pending[n].Text != journeyText || pending[n].Sender != d.sender {
			t.Fatalf("%s pending item mismatch", d.kind)
		}
		admin.call("customers", domain.Customer{Name: "客户-" + d.kind}, 200)
		customer := admin.state().Customers[0].ID
		assign := channelCommand{Action: "assign", ID: pending[n].ID, CustomerID: customer, Text: pending[n].Text}
		admin.call("channels", assign, 400)
		assign.Confirmed = true
		seller.call("channels", assign, 403)
		other.call("channels", assign, 409)
		id := decoded[struct{ MessageID string }](t, admin.call("channels", assign, 200)).MessageID
		admin.call("channels", assign, 409)
		message := func() inboxMessage {
			t.Helper()
			w := seller.state()
			m := w.inboxByID(id)
			if m == nil || !m.Connected || m.CustomerID != customer || m.Sender != d.sender || m.Channel != d.kind ||
				m.ExternalID != journeyExternal || m.Text != journeyText || m.Subject != d.subject {
				t.Fatalf("%s message binding lost", d.kind)
			}
			return *m
		}

		m := message()
		ask := map[string]any{"messageId": m.ID, "messageRevision": m.Revision, "message": m.Text, "customerId": m.CustomerID}
		res := decoded[domain.Result](t, seller.call("analyze", ask, 200))
		q := res.Draft
		if res.Engine != "local" || res.MessageID != id || q.CustomerID != customer || len(q.Items) != 1 || q.Total != 52000 || !strings.Contains(res.Reply, "520") {
			t.Fatalf("%s wrong inquiry result: %+v", d.kind, res)
		}
		if line := q.Items[0]; line.SKU != "BX-02" || line.Qty != 100 || line.Price != 520 {
			t.Fatalf("wrong line: %+v", line)
		}
		saved := decoded[domain.Quote](t, seller.call("quotes", Change{Action: "save", Quote: q, SourceTraceID: res.TraceID}, 200))
		linked := message()
		if saved.ID == "" || saved.Total != 52000 || linked.QuoteID != saved.ID || linked.Version != saved.Version || linked.AnalysisID != res.TraceID {
			t.Fatal("saved quote lost its message or analysis")
		}

		draft := decoded[inboxMessage](t, seller.call("messages", messageCommand{Action: "draft_reply", ID: id, Revision: linked.Revision, Reply: res.Reply}, 200))
		send := channelCommand{Action: "deliver", ID: id, Revision: draft.Revision, Text: res.Reply}
		admin.call("channels", send, 400)
		send.Confirmed = true
		seller.call("channels", send, 403)
		other.call("channels", send, 409)
		edited := send
		edited.Text += "!"
		admin.call("channels", edited, 400)
		old := send
		old.Revision = linked.Revision
		admin.call("channels", old, 409)
		if len(d.sends) != 0 {
			t.Fatalf("%s sent before confirmation", d.kind)
		}

		admin.call("channels", send, 200)
		admin.call("channels", send, 409)
		syncSource(d, 0)
		final := message()
		if final.Delivery != "accepted" || final.Status != "replied" || final.RepliedAt == "" || final.SendID == "" || final.Reply != res.Reply {
			t.Fatalf("%s missing submission receipt", d.kind)
		}
		if !slices.Equal(d.cursors, []string{"", d.kind + "-cursor", d.kind + "-cursor"}) {
			t.Fatalf("%s wrong cursor sequence: %v", d.kind, d.cursors)
		}
		if !slices.Equal(d.sends, []journeySubmission{{d.sender, d.subject, res.Reply, final.SendID}}) {
			t.Fatalf("%s wrong or duplicate submission: %+v", d.kind, d.sends)
		}
		other.call("traces/"+final.TraceID, nil, 404)
		checkJourneyTrace(t, admin, seller, final, draft.TraceID, linked.TraceID, m.TraceID)
	}
	if len(decoded[overview](t, admin.call("channels", nil, 200)).Pending) != 0 || len(admin.state().Messages) != 2 || len(other.state().Messages) != 0 {
		t.Fatal("replayed or cross-team messages")
	}
}

func checkJourneyTrace(t *testing.T, admin, seller testAPI, m inboxMessage, draftID, saveID, assignID string) {
	t.Helper()
	traceID := m.TraceID
	for _, step := range []struct{ id, op, action, actor, span string }{
		{m.TraceID, "channel", "deliver", admin.userID, "send_" + m.Channel},
		{draftID, "message", "draft_reply", seller.userID, ""},
		{saveID, "quote", "save", seller.userID, ""},
		{m.AnalysisID, "analyze", "", seller.userID, ""},
		{assignID, "channel", "assign", admin.userID, ""},
		{"", "channel", "sync", admin.userID, "pull_" + m.Channel},
	} {
		if !traceKeyRE.MatchString(traceID) || (step.id != "" && step.id != traceID) {
			t.Fatalf("%s broken parent link to %s %s", m.Channel, step.op, step.action)
		}
		raw := admin.call("traces/"+traceID, nil, 200)
		r := decoded[RunRecord](t, raw)
		if r.ID != traceID || !r.Committed || r.Status != "success" || r.Operation != step.op || r.Action != step.action || r.ActorID != step.actor {
			t.Fatalf("%s unexpected trace %s %s: %+v", m.Channel, step.op, step.action, r)
		}
		if step.action != "sync" && (r.CustomerID != m.CustomerID || r.MessageID != m.ID) {
			t.Fatalf("unbound trace %s", r.ID)
		}
		if (step.action == "save" || step.action == "draft_reply" || step.action == "deliver") && r.QuoteID != m.QuoteID {
			t.Fatalf("missing quote link on trace %s", r.ID)
		}
		if step.op == "analyze" && (r.ModelCalls != 0 || r.Engine != "local" || r.TotalFen != 52000) {
			t.Fatal("local quote evidence missing")
		}
		if step.span != "" {
			found := false
			for _, s := range r.Spans {
				if s.Kind == "channel" && s.Name == step.span && s.Status == "success" {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing channel span %s", step.span)
			}
		}
		for _, secret := range []string{m.Sender, m.Text, m.Reply, m.Subject, m.ExternalID, m.SendID, "private-account-", "private-key-", m.Channel + "-cursor"} {
			if secret != "" && strings.Contains(string(raw), secret) {
				t.Fatalf("%s trace contains private data", r.ID)
			}
		}
		traceID = r.ParentTraceID
	}
}
