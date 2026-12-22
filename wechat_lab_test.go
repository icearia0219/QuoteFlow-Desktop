package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func TestWechatLabJourney(t *testing.T) {
	// Keep the default model enabled but give it an intentionally unparseable
	// URL. A regression must fail the trace check before any network I/O.
	t.Setenv("QUOTEFLOW_API_KEY", "synthetic-lab-key")
	t.Setenv("QUOTEFLOW_MODEL", "synthetic-lab-model")
	t.Setenv("QUOTEFLOW_BASE_URL", "https://[")
	path := filepath.Join(t.TempDir(), "demo.json")
	blocked := channelSource{
		Kind: "wecom", Key: "test",
		Fetch: func(context.Context, string) ([]channelItem, string, int, error) {
			t.Fatal("lab polled provider")
			return nil, "", 0, nil
		},
		Send: func(context.Context, string, string, string, string) error {
			t.Fatal("lab submitted to provider")
			return nil
		},
	}
	open := func() testAPI {
		t.Helper()
		s, err := openStore(path, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return demoAPI(t, appRoutes(s, channelSet{Team: "demo", Sources: []channelSource{blocked}}, nil))
	}
	a := open()
	in := wechatLabCommand{Action: "wechat_receive", CustomerID: "c01", Sender: "模拟客户甲", Text: "要一百个小号礼品盒白色的多少钱", ExternalID: "demo-request-1"}
	m := decoded[inboxMessage](t, a.call("wechat-lab", in, 200))
	if m.ID == "" || m.Connected || m.CustomerID != in.CustomerID || m.Channel != "wechat_lab" || m.Sender != in.Sender || m.Text != in.Text || m.Status != "open" || m.SentAt == "" || m.Revision != 1 {
		t.Fatalf("wrong simulated message: %+v", m)
	}
	a.call("wechat-lab", in, 409)
	a.call("channels", channelCommand{Action: "deliver", ID: m.ID, Revision: m.Revision, Confirmed: true}, 403)
	a.call("wechat-lab", wechatLabCommand{Action: "wechat_reply", ID: m.ID, Revision: m.Revision, Reply: "未保存草稿", Confirmed: true}, 400)
	ask := map[string]any{"message": m.Text, "messageId": m.ID, "messageRevision": m.Revision, "customerId": m.CustomerID}
	res := decoded[domain.Result](t, a.call("analyze", ask, 200))
	if res.MessageID != m.ID || res.Engine != "local" || res.Draft.Total != 52000 || !strings.Contains(res.Reply, "520") {
		t.Fatal("lab inquiry or reply lost")
	}
	q := decoded[domain.Quote](t, a.call("quotes", Change{Action: "save", Quote: res.Draft, SourceTraceID: res.TraceID}, 200))
	linked := a.state().Messages[0]
	draft := decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "draft_reply", ID: m.ID, Revision: linked.Revision, Reply: res.Reply}, 200))
	if draft.Delivery != "" || draft.RepliedAt != "" || draft.Status != "open" || q.ID == "" || draft.QuoteID != q.ID {
		t.Fatal("draft became a receipt or lost quote")
	}
	a.call("messages", messageCommand{Action: "record_reply", ID: m.ID, Revision: draft.Revision, Confirmed: true, Reply: draft.Reply}, 400)
	reply := wechatLabCommand{Action: "wechat_reply", ID: m.ID, Revision: draft.Revision, Reply: draft.Reply}
	a.call("wechat-lab", reply, 400)
	reply.Confirmed = true
	staleDraft := reply
	staleDraft.Revision--
	a.call("wechat-lab", staleDraft, 409)
	edited := reply
	edited.Reply += "！"
	a.call("wechat-lab", edited, 400)
	redirected := reply
	redirected.CustomerID = "c02"
	a.call("wechat-lab", redirected, 400)
	after := open()
	final := decoded[inboxMessage](t, after.call("wechat-lab", reply, 200))
	if final.Status != "replied" || final.Delivery != "simulated" || final.Connected || final.RepliedAt == "" || final.RepliedBy == "" || final.SendID != "" || final.Reply != draft.Reply {
		t.Fatal("wrong local receipt")
	}
	after.call("wechat-lab", reply, 409)
	again := open()
	again.call("wechat-lab", in, 409)
	saved := again.state().Messages
	if len(saved) != 1 || saved[0] != final {
		t.Fatal("history failed to survive restart or message duplicated")
	}

	for _, pair := range [][2]string{{res.TraceID, m.TraceID}, {linked.TraceID, res.TraceID}, {draft.TraceID, linked.TraceID}, {final.TraceID, draft.TraceID}} {
		r := readRecord(t, again, pair[0])
		if !r.Committed || r.Status != "success" || r.ModelCalls != 0 || r.ParentTraceID != pair[1] || r.MessageID != m.ID || r.CustomerID != m.CustomerID {
			t.Fatal("offline execution or parent trace lost", r.ID)
		}
	}
	for traceID, action := range map[string]string{m.TraceID: "wechat_receive", final.TraceID: "wechat_reply"} {
		raw := again.call("traces/"+traceID, nil, 200)
		r := decoded[RunRecord](t, raw)
		if r.Operation != "wechat_lab" || r.Action != action || r.ActorRole != "demo" || r.Status != "success" || !r.Committed || r.MessageID != m.ID {
			t.Fatal("missing simulation evidence", r.ID)
		}
		for _, value := range []string{m.Text, m.Sender, in.ExternalID, m.ExternalID, final.Reply} {
			if strings.Contains(string(raw), value) {
				t.Fatal("private content in trace")
			}
		}
		for _, span := range r.Spans {
			if span.Kind == "channel" || span.Kind == "model" {
				t.Fatal("external call inside simulation")
			}
		}
	}
	next := decoded[inboxMessage](t, again.call("wechat-lab", wechatLabCommand{Action: "wechat_receive", CustomerID: m.CustomerID, Text: "那就订一百个吧"}, 200))
	if next.Sender == "" || next.ID == m.ID || readRecord(t, again, next.TraceID).ParentTraceID != final.TraceID {
		t.Fatal("follow-up conversation lost")
	}
	separate := decoded[inboxMessage](t, again.call("wechat-lab", wechatLabCommand{Action: "wechat_receive", CustomerID: "c02", Text: "另一位客户"}, 200))
	if readRecord(t, again, separate.TraceID).ParentTraceID != "" {
		t.Fatal("cross-customer conversation link")
	}
}

