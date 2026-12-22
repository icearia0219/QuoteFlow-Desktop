package main

import (
	"bytes"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func (f deskFixture) prepareQuote(v conversationView, choice int) deskQuoteResult {
	f.t.Helper()
	if v.QuoteToken == "" {
		f.t.Fatalf("no handoff token: %+v", v)
	}
	return decoded[deskQuoteResult](f.t, f.call("workbench/quote", deskQuoteCommand{MessageID: v.Latest, Token: v.QuoteToken, Choice: choice}, 200))
}

func TestDeskChoiceToQuoteAndReply(t *testing.T) {
	f := deskTest(t)
	before := len(f.state().Quotes)
	m := f.ask("另外报一单，牛皮纸袋 500 个。小号白礼盒 100 个和 200 个分别算一下。")
	v := f.work()
	f.call("workbench/quote", deskQuoteCommand{MessageID: m.ID, Token: v.QuoteToken, Choice: 3}, 409)
	b := f.prepareQuote(v, 2)
	if b.Res.Draft.Total != 190000 || len(b.Res.Draft.Items) != 2 || b.Res.Comparison != nil || b.Res.MessageID != m.ID || b.Source != nil || b.Restored || b.Choice != 2 || b.DeskRoom != f.ID || len(f.state().Quotes) != before || len(b.Thread) != 1 || b.Thread[0] != m.Text {
		t.Fatalf("invalid choice %+v", b)
	}
	if readRecord(t, f.testAPI, b.Res.TraceID).ParentTraceID != v.Result.TraceID {
		t.Fatal("missing suggestion trace")
	}
	f.call("workbench/quote", deskQuoteCommand{MessageID: m.ID, Token: v.QuoteToken, Choice: 2}, 409)
	restored := f.prepareQuote(f.board(), 2)
	if !restored.Restored || restored.Res.TraceID != b.Res.TraceID {
		t.Fatal("expected same prepared proposal")
	}
	cmd := Change{Action: "save", Quote: b.Res.Draft, SourceTraceID: b.Res.TraceID}
	q := decoded[domain.Quote](t, f.call("quotes", cmd, 200))
	f.call("quotes", cmd, 409)
	s := f.state()
	view := f.board()
	if len(s.Quotes) != before+1 || q.Total != 190000 || s.Messages[0].QuoteID != q.ID || view.QuoteToken != "" || view.Result == nil || view.Result.Draft.ID != q.ID || view.Result.Comparison != nil || view.Result.Reply == "" || view.Result.Reply != b.Res.Reply || strings.Contains(view.Result.Reply, "1,520") {
		t.Fatalf("incorrect linked quote: %+v %+v", q, view.Result)
	}
	if readRecord(t, f.testAPI, s.Messages[0].TraceID).ParentTraceID != b.Res.TraceID {
		t.Fatal("broken quote trace")
	}
	public := guestChat(f.testAPI, f.Token, nil, 200)
	if bytes.Contains(public, []byte(b.Res.TraceID)) || bytes.Contains(public, []byte(b.Res.Reply)) {
		t.Fatal("private quote leaked")
	}
	f.send(s.Messages[0], view.Check, v.Result.Reply, 400)
	f.send(s.Messages[0], view.Check, view.Result.Reply, 200)
	if readRecord(t, f.testAPI, f.state().Messages[0].TraceID).ParentTraceID != s.Messages[0].TraceID {
		t.Fatal("broken reply trace")
	}
}

func TestDeskHandoffGuards(t *testing.T) {
	for _, tc := range []string{"new message", "lost lease", "different actor", "unrelated product", "same product", "changed terms"} {
		t.Run(tc, func(t *testing.T) {
			f := deskTest(t)
			f.ask("小号白色礼盒100个多少钱")
			v := f.work()
			prepared := f.prepareQuote(v, 0)
			cmd := Change{Action: "save", Quote: prepared.Res.Draft, SourceTraceID: prepared.Res.TraceID}
			actor, code := f.testAPI, 409
			switch tc {
			case "new message":
				f.ask("改成200个")
			case "lost lease":
				f.call("chats", chatCommand{Action: "chat_release", ID: f.ID}, 200)
			case "different actor":
				actor = demoAPI(t, f.handler)
				actor.call("chats", chatCommand{Action: "chat_take", ID: f.ID}, 200)
			case "unrelated product", "same product":
				if err := f.update(func(w *Workspace) error {
					i := 2
					if tc == "unrelated product" {
						i = 0
						code = 200
					}
					w.Products[i].Stock--
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "changed terms":
				cmd.Quote.Note = "报价前需确认运费"
				code = 200
			}
			actor.call("quotes", cmd, code)
			if code == 409 && f.state().Messages[0].QuoteID != "" {
				t.Fatal("unexpected link")
			}
			if tc == "changed terms" {
				v = f.board()
				if v.Result == nil || v.Result.Mode != "manual" || v.Result.Reply != "" {
					t.Fatal("expected manual review")
				}
				f.send(f.state().Messages[0], v.Check, prepared.Res.Reply, 400)
			}
		})
	}
}

func TestDeskSavedQuoteRefreshNeverReplays(t *testing.T) {
	f := deskTest(t)
	m := f.ask("小号白色礼盒100个多少钱")
	p := f.prepareQuote(f.work(), 0)
	q := decoded[domain.Quote](t, f.call("quotes", Change{Action: "save", Quote: p.Res.Draft, SourceTraceID: p.Res.TraceID}, 200))
	if err := f.update(func(w *Workspace) error { w.Products[2].Stock--; return nil }); err != nil {
		t.Fatal(err)
	}
	v := f.board()
	if v.Status != "stale" || v.Result != nil {
		t.Fatal("expected stale status")
	}
	f.call("workbench", assistCommand{Action: "retry", MessageID: m.ID, Check: v.Check}, 409)
	f.call("workbench", assistCommand{Action: "review_saved", MessageID: m.ID, Check: v.Check, QuoteID: q.ID}, 409)
	next := decoded[conversationView](t, f.call("workbench", assistCommand{Action: "review_saved", MessageID: m.ID, Check: v.Check, QuoteID: q.ID, Confirm: true}, 200))
	if next.Result == nil || next.Result.Draft.ID != q.ID || next.Result.Draft.Total != 52000 || next.Result.Reply != "" || next.QuoteToken != "" || next.Result.Mode != "manual" {
		t.Fatalf("unexpected review %+v", next)
	}
	f.send(f.state().Messages[0], next.Check, "我先核对一下库存，稍后回复您。", 200)
}

func TestDeskCustomerHandoffLanguage(t *testing.T) {
	for _, text := range []string{"我想和真人沟通，不要让机器人回复。", "我想和真人客服沟通，请不要让机器人继续回复。另外我只有工作日 14:00 后方便接电话。", "请别再让机器人回复我", "转接人工"} {
		if !requestsHuman(text) {
			t.Errorf("missed %s", text)
		}
	}
	for _, text := range []string{"不用转人工", "不需要人工客服，谢谢", "不要转接真人客服，小号白礼盒要100个"} {
		if requestsHuman(text) {
			t.Errorf("false positive %s", text)
		}
	}
}
