package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func preferenceItems(t *testing.T, a testAPI, customer string) []preferenceView {
	t.Helper()
	return decoded[struct {
		Items []preferenceView `json:"items"`
	}](t, a.call("preferences?customerId="+customer, nil, 200)).Items
}

func decidePreference(a testAPI, item preferenceView, action string, status int) {
	a.t.Helper()
	a.call("preferences", preferenceCommand{Action: action, ID: item.ID, CustomerID: item.CustomerID, Revision: item.Revision}, status)
}

func TestPreferenceExplicitConsentAndRevocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.json")
	open := func() testAPI {
		s, e := openStore(path, "", true)
		if e != nil {
			t.Fatal(e)
		}
		return demoAPI(t, routes(s))
	}
	a := open()
	capture := func(s string) inboxMessage {
		return decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "capture", CustomerID: "c01", Channel: "wechat", Text: s, Sender: "林晓"}, 200))
	}
	ask := func(m inboxMessage) domain.Result {
		return decoded[domain.Result](t, a.call("analyze", map[string]any{"message": m.Text, "messageId": m.ID, "customerId": m.CustomerID, "messageRevision": m.Revision}, 200))
	}
	m := capture("以后报价先说总价，再说单价。")
	before := a.state().Revision
	items := preferenceItems(t, a, "c01")
	if len(items) != 1 || items[0].Status != "pending" || items[0].Source != m.Text || items[0].Label != prefTotal || a.state().Revision != before {
		t.Fatal(items)
	}
	if got := ask(capture("100个小号白色礼品盒多少钱")).Reply; !strings.Contains(got, "单价 5.20 元，合计 520 元") {
		t.Fatal(got)
	}
	decidePreference(a, items[0], "confirm", 200)
	decidePreference(a, items[0], "confirm", 409)
	a = open()
	confirmed := preferenceItems(t, a, "c01")
	if len(confirmed) != 1 || confirmed[0].Status != "confirmed" || confirmed[0].UpdatedBy == "" || len(preferenceItems(t, a, "c02")) != 0 {
		t.Fatal(confirmed)
	}
	if got := ask(capture("200个小号白色礼品盒多少钱")).Reply; !strings.Contains(got, "合计 900 元，单价 4.50 元") {
		t.Fatal(got)
	}
	if got := ask(capture("100个小号白色礼品盒，这次先写单价")).Reply; !strings.Contains(got, "单价 5.20 元，合计 520 元") {
		t.Fatal(got)
	}
	if got := decoded[domain.Result](t, a.call("analyze", map[string]string{"customerId": "c01", "message": "要100个小号白色礼品盒"}, 200)).Reply; !strings.Contains(got, "单价 5.20 元，合计 520 元") {
		t.Fatalf("channel rule leaked into unrelated inquiry: %s", got)
	}
	decidePreference(a, confirmed[0], "forget", 200)
	if got := preferenceItems(t, a, "c01"); len(got) != 0 {
		t.Fatal("forgotten candidate returned", got)
	}
	if bytes := string(a.call("traces?query="+m.ID, nil, 200)); strings.Contains(bytes, m.Text) || strings.Contains(bytes, "林晓") || !strings.Contains(bytes, "customer_preference") {
		t.Fatal("memory audit missing or unredacted")
	}
}

