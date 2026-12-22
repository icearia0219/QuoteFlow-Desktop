package main

import (
	"context"
	"errors"
	"quoteflow/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestChannelDeliveryGuard(t *testing.T) {
	f := teamTestServer(t)
	unknown := errors.New("outcome unknown")
	calls := 0
	d := channelSource{Kind: "email", Key: "account-a", Name: "测试", Unknown: unknown}
	d.Fetch = func(_ context.Context, cur string) ([]channelItem, string, int, error) {
		return []channelItem{{External: "mail-key", Sender: "test@example.org", Text: "保密来信"}}, "next", 1, nil
	}
	d.Send = func(_ context.Context, to, subject, body, stamp string) error {
		if to != "test@example.org" || body != "受保护草稿" || stamp == "" {
			t.Fatal("wrong body or recipient")
		}
		calls++
		if calls == 1 {
			return unknown
		}
		return nil
	}
	set := channelSet{Team: "legacy", Sources: []channelSource{d}}
	f.handler = appRoutes(f.store, set, nil)
	a := f.createTeamUser("owner", nil, "")
	a.call("customers", domain.Customer{Name: "木禾生活"}, 200)
	cust := a.state().Customers[0].ID
	sync := channelCommand{Action: "sync", Kind: "email"}
	a.call("channels", sync, 200)
	again := decoded[map[string]int](t, a.call("channels", sync, 200))
	if again["added"] != 0 || again["skipped"] != 1 {
		t.Fatal(again)
	}
	queue := decoded[struct{ Pending []channelItem }](t, a.call("channels", nil, 200)).Pending
	if len(queue) != 1 || strings.Contains(string(a.call("state", nil, 200)), "保密来信") {
		t.Fatal("pending leak")
	}
	in := channelCommand{Action: "assign", ID: queue[0].ID, CustomerID: cust, Text: "保密来信"}
	a.call("channels", in, 400)
	in.Confirmed = true
	a.call("channels", in, 200)
	a.call("channels", in, 409)
	m := a.state().Messages[0]
	draft := messageCommand{Action: "draft_reply", ID: m.ID, Revision: m.Revision, Reply: "受保护草稿"}
	a.call("messages", draft, 200)
	cmd := channelCommand{ID: m.ID, Action: "deliver", Text: draft.Reply, Revision: 2}
	a.call("channels", cmd, 400)
	cmd.Confirmed = true
	cmd.Text = "替换内容"
	a.call("channels", cmd, 400)
	cmd.Text = draft.Reply
	set.Sources[0].Key = "switched"
	a.call("channels", cmd, 400)
	set.Sources[0].Key = "account-a"
	a.call("channels", cmd, 400)
	m = a.state().Messages[0]
	if m.Delivery != "unknown" || m.Status != "open" || calls != 1 {
		t.Fatal("unexpected status")
	}
	cmd.Revision = m.Revision
	a.call("channels", cmd, 409)
	draft.Revision = m.Revision
	a.call("messages", draft, 400)
	cmd.Action = "resolve"
	a.call("channels", cmd, 200)
	cmd.Action = "deliver"
	cmd.Revision = a.state().Messages[0].Revision
	a.call("channels", cmd, 200)
	a.call("channels", cmd, 409)
	m = a.state().Messages[0]
	if m.Delivery != "accepted" || calls != 2 || m.Status != "replied" {
		t.Fatal("duplicate delivery")
	}
	raw := string(a.call("traces?query="+m.ID, nil, 200))
	for _, s := range []string{"test@example.org", "受保护草稿", "保密来信", "mail-key"} {
		if strings.Contains(raw, s) {
			t.Fatal("PII in trace")
		}
	}
}

func TestChannelInterruptedIntent(t *testing.T) {
	f := teamTestServer(t)
	a := f.createTeamUser("owner", nil, "")
	err := f.store.update(func(w *Workspace) error {
		w.Messages = []inboxMessage{{ID: "msg", Revision: 1, Connected: true, Status: "open", Delivery: "sending", UpdatedAt: now().Format(time.RFC3339)}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := channelCommand{Action: "resolve", ID: "msg", Revision: 1, Received: true, Confirmed: true}
	a.call("channels", cmd, 400)
	if err := f.store.update(func(w *Workspace) error {
		w.Messages[0].UpdatedAt = now().Add(-3 * time.Minute).Format(time.RFC3339)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.call("channels", cmd, 200)
	if a.state().Messages[0].Delivery != "verified" {
		t.Fatal("missing manual reconciliation")
	}
}
