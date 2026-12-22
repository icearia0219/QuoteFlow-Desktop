package main

import (
	"strings"
	"testing"
)

func TestPreferenceManualEvidenceIsSeparateFromScope(t *testing.T) {
	f := deskTest(t)
	m := f.ask("小号白色礼盒100个多少钱")
	f.work()
	f.call("preferences", preferenceCommand{Action: "create", Label: prefTotal, CustomerID: "c01"}, 200)
	v := preferenceItems(t, f.testAPI, "c01")[0]
	if v.Origin != nil || v.Source != "" || v.MessageID != "" || v.Scope != accountScope {
		t.Fatal("manual preference claimed a conversation")
	}
	before := f.board()
	link := preferenceCommand{Action: "link_source", ID: v.ID, CustomerID: "c01", Revision: v.Revision, SourceID: m.ID, SourceRevision: m.Revision}
	f.call("preferences", link, 409)
	link.Confirm = true
	wrong := link
	wrong.SourceRevision++
	f.call("preferences", wrong, 409)
	other := decoded[inboxMessage](t, f.call("messages", messageCommand{Action: "capture", CustomerID: "c02", Channel: "phone", Text: "不属于这个客户的来信"}, 200))
	wrong.SourceID, wrong.SourceRevision = other.ID, other.Revision
	f.call("preferences", wrong, 409)
	f.call("preferences", link, 200)
	f.call("preferences", link, 409)
	v = preferenceItems(t, f.testAPI, "c01")[0]
	if v.MessageID != "" || v.LinkID != m.ID || v.Source != m.Text || v.Origin == nil || v.Origin.Room != f.ID || v.Origin.ID != m.ID || v.LinkedBy == "" || v.LinkRevision != 1 || v.Scope != accountScope || f.board().Basis != before.Basis {
		t.Fatalf("wrong origin or changed agent behavior %+v", v)
	}
	data := string(f.call("traces?query="+m.ID, nil, 200))
	if !strings.Contains(data, "link_source") || strings.Contains(data, m.Text) {
		t.Fatal("trace must contain the link event, never the customer's words")
	}
	f.call("messages", messageCommand{ID: m.ID, Action: "archive_message", Revision: m.Revision}, 200)
	archived := preferenceItems(t, f.testAPI, "c01")[0]
	if archived.Origin != nil || archived.Source != "" || archived.Scope != accountScope {
		t.Fatal("archived text visible")
	}
	unlink := preferenceCommand{Action: "unlink_source", ID: v.ID, CustomerID: "c01", Revision: v.Revision, SourceID: m.ID, Confirm: true}
	f.call("preferences", unlink, 409)
	unlink.LinkRevision = v.LinkRevision
	f.call("preferences", unlink, 200)
	f.call("preferences", link, 409)
	cleared := preferenceItems(t, f.testAPI, "c01")[0]
	if cleared.Origin != nil || cleared.LinkID != "" || cleared.LinkedBy != "" || cleared.Status != "confirmed" || cleared.Scope != accountScope {
		t.Fatalf("unlink changed preference: %+v", cleared)
	}
}

func TestPreferenceOriginCannotBeReassigned(t *testing.T) {
	f := deskTest(t)
	m := f.ask("以后先说总价，再说单价。")
	v := preferenceItems(t, f.testAPI, "c01")[0]
	if v.Origin == nil || v.Origin.ID != m.ID || v.Origin.Room != f.ID || v.Source != m.Text || v.Status != "pending" {
		t.Fatalf("missing candidate source: %+v", v)
	}
	decidePreference(f.testAPI, v, "confirm", 200)
	other := f.ask("另外想问下纸袋价格")
	v = preferenceItems(t, f.testAPI, "c01")[0]
	f.call("preferences", preferenceCommand{Action: "link_source", ID: v.ID, CustomerID: "c01", Revision: v.Revision, SourceID: other.ID, SourceRevision: other.Revision, Confirm: true}, 409)
	f.call("chats", chatCommand{Action: "chat_close", ID: f.ID, Confirm: true}, 200)
	v = preferenceItems(t, f.testAPI, "c01")[0]
	if v.Origin == nil || v.Origin.ID != m.ID || v.Origin.Room != f.ID || v.Status != "confirmed" || v.Source != m.Text || v.MessageID != m.ID {
		t.Fatalf("closed conversation lost its evidence: %+v", v)
	}
}

func TestPreferenceOriginForOfflineIntake(t *testing.T) {
	a := localAPI(t)
	m := decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "capture", CustomerID: "c01", Channel: "wechat", Sender: "林晓", Text: "以后报价先说总价，再说单价。"}, 200))
	v := preferenceItems(t, a, "c01")[0]
	if v.Origin == nil || v.Origin.Room != "" || v.Origin.Channel != "wechat" || v.Origin.ID != m.ID {
		t.Fatalf("manual record must open the source message: %+v", v)
	}
}