func TestPreferenceDecisionConflictAndIdentity(t *testing.T) {
	a := localAPI(t)
	add := func(text string) preferenceView {
		a.call("messages", messageCommand{Action: "capture", CustomerID: "c01", Channel: "wechat", Sender: "林晓", Text: text}, 200)
		for _, v := range preferenceItems(t, a, "c01") {
			if v.Source == text {
				return v
			}
		}
		t.Fatalf("missing candidate for %s", text)
		return preferenceView{}
	}
	decidePreference(a, add("以后报价先写总价"), "confirm", 200)
	repl := add("今后请先列单价")
	if repl.Conflict != prefTotal {
		t.Fatalf("conflict not visible %+v", repl)
	}
	decidePreference(a, repl, "confirm", 409)
	decidePreference(a, repl, "replace", 200)
	if rows := preferenceItems(t, a, "c01"); len(rows) != 1 || rows[0].Label != prefUnit {
		t.Fatal(rows)
	}
	decidePreference(a, add("工作日14点后再打电话"), "ignore", 200)
	once := add("以后请备注交期")
	decidePreference(a, once, "once", 200)
	rows := preferenceItems(t, a, "c01")
	if len(rows) != 2 || !slices.ContainsFunc(rows, func(p preferenceView) bool { return p.Status == "temporary" && p.Label == prefDelivery }) {
		t.Fatal(rows)
	}
	a.call("messages", messageCommand{Action: "archive_message", ID: once.MessageID, Revision: once.Revision}, 200)
	if rows := preferenceItems(t, a, "c01"); len(rows) != 1 {
		t.Fatal(rows)
	}
	old := add("以后都请下午打电话")
	c := a.state().Customers[0]
	c.Contact = "王伟"
	a.call("customers", c, 200)
	decidePreference(a, old, "confirm", 409)
	if got := preferenceItems(t, a, "c01"); len(got) != 0 {
		t.Fatal("preferences reappeared after identity change", got)
	}
}

func TestPreferenceCompanyScopePermissions(t *testing.T) {
	f := teamTestServer(t)
	admin := f.createTeamUser("owner", nil, "")
	viewer := f.createTeamUser("review", &admin, "reviewer")
	sales := f.createTeamUser("member", &admin, "sales")
	other := f.createTeamUser("other", nil, "")
	cust := sales.teamQuote("客户").CustomerID
	req := preferenceCommand{Action: "create", CustomerID: cust, Label: prefTotal}
	viewer.call("preferences", req, 403)
	other.call("preferences", req, 409)
	sales.call("preferences", req, 200)
	admin.call("preferences", req, 400)
	req.Label = "每次都要八折并直接发货"
	admin.call("preferences", req, 400)
	res := decoded[domain.Result](t, sales.call("analyze", map[string]string{"customerId": cust, "message": "要100个小号白色礼品盒"}, 200))
	if !strings.Contains(res.Reply, "合计 520 元，单价 5.20 元") || res.Draft.Total != 52000 {
		t.Fatal(res)
	}
	v := preferenceItems(t, admin, cust)[0]
	decidePreference(admin, v, "forget", 200)
	sales.call("inquiries/"+res.TraceID, nil, 409)
}

func TestPreferenceExtractionAndSharedMailbox(t *testing.T) {
	for _, text := range []string{"本周先别催，下周三我联系你", "这次先报总价", "以后给我打八折", "以后不用备注交期", "以后不要先说总价", "转人工", "我以前用过先报总价"} {
		if labels := suggestedLabels(text, true); len(labels) != 0 {
			t.Errorf("%s inferred %v", text, labels)
		}
	}
	for text, label := range map[string]string{"以后请备注交期": prefDelivery, "以后先写单价": prefUnit, "以后给我报价时，先写一共多少钱，再写单价": prefTotal, "工作日 14 点后再打电话": prefWeekday, "以后请下午打电话": prefPM} {
		if labels := suggestedLabels(text, true); !slices.Equal(labels, []string{label}) {
			t.Errorf("%s inferred %v", text, labels)
		}
	}
	w := seed(true)
	w.Customers[0].Email = "contact@example.com"
	m := inboxMessage{ID: "hello", CustomerID: "c01", Sender: "CONTACT@example.com", Channel: "email", Text: "以后先报总价", Status: "open", Revision: 1}
	w.Messages = []inboxMessage{m}
	if len(w.listPreferences(w.Customers[0])) != 1 {
		t.Fatal("expected unique mailbox")
	}
	w.Customers[1].Contacts = []domain.CustomerContact{{Name: "财务", Email: "contact@example.com"}}
	if len(w.listPreferences(w.Customers[0])) != 0 {
		t.Fatal("shared mailbox inherited private preference")
	}
	w.Customers[0].Email = ""
	w.Customers[0].Contacts = []domain.CustomerContact{{Name: "财务", Role: "公司共用", Email: "contact@example.com"}}
	w.Customers[1].Contacts = nil
	if len(w.listPreferences(w.Customers[0])) != 0 {
		t.Fatal("shared address marked as personal")
	}
}