func TestWechatLabBoundaries(t *testing.T) {
	a := localAPI(t)
	for _, in := range []any{
		wechatLabCommand{Action: "wechat_receive", CustomerID: "missing", Text: "hello"},
		wechatLabCommand{Action: "wechat_receive", CustomerID: "c01", Text: "  "},
		wechatLabCommand{Action: "wechat_receive", CustomerID: "c01", Text: strings.Repeat("字", 3001)},
		wechatLabCommand{Action: "wechat_receive", CustomerID: "c01", Text: "test\x00bad"},
		map[string]any{"action": "wechat_receive", "customerId": "c01", "text": "test", "connected": true},
	} {
		a.call("wechat-lab", in, 400)
	}
	in := messageCommand{Action: "capture", Channel: "wechat_lab", CustomerID: "c01", Text: "手工录入"}
	a.call("messages", in, 400)
	in.Channel = "wechat"
	manual := decoded[inboxMessage](t, a.call("messages", in, 200))
	a.call("wechat-lab", wechatLabCommand{Action: "wechat_reply", ID: manual.ID, Revision: manual.Revision, Reply: "test", Confirmed: true}, 409)
	if len(a.state().Messages) != 1 {
		t.Fatal("invalid requests created lab messages")
	}

	f := teamTestServer(t)
	admin := f.createTeamUser("owner", nil, "")
	sales := f.createTeamUser("seller", &admin, "sales")
	for _, user := range []testAPI{admin, sales} {
		user.call("wechat-lab", wechatLabCommand{Action: "wechat_receive", CustomerID: "c01", Text: "test"}, 403)
		user.call("wechat-lab", wechatLabCommand{Action: "wechat_reply", ID: "demo", Reply: "test", Confirmed: true}, 403)
		if len(user.state().Messages) != 0 {
			t.Fatal("real workspace contaminated")
		}
	}
}
