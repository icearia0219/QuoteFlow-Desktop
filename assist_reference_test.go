package main

import (
	"strings"
	"testing"
	"time"

	"quoteflow/internal/domain"
)

func TestDeskReferenceQuoteHistory(t *testing.T) {
	for _, tc := range []string{"matched", "missing", "conflict"} {
		t.Run(tc, func(t *testing.T) {
			f := deskTest(t)
			if err := f.update(func(w *Workspace) error {
				for _, key := range []string{"old-1", "old-2"} {
					if tc == "missing" || key == "old-2" && tc != "conflict" {
						continue
					}
					q := w.Quotes[0]
					q.ID = key
					q.Date = day(-1)
					q.Items = []domain.Item{q.Items[0]}
					if key == "old-2" {
						q.Items[0].Price = 220
					}
					q.Total = int64(q.Items[0].Qty) * q.Items[0].Price
					w.History = append(w.History, q)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			m := f.ask("QT-1026 纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。")
			v := f.work()
			if v.Selected != "QT-1026" || v.Result == nil || v.QuoteToken == "" || v.Result.Draft.ID != v.Selected {
				t.Fatalf("bad selection: %+v", v)
			}
			r := v.Result
			q := r.Draft
			if len(q.Items) != 1 || q.Items[0].SKU != "BG-01" || q.Items[0].Qty != 3700 || !q.AwaitCustomer || q.FollowUp == "" || len(r.PriceLookups) != 1 || r.PriceLookups[0].Status != tc || r.PriceLookups[0].Date != day(-1) {
				t.Fatalf("wrong context: %+v", r)
			}
			if r.Trace[0].Tool != "核对引用报价" || strings.Contains(r.Reply, "QT-") {
				t.Fatalf("trace/source leakage %+v", r)
			}
			if tc == "matched" {
				if q.Total != 740000 || !strings.Contains(strings.ReplaceAll(r.Reply, ",", ""), "7400") || len(q.Questions) > 0 {
					t.Fatalf("matched price missing: %+v", r)
				}
			} else if strings.Contains(r.Reply, "元") || len(q.Questions) == 0 {
				t.Fatalf("unexpected promise: %+v", r)
			}
			handoff := f.prepareQuote(v, 0)
			if handoff.Source == nil || handoff.Source.ID != q.ID || handoff.Message != m.Text || handoff.Source.Total != 244000 {
				t.Fatal("source lost or modified")
			}
		})
	}
}

func TestDeskReferenceNeedsSelection(t *testing.T) {
	w := seed(true)
	w.Orders = []domain.Order{{QuoteID: "QT-1026"}}
	if w.bindReference(&inboxMessage{CustomerID: "c01", Text: "QT-1026"}, now()) != nil {
		t.Fatal("order already converted")
	}
	w.Orders = nil
	for _, text := range []string{"QT-1026", "qt-1026 V1", "QT－1026 第1版", "QT-1026，QT-1026", "QT-1026 · V1", "QT-1026（V1）"} {
		if got := w.bindReference(&inboxMessage{CustomerID: "c01", Text: text}, now()); got == nil || got.ID != "QT-1026" {
			t.Fatalf("missed %q", text)
		}
	}
	for _, text := range []string{"QT-1025", "QT-1016", "QT-1026 V2", "QT-1026、QT-1025", "QT-1026、QT-9999", "QT-1026A", "QT-1026-2", "QT-10260", "QT-1026 V1.2", "QT-????", "QT-1026 · V2", "QT-1026（V2）", "QT-1026 第三版"} {
		t.Run(text, func(t *testing.T) {
			m := inboxMessage{ID: "m", Channel: "web", RoomID: "room", CustomerID: "c01", Text: text + " 纸袋改成3700个", CreatedAt: now().Format(time.RFC3339), Status: "open"}
			w := seed(true)
			w.Messages = []inboxMessage{m}
			w.enqueue(&m, now())
			c := w.conversations["room"]
			if got, status, err := w.suggestion(t.Context(), c); err != nil || got != nil || status != "select" || c.Selected != "" {
				t.Fatalf("unexpected selection %s %s %+v %v", c.Selected, status, got, err)
			}
		})
	}
}

func TestDeskReferenceNoUnsentHead(t *testing.T) {
	w := seed(true)
	m := &inboxMessage{CustomerID: "c01", Text: "QT-1026 纸袋改成700个"}
	w.History = []domain.Quote{w.Quotes[0]}
	q := &w.Quotes[0]
	q.Version++
	for _, status := range []string{"draft", "pending", "approved", "won", "lost"} {
		q.Status = status
		if w.bindReference(m, now()) != nil {
			t.Fatalf("selected %s over archived V1", status)
		}
	}
	q.Status = "sent"
	q.SentAt = now().Add(time.Hour).Format(time.RFC3339)
	if w.bindReference(m, now()) != nil {
		t.Fatal("selected a later send")
	}
	q.SentAt = now().Format(time.RFC3339)
	if got := w.bindReference(m, now()); got == nil || got.Version != 2 {
		t.Fatal("latest send not selected")
	}
	m.Text = "QT-1026 V1 纸袋改成700个"
	if w.bindReference(m, now()) != nil {
		t.Fatal("replaced requested V1 with V2")
	}
}

func TestDeskReferenceRevisionRace(t *testing.T) {
	f := deskTest(t)
	m := f.ask("QT-1026 V1 纸袋改成700个")
	if err := f.update(func(w *Workspace) error { w.Quotes[0].Version++; w.Quotes[0].Revision++; return nil }); err != nil {
		t.Fatal(err)
	}
	v := f.work()
	if v.Selected != "" || v.Status != "select" || v.Result != nil {
		t.Fatalf("moved to another version %+v", v)
	}
	f.call("workbench", assistCommand{Action: "select", MessageID: m.ID, Check: v.Check, QuoteID: "QT-1026"}, 200)
	selected := f.work()
	if selected.Result == nil || selected.Result.Draft.Version != 2 || selected.Result.Draft.Items[0].Qty != 700 {
		t.Fatalf("failed explicit selection: %+v", selected)
	}
	if err := f.update(func(w *Workspace) error { w.Quotes[0].Version++; w.Quotes[0].Revision++; return nil }); err != nil {
		t.Fatal(err)
	}
	if f.board().Status != "stale" {
		t.Fatal("old suggestion remained usable")
	}
	f.call("workbench/quote", deskQuoteCommand{MessageID: m.ID, Token: selected.QuoteToken}, 409)
}

func TestDeskReferenceFollowupAndNewProduct(t *testing.T) {
	f := deskTest(t)
	f.ask("纸袋改成3700个吧，盒子先不要了")
	if v := f.work(); v.Status != "select" {
		t.Fatalf("expected a choice: %+v", v)
	}
	f.ask("是 QT-1026")
	v := f.work()
	if len(v.Sources) != 2 || v.Result == nil || v.Result.Draft.ID != "QT-1026" || v.Result.Draft.Total != 740000 {
		t.Fatalf("lost earlier request %+v", v)
	}
	f.ask("另问一下纸袋多少钱")
	v = f.work()
	if len(v.Sources) != 1 || v.Selected != "" || v.Result == nil || v.Result.Draft.Total != 0 || len(v.Result.Draft.Questions) == 0 {
		t.Fatalf("reused quantity %+v", v)
	}
	f.ask("另外报一单，礼盒")
	f.ask("白色小号")
	f.ask("100 个")
	v = f.work()
	if len(v.Sources) != 3 || v.Result == nil || v.Result.Draft.Total != 52000 {
		t.Fatalf("lost batch %+v", v)
	}
	f.ask("改成 200 个")
	v = f.work()
	if v.Result == nil || v.Result.Draft.Total != 90000 {
		t.Fatalf("lost correction %+v", v)
	}
	f.ask("小号礼盒300个")
	f.ask("牛皮纸袋多少钱")
	v = f.work()
	if len(v.Sources) != 1 || v.Selected != "" || v.Result == nil || v.Result.Draft.Total != 0 || len(v.Result.Draft.Questions) == 0 {
		t.Fatalf("quantity leaked to new product %+v", v)
	}
}

func TestDeskReferenceRecoveredInquiryRequiresFreshChoice(t *testing.T) {
	f := deskTest(t)
	previous := f.ask("QT-1026 纸袋改成3700个，盒子先不要了，按昨天的算")
	v := f.work()
	if v.Selected != "QT-1026" || v.Result == nil || len(v.Result.PriceLookups) != 1 || v.Result.PriceLookups[0].Status != "missing" || strings.Contains(v.Result.Reply, "7400") {
		t.Fatalf("wrong historical interpretation: %+v", v)
	}
	next := f.ask("另开一单，小号礼盒100个")
	active := f.work()
	if active.Selected != "" || active.Result == nil || active.Result.Draft.Total != 52000 || active.Result.Draft.ID != "" {
		t.Fatal("carried reference into new inquiry")
	}
	if err := f.update(func(w *Workspace) error { w.Quotes[0].Version++; w.Quotes[0].Revision++; return nil }); err != nil {
		t.Fatal(err)
	}
	f.send(next, active.Check, active.Result.Reply, 200)
	prior := f.board()
	if prior.Latest != previous.ID || prior.Selected != "" || prior.Status != "manual" {
		t.Fatalf("unexpected restored head: %+v", prior)
	}
	f.call("workbench", assistCommand{Action: "retry", MessageID: previous.ID, Check: prior.Check}, 200)
	retry := f.work()
	if retry.Status != "select" || retry.Selected != "" || retry.Result != nil {
		t.Fatalf("rebound to a newer version without confirmation: %+v", retry)
	}
}