func TestPreferencePreservesBusinessFacts(t *testing.T) {
	a := localAPI(t)
	ask := func(text string) domain.Result {
		return decoded[domain.Result](t, a.call("analyze", map[string]string{"message": text, "customerId": "c01"}, 200))
	}
	a.call("preferences", preferenceCommand{Action: "create", CustomerID: "c01", Label: prefTotal}, 200)
	a.call("preferences", preferenceCommand{Action: "create", CustomerID: "c01", Label: prefDelivery}, 200)
	s := ask("500个牛皮纸袋，200个大号白色礼品盒")
	if s.Draft.Total != 244000 || !strings.Contains(s.Reply, "您好，合计 2440 元。") || !strings.Contains(s.Reply, "每个 7.20 元") || !strings.Contains(s.Reply, "交期我再帮您核实一下") {
		t.Fatal(s)
	}
	if got := ask("100个小号白色礼品盒，请加上运费").Reply; !strings.Contains(got, "商品小计") || !strings.Contains(got, "运费") || strings.Contains(got, "合计 520 元") {
		t.Fatal(got)
	}
	if got := ask("100个小号白色礼品盒，这次不用备注交期").Reply; strings.Contains(got, "交期我再帮您核实一下") {
		t.Fatal(got)
	}
	if got := ask("100个白色礼品盒").Reply; strings.Contains(got, "合计") || strings.Contains(got, "单价") {
		t.Fatal(got)
	}
	if got := ask("100个小号白色礼品盒，按昨天的报价").Reply; strings.Contains(got, "合计 520 元") {
		t.Fatal(got)
	}
}

func TestPreferenceWebConversationScope(t *testing.T) {
	w := seed(true)
	customer := w.Customers[0]
	w.chats.Rooms = []chatRoom{{ID: "first", CustomerID: customer.ID}, {ID: "second", CustomerID: customer.ID}}
	m := inboxMessage{ID: "source", CustomerID: customer.ID, Channel: "web", RoomID: "first", Text: "以后请先报总价", Status: "open", Revision: 1}
	w.Messages = []inboxMessage{m}
	items := w.listPreferences(customer)
	if len(items) != 1 || !items[0].CanOnce {
		t.Fatal(items)
	}
	first := w.preferenceScope(customer, &m)
	m.RoomID = "second"
	if first == "" || first == w.preferenceScope(customer, &m) {
		t.Fatal("different web invitations cannot share a preference")
	}
	w.chats.Rooms[0].Closed = true
	if items = w.listPreferences(customer); len(items) != 0 {
		t.Fatal("closed room should not generate new proposals", items)
	}
	m.Channel = "wechat"
	if w.preferenceScope(customer, &m) != "" {
		t.Fatal("unidentified sender cannot establish a long-term preference")
	}
}

func TestPreferenceOrderForAlternatives(t *testing.T) {
	a := localAPI(t)
	a.call("preferences", preferenceCommand{Action: "create", CustomerID: "c01", Label: prefUnit}, 200)
	r := decoded[domain.Result](t, a.call("analyze", map[string]string{"message": "牛皮纸袋 500 个，BX-02 100 个和 200 个分别多少钱？", "customerId": "c01"}, 200))
	if r.Comparison == nil || r.Reply != r.Comparison.Reply || !strings.Contains(r.Reply, "每个 5.20 元，共 1520 元") || !strings.Contains(r.Reply, "每个 4.50 元，共 1900 元") {
		t.Fatal(r)
	}
}
