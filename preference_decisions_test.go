package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/domain"
)

func capturePreference(t *testing.T, a testAPI, text string) inboxMessage {
	t.Helper()
	return decoded[inboxMessage](t, a.call("messages", messageCommand{Action: "capture", Channel: "wechat", CustomerID: "c01", Sender: "林晓", Text: text}, 200))
}

func TestPreferenceDecisionScopeOverrideAndStaleProof(t *testing.T) {
	a := localAPI(t)
	global := preferenceCommand{Action: "create", CustomerID: "c01", Label: prefTotal}
	a.call("preferences", global, 200)
	m := capturePreference(t, a, "今后请先说单价，再说合计。")
	rows := preferenceItems(t, a, "c01")
	if len(rows) != 2 || rows[0].Prior == nil || rows[0].Prior.ID != rows[1].ID || rows[0].Conflict != prefTotal || rows[0].Prior.Scope != accountScope || rows[0].Prior.Origin != nil {
		t.Fatal(rows)
	}
	q := rows[0]
	decidePreference(a, q, "confirm", 409)
	decidePreference(a, q, "replace", 409)
	decidePreference(a, q, "override", 409)
	approval := preferenceCommand{ID: q.ID, Revision: q.Revision, Action: "override", Confirm: true, CustomerID: "c01", Days: 30}
	// The candidate is still the same customer message, but another browser
	// replaced the organization-wide rule with an identical looking rule.
	decidePreference(a, rows[1], "forget", 200)
	a.call("preferences", global, 200)
	a.call("preferences", approval, 409)
	q = preferenceItems(t, a, "c01")[0]
	if q.ID == approval.ID || q.MessageID != m.ID {
		t.Fatal("replacement did not invalidate the comparison")
	}
	approval.ID = q.ID
	a.call("preferences", approval, 200)
	rows = preferenceItems(t, a, "c01")
	if len(rows) != 2 || rows[0].Scope != accountScope || rows[1].Label != prefUnit || rows[1].ExpiresOn != day(29) || rows[1].ReplacedID != "" {
		t.Fatal(rows)
	}
	inquiry := "100个小号白色礼品盒多少钱？"
	out := decoded[domain.Result](t, a.call("analyze", map[string]any{"customerId": "c01", "message": inquiry}, 200))
	if !strings.Contains(out.Reply, "合计 520 元，单价 5.20 元") || out.Draft.Total != 52000 {
		t.Fatal(out.Reply)
	}
	next := capturePreference(t, a, inquiry)
	scoped := decoded[domain.Result](t, a.call("analyze", map[string]any{"customerId": "c01", "message": inquiry, "messageId": next.ID, "messageRevision": next.Revision}, 200))
	if !strings.Contains(scoped.Reply, "单价 5.20 元，合计 520 元") || scoped.Draft.Total != out.Draft.Total {
		t.Fatal(scoped.Reply)
	}
	decidePreference(a, rows[1], "forget", 200)
	if v := preferenceItems(t, a, "c01"); len(v) != 1 || v[0].Scope != accountScope {
		t.Fatal("old proposal reappeared", v)
	}
}

func TestPreferenceReplacementUndoReview(t *testing.T) {
	a := localAPI(t)
	first := capturePreference(t, a, "以后先报总价，再列单价。")
	v := preferenceItems(t, a, "c01")[0]
	cmd := preferenceCommand{ID: v.ID, CustomerID: v.CustomerID, Action: "confirm", Revision: v.Revision, Days: 1}
	a.call("preferences", cmd, 400)
	cmd.Days = 30
	a.call("preferences", cmd, 200)
	second := capturePreference(t, a, "以后先列单价，谢谢。")
	compare := preferenceItems(t, a, "c01")[0]
	if compare.Prior == nil || compare.Prior.Origin == nil || compare.Prior.Origin.ID != first.ID || compare.Prior.Source != first.Text || compare.Origin.ID != second.ID || compare.Source != second.Text {
		t.Fatalf("wrong comparison: %+v", compare)
	}
	decidePreference(a, compare, "replace", 200)
	decidePreference(a, compare, "replace", 409)
	rows := preferenceItems(t, a, "c01")
	if len(rows) != 1 || rows[0].Prior == nil || rows[0].Label != prefUnit || rows[0].Prior.MessageID != first.ID {
		t.Fatal(rows)
	}
	current := rows[0]
	restore := preferenceCommand{ID: current.ID, Revision: current.Revision, Action: "undo_replace", CustomerID: "c01", SourceID: first.ID, SourceRevision: current.Prior.Revision}
	a.call("preferences", restore, 409)
	restore.Confirm = true
	bad := restore
	bad.SourceRevision++
	a.call("preferences", bad, 409)
	bad.SourceRevision = restore.SourceRevision
	bad.SourceID = second.ID
	a.call("preferences", bad, 409)
	a.call("preferences", restore, 200)
	a.call("preferences", restore, 409)
	rows = preferenceItems(t, a, "c01")
	if len(rows) != 1 || rows[0].Label != prefTotal || rows[0].MessageID != first.ID || rows[0].ExpiresOn != day(29) || rows[0].Prior != nil {
		t.Fatal(rows)
	}
	if body := string(a.call("traces?query="+second.ID, nil, 200)); !strings.Contains(body, "undo_replace") || strings.Contains(body, second.Text) || strings.Contains(body, first.Text) {
		t.Fatal("incomplete or unredacted trace")
	}
	third := capturePreference(t, a, "往后先报单价。")
	decidePreference(a, preferenceItems(t, a, "c01")[0], "ignore", 200)
	if rows = preferenceItems(t, a, "c01"); len(rows) != 1 || rows[0].MessageID != first.ID || rows[0].MessageID == third.ID {
		t.Fatal(rows)
	}
}

