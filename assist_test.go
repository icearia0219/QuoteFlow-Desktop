package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type deskFixture struct {
	testAPI
	*Store
	testChatInvite
}

func deskTest(t *testing.T) deskFixture {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), "desk.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, appRoutes(s, channelSet{}, nil))
	room := inviteGuest(a, "c01")
	a.call("chats", chatCommand{Action: "chat_take", ID: room.ID}, 200)
	return deskFixture{a, s, room}
}
func (f deskFixture) ask(text string) inboxMessage {
	guestChat(f.testAPI, f.Token, map[string]string{"text": text, "nonce": id("visitor_nonce_")}, 200)
	return f.state().Messages[0]
}
func (f deskFixture) board() conversationView {
	type board struct{ Threads map[string]conversationView }
	return decoded[board](f.t, f.call("workbench", nil, 200)).Threads[f.ID]
}
func (f deskFixture) work() conversationView {
	f.t.Helper()
	w, err := f.read()
	if err != nil {
		f.t.Fatal(err)
	}
	c := w.conversations[f.ID]
	if c == nil || c.Status != "pending" {
		f.t.Fatalf("no pending job %+v", c)
	}
	executeSuggestion(f.t.Context(), assistTarget{f.Store, "demo"}, newJournal(f.Store), w, f.ID, c)
	return f.board()
}
func (f deskFixture) send(m inboxMessage, check, text string, code int) {
	f.t.Helper()
	f.call("chats", chatCommand{Action: "chat_reply", ID: f.ID, MessageID: m.ID, Text: text, Revision: m.Revision, Check: check, Confirm: true, Nonce: id("staff_nonce_")}, code)
}
func TestDeskDraftSurvivesNewMessageAndRestart(t *testing.T) {
	f := deskTest(t)
	first := f.ask("要一百个小号礼品盒白色的多少钱")
	reopened, err := openStore(f.path, "", true)
	if err != nil {
		t.Fatal(err)
	}
	f.Store = reopened
	f.testAPI = demoAPI(t, appRoutes(reopened, channelSet{}, nil))
	// A demo login creates a new actor, so reclaim the existing chat.
	f.call("chats", chatCommand{Action: "chat_take", ID: f.ID}, 200)
	v := f.work()
	if v.Result == nil || v.Result.Draft.Total != 52000 || v.Result.Engine != "local" {
		t.Fatalf("restart result %+v", v)
	}
	trace, err := newJournal(reopened).get("demo", v.Result.TraceID)
	if err != nil || trace.ActorID != "system" || trace.ParentTraceID != first.TraceID || trace.TotalFen != 52000 || trace.Status != "success" {
		t.Fatalf("trace %+v %v", trace, err)
	}
	text := v.Result.Reply + " 我可以给您发实物图。"
	old := decoded[conversationView](t, f.call("workbench", assistCommand{Action: "draft", MessageID: first.ID, Check: v.Check, Text: text}, 200))
	f.call("workbench", assistCommand{Action: "draft", MessageID: first.ID, Check: v.Check, Text: "另一窗口"}, 409)
	w, _ := f.read()
	if w.conversationView(f.ID, w.conversations[f.ID], Member{ID: "other"}).Draft.Text != "" {
		t.Fatal("private draft leaked to team")
	}
	for _, r := range [][]byte{guestChat(f.testAPI, f.Token, nil, 200), f.call("state", nil, 200)} {
		if bytes.Contains(r, []byte("实物图")) || bytes.Contains(r, []byte(v.Result.TraceID)) {
			t.Fatal("private data exposed")
		}
	}
	next := f.ask("改成200个吧")
	f.send(first, old.Check, text, 409)
	v = f.work()
	if v.Draft.Text != text || v.Draft.Basis == v.Basis || v.Result == nil || v.Result.Draft.Total != 90000 || len(v.Sources) != 2 {
		t.Fatalf("change %+v %+v", v, v.Result)
	}
	f.send(next, v.Check, text, 409)
	draft := decoded[conversationView](t, f.call("workbench", assistCommand{Action: "draft", MessageID: next.ID, Check: v.Check, Revision: v.Draft.Revision, Text: v.Result.Reply}, 200))
	f.send(next, draft.Check, text, 409)
	f.send(next, draft.Check, v.Result.Reply, 200)
	if v = f.board(); v.Status != "done" || v.Draft.Text != "" {
		t.Fatalf("after send %+v", v)
	}
	for _, m := range f.state().Messages {
		if m.Status != "replied" {
			t.Fatalf("unhandled source %+v", m)
		}
	}
}
func TestDeskPriceChangeRequiresReprice(t *testing.T) {
	f := deskTest(t)
	m := f.ask("小号白色礼盒100个多少钱")
	old := f.work()
	if old.Result == nil || old.Result.Draft.Total != 52000 {
		t.Fatalf("initial result %+v", old)
	}
	if err := f.update(func(w *Workspace) error {
		for i, p := range w.Products {
			if p.SKU == "BX-02" {
				w.Products[i].Tiers[0].Price += 10
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	v := f.board()
	if v.Status != "stale" || v.Result != nil {
		t.Fatalf("not stale %+v", v)
	}
	for _, token := range []string{"", old.Check, v.Check} {
		f.send(m, token, old.Result.Reply, 409)
	}
	f.call("workbench", assistCommand{Action: "retry", MessageID: m.ID, Check: v.Check}, 200)
	updated := f.work()
	if updated.Result == nil || updated.Result.Draft.Total != 53000 {
		t.Fatalf("reprice %+v", updated.Result)
	}
}
func TestDeskIndependentInquiriesRemainActionable(t *testing.T) {
	f := deskTest(t)
	a := f.ask("要一百个小号白色礼品盒")
	prior := f.work()
	b := f.ask("另外报一单，牛皮纸袋 500 个。小号白礼盒 100 个和 200 个分别算一下。")
	active := f.work()
	if active.Result == nil || active.Result.Comparison == nil || len(active.Sources) != 1 {
		t.Fatalf("independent %+v", active.Result)
	}
	options := active.Result.Comparison.Options
	if len(options) != 2 || options[0].Total != 152000 || options[1].Total != 190000 {
		t.Fatalf("invalid totals %+v", options)
	}
	f.send(b, active.Check, active.Result.Reply, 200)
	restored := f.board()
	if restored.Latest != a.ID || restored.Status != "manual" || restored.Check == prior.Check || restored.Result != nil {
		t.Fatalf("lost original %+v", restored)
	}
	f.send(a, prior.Check, "原建议", 409)
	f.call("workbench", assistCommand{Action: "retry", MessageID: a.ID, Check: restored.Check}, 200)
	r := f.work()
	if r.Result == nil || r.Result.Draft.Total != 52000 {
		t.Fatal("original inquiry lost")
	}
	f.send(a, r.Check, r.Result.Reply, 200)
}
func TestDeskWithdrawAndRouteToHuman(t *testing.T) {
	f := deskTest(t)
	m := f.ask("礼盒 100 个")
	snap, _ := f.read()
	f.call("messages", messageCommand{ID: m.ID, Action: "archive_message", Revision: m.Revision}, 200)
	executeSuggestion(t.Context(), assistTarget{f.Store, "demo"}, newJournal(f.Store), snap, f.ID, snap.conversations[f.ID])
	if !processAssist(t.Context(), assistTarget{f.Store, "demo"}, newJournal(f.Store)).IsZero() || f.board().Status != "done" {
		t.Fatal("archived job is still running")
	}
	m = f.ask("礼盒 100 个已付款，需要退款")
	v := f.board()
	if v.Status != "human" {
		t.Fatal(v.Status)
	}
	for _, a := range []string{"select", "retry"} {
		f.call("workbench", assistCommand{Action: a, QuoteID: "QT-1026", MessageID: m.ID, Check: v.Check}, 409)
	}
	f.ask("我要真人客服")
	m = f.ask("小号白色礼盒 200 个")
	v = f.board()
	if v.Pause == "" || v.Status != "paused" || v.Result != nil {
		t.Fatalf("handoff %+v", v)
	}
	f.call("workbench", assistCommand{Action: "resume", MessageID: m.ID, Check: v.Check}, 400)
	f.call("workbench", assistCommand{Action: "resume", MessageID: m.ID, Check: v.Check, Confirm: true}, 200)
	if f.board().Status != "manual" {
		t.Fatal("resume must not replay old input")
	}
	m = f.ask("不要再联系我")
	v = f.board()
	if !v.NoContact {
		t.Fatal("opt-out lost")
	}
	f.send(m, v.Check, "联系", 400)
}
func TestDeskChangesAndHistoryAcrossFragments(t *testing.T) {
	f := deskTest(t)
	f.ask("小号白色礼盒100个")
	_ = f.work()
	f.ask("改成200个吧")
	f.ask("还是按昨天的价")
	w, _ := f.read()
	c := w.conversations[f.ID]
	if len(c.Sources) != 3 || c.Due > c.First+int64(6*time.Second/time.Millisecond) {
		t.Fatalf("unexpected batch %+v", c)
	}
	v := f.work()
	if v.Result == nil || len(v.Result.Draft.Items) != 1 || v.Result.Draft.Items[0].Qty != 200 || len(v.Result.PriceLookups) == 0 || strings.Contains(v.Result.Reply, "整行删除") {
		t.Fatalf("quantity or history lost %+v", v.Result)
	}
}

func TestDeskCrossDayFragmentsRequireReview(t *testing.T) {
	f := deskTest(t)
	start := f.ask("小号白色礼品盒一百个，按昨天的价格")
	f.ask("改成200个吧")
	w, _ := f.read()
	w.inboxByID(start.ID).CreatedAt = now().AddDate(0, 0, -1).Format(time.RFC3339)
	if res, status, err := w.suggestion(t.Context(), w.conversations[f.ID]); err != nil || status != "human" || res != nil {
		t.Fatalf("a relative date crossed midnight: %v %s %v", res, status, err)
	}
}

// Mimic the three independent staff reads while a personal draft is saved.
func TestDeskConcurrentSnapshotReads(t *testing.T) {
	f := deskTest(t)
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 3 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			for range 70 {
				w, err := f.read()
				if err != nil || w.chats.find(f.ID) == nil {
					t.Errorf("invalid snapshot: %v", err)
					return
				}
			}
		}()
	}
	close(start)
	for range 30 {
		if err := f.update(func(w *Workspace) error { w.chats.Revision++; return nil }); err != nil {
			t.Errorf("save while polling: %v", err)
			break
		}
	}
	group.Wait()
}
