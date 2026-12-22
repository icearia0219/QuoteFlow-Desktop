package main

import (
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func TestMessageTeamHeadAndTrace(t *testing.T) {
	f := teamTestServer(t)
	admin := f.createTeamUser("owner", nil, "")
	sales := f.createTeamUser("seller", &admin, "sales")
	stranger := f.createTeamUser("stranger", nil, "")
	customer := sales.teamQuote("木禾生活").CustomerID
	in := messageCommand{Action: "capture", CustomerID: customer, Channel: "wechat", Text: "要一百个小号礼品盒白色的多少钱", Sender: "sender-private", ExternalID: "private-source-1"}
	m := decoded[inboxMessage](t, sales.call("messages", in, 200))
	sales.call("messages", in, 409)
	if len(stranger.state().Messages) > 0 || len(admin.state().Messages) != 1 {
		t.Fatal("workspace isolation")
	}
	stranger.call("messages", messageCommand{Action: "archive_message", ID: m.ID, Revision: 1}, 409)
	ask := map[string]any{"messageId": m.ID, "messageRevision": 1, "message": in.Text, "customerId": customer}
	r1 := decoded[domain.Result](t, sales.call("analyze", ask, 200))
	if r1.MessageID != m.ID || r1.Draft.Total != 52000 {
		t.Fatal("inbox lost")
	}
	admin.call("analyze", ask, 409)
	ask["messageRevision"] = 2
	r2 := decoded[domain.Result](t, admin.call("analyze", ask, 200))
	sales.call("quotes", Change{Action: "save", Quote: r1.Draft, SourceTraceID: r1.TraceID}, 409)
	saved := decoded[domain.Quote](t, admin.call("quotes", Change{Action: "save", Quote: r2.Draft, SourceTraceID: r2.TraceID}, 200))
	now := sales.state().Messages[0]
	if now.QuoteID != saved.ID || now.Version != 1 || now.Revision != 4 {
		t.Fatalf("missing link: %+v", now)
	}
	ask["messageRevision"] = 4
	sales.call("analyze", ask, 409)
	raw := admin.call("traces?query="+m.ID, nil, 200)
	if decoded[journalPage](t, raw).Total < 4 || strings.Contains(string(raw), in.Sender) || strings.Contains(string(raw), in.Text) || strings.Contains(string(raw), in.ExternalID) {
		t.Fatal("journal link or redaction")
	}
	if decoded[journalPage](t, stranger.call("traces?query="+m.ID, nil, 200)).Total != 0 {
		t.Fatal("cross team trace")
	}
}

func TestMessageReplyAndDedup(t *testing.T) {
	a := localAPI(t)
	in := messageCommand{Action: "capture", Text: "客户  来电", Channel: "phone", CustomerID: "c01"}
	m := decoded[inboxMessage](t, a.call("messages", in, 200))
	in.Text = "客户 来电"
	a.call("messages", in, 409)
	in.ExternalID = "second"
	a.call("messages", in, 200)
	a.call("messages", map[string]string{"action": "capture", "createdBy": "fake"}, 400)
	in = messageCommand{Action: "draft_reply", ID: m.ID, Revision: 1, Reply: "已收到，我核对后回复您。"}
	a.call("messages", in, 200)
	a.call("messages", in, 409)
	in.Revision = 2
	in.Action = "record_reply"
	a.call("messages", in, 400)
	in.Confirmed = true
	after := decoded[inboxMessage](t, a.call("messages", in, 200))
	if after.Status != "replied" || after.RepliedAt == "" || after.RepliedBy == "" || after.Reply != in.Reply {
		t.Fatal("receipt missing")
	}
	in.Revision = 3
	a.call("messages", in, 409)
	if len(a.state().Messages) != 2 {
		t.Fatal("duplicate captured")
	}
}
func TestMessageBindingAcrossTurnsAndArchive(t *testing.T) {
	a := localAPI(t)
	m := decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "capture", CustomerID: "c01", Channel: "other", Text: "200个白色礼品盒多少钱"}, 200))
	ask := map[string]any{"messageId": m.ID, "messageRevision": 1, "message": "替换过的消息", "customerId": "c01"}
	a.call("analyze", ask, 409)
	ask["message"] = m.Text
	ask["customerId"] = "c02"
	a.call("analyze", ask, 409)
	ask["customerId"] = "c01"
	r1 := decoded[domain.Result](t, a.call("analyze", ask, 200))
	r2 := decoded[domain.Result](t, a.call("analyze", map[string]any{"sourceTraceId": r1.TraceID, "current": r1.Draft, "message": "小号", "customerId": "c01"}, 200))
	if r2.MessageID != m.ID || r2.Draft.Total != 90000 {
		t.Fatalf("lost association: %+v", r2)
	}
	a.call("messages", messageCommand{Action: "archive_message", ID: m.ID, Revision: 3}, 200)
	a.call("inquiries/"+r2.TraceID, nil, 409)
	a.call("messages", messageCommand{Action: "reopen_message", ID: m.ID, Revision: 4}, 200)
	a.call("quotes", Change{Action: "save", Quote: r2.Draft, SourceTraceID: r2.TraceID}, 409)
}