func TestPreferenceOldDecisionCannotResurface(t *testing.T) {
	w := seed(true)
	c := w.Customers[0]
	user := Member{Role: "demo", ID: "local"}
	issue := func(id, text, act string) preferenceView {
		t.Helper()
		w.Messages = append([]inboxMessage{{ID: id, CustomerID: c.ID, Status: "open", Sender: "林晓", Channel: "wechat", Revision: 1, Text: text}}, w.Messages...)
		v := w.listPreferences(c)[0]
		if err := w.changePreference(preferenceCommand{ID: v.ID, Revision: v.Revision, CustomerID: c.ID, Action: act, Confirm: true}, user, &RunRecord{}); err != nil {
			t.Fatal(err)
		}
		found := w.listPreferences(c)[0]
		w.describeDecision(c, &found)
		return found
	}
	issue("a", "以后先说总价。", "confirm")
	issue("b", "以后先说单价。", "replace")
	v := issue("c", "以后要先说总价！", "replace")
	if v.Prior == nil || v.Prior.MessageID != "b" || w.preferences[0].Status != "forgotten" || w.preferences[0].Label != "" {
		t.Fatal("undo history must be one decision deep")
	}
	undo := preferenceCommand{ID: v.ID, Revision: v.Revision, CustomerID: c.ID, Action: "undo_replace", SourceID: "b", SourceRevision: v.Prior.Revision, Confirm: true}
	// A missing source, a source reassigned to a different customer, and an
	// expired scope must each block restoration, even for the original actor.
	for _, change := range []func(*Workspace){
		func(x *Workspace) { x.Messages[1].Status = "archived" },
		func(x *Workspace) { x.Messages[1].CustomerID = "c02" },
		func(x *Workspace) { x.preferences[1].ExpiresOn = day(-1) },
		func(x *Workspace) { x.Messages[1].Sender = "其他联系人" },
	} {
		copy := w
		copy.Messages = slices.Clone(w.Messages)
		copy.preferences = slices.Clone(w.preferences)
		change(&copy)
		if err := copy.changePreference(undo, user, &RunRecord{}); err != stale {
			t.Fatal("restored invalid preference", err)
		}
		item := copy.listPreferences(c)[0]
		copy.describeDecision(c, &item)
		if item.Prior != nil {
			t.Fatal("revealed invalid source", item)
		}
	}
	if err := w.changePreference(preferenceCommand{Action: "forget", ID: v.ID, Revision: v.Revision, CustomerID: c.ID}, user, &RunRecord{}); err != nil {
		t.Fatal(err)
	}
	if len(w.listPreferences(c)) != 0 || slices.ContainsFunc(w.preferences, func(p preference) bool { return p.Status != "forgotten" || p.Label != "" || p.ReplacedID != "" }) {
		t.Fatal("forgotten rule retained a previous decision", w.preferences)
	}
}

func TestPreferenceDurationAndContradictions(t *testing.T) {
	w := seed(true)
	c := w.Customers[0]
	if err := w.changePreference(preferenceCommand{Action: "create", CustomerID: c.ID, Label: prefTotal, Days: 30}, Member{Role: "demo"}, &RunRecord{}); err != nil {
		t.Fatal(err)
	}
	v := w.preferences[0]
	if !v.activeOn(day(29)) || v.activeOn(day(30)) || preferenceBasis(&w, c.ID) == "" {
		t.Fatal("incorrect 30-day window")
	}
	w.preferences[0].ExpiresOn = now().Add(-48 * time.Hour).Format(ymd)
	if preferenceBasis(&w, c.ID) != "" || len(w.listPreferences(c)) != 0 {
		t.Fatal("expiry failed to invalidate active memory")
	}
	if labels := durableSuggestions("以后先报总价。往后先报单价。以后注明交期。"); !slices.Equal(labels, []string{prefDelivery}) {
		t.Fatal("conflicting text became a preference", labels)
	}
}
