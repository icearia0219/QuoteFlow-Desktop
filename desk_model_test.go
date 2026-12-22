package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/agent"
	"quoteflow/internal/domain"
)

func modelDeskFixture(t *testing.T) deskFixture {
	t.Helper()
	f := teamTestServer(t)
	a := f.createTeamUser("owner", nil, "")
	a.call("customers", domain.Customer{Name: "私密公司", Contact: "测试甲", Note: "保密备注"}, 200)
	p := seed(true).Products[0]
	p.ID = ""
	a.call("products", p, 200)
	invite := inviteGuest(a, a.state().Customers[0].ID)
	a.call("chats", chatCommand{Action: "chat_take", ID: invite.ID}, 200)
	a.call("workbench", assistCommand{Action: "enable"}, 200)
	return deskFixture{a, f.store, invite}
}

func TestDeskModel(t *testing.T) {
	for _, tc := range []string{"success", "offline", "new_message", "disconnect", "retake"} {
		t.Run(tc, func(t *testing.T) {
			f := modelDeskFixture(t)
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			calls := 0
			http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Header.Get("Authorization") != "Bearer dummy-model-no-network" {
					t.Fatal("unexpected request")
				}
				for _, s := range []string{"私密公司", "测试甲", "保密备注", "个人手改私稿", "13812345678", "person@example.org", "dummy-model-no-network"} {
					if strings.Contains(string(body), s) {
						t.Fatal("sent private field", s)
					}
				}
				if calls == 3 {
					switch tc {
					case "offline":
						return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("never-return-me"))}, nil
					case "new_message":
						f.ask("改成200个")
					case "disconnect":
						f.call("deepseek", map[string]bool{"disconnect": true}, 200)
					case "retake":
						f.call("chats", chatCommand{Action: "chat_release", ID: f.ID}, 200)
						f.call("chats", chatCommand{Action: "chat_take", ID: f.ID}, 200)
					}
				}
				tool, args := "search_products", `{"query":"牛皮纸袋"}`
				if calls%2 == 0 {
					tool = "propose"
					args = `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个牛皮纸袋"}],"questions":[]}`
				}
				payload := fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","id":"x%d","function":{"name":"%s","arguments":%q}}]}}]}`, calls, tool, args)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
			})
			status := decoded[struct{ Selection agent.ModelSelection }](t, f.call("deepseek", map[string]any{"key": "dummy-model-no-network", "enable": true}, 200))
			m := f.ask("来500个牛皮纸袋多少钱？测试甲，电话13812345678，person@example.org")
			w, err := f.read()
			if err != nil {
				t.Fatal(err)
			}
			executeSuggestion(t.Context(), assistTarget{f.Store, "legacy"}, newJournal(f.Store), w, f.ID, w.conversations[f.ID])
			v := f.board()
			if v.ModelPreview == nil || v.Result == nil || v.Result.Draft.Total != 100000 {
				t.Fatalf("missing preview %+v, %+v", v, v.Result)
			}
			f.call("workbench", assistCommand{Action: "draft", MessageID: m.ID, Check: v.Check, Text: "个人手改私稿"}, 200)
			v = f.board()
			in := deskModelCommand{MessageID: m.ID, Check: v.Check, Selection: status.Selection}
			f.call("workbench/model", in, 400)
			in.Confirm = true
			wrong := in
			wrong.Selection.BaseURL = "https://example.org"
			f.call("workbench/model", wrong, 400)
			if calls != 2 {
				t.Fatal("automatically transmitted inquiry")
			}
			if tc != "success" && tc != "offline" {
				f.call("workbench/model", in, 409)
				after := f.board()
				if after.Result != nil && after.Result.Engine != "local" {
					t.Fatal("stale result committed")
				}
				return
			}
			out := decoded[deskModelReply](t, f.call("workbench/model", in, 200))
			trace, err := newJournal(f.Store).get("legacy", out.TraceID)
			if err != nil || trace.Action != "model" || trace.ParentTraceID != v.Result.TraceID || trace.MessageID != m.ID || trace.Provider != "deepseek" || trace.ModelCalls == 0 || trace.Status != map[string]string{"success": "success", "offline": "fallback"}[tc] {
				t.Fatal("missing model trace", trace, err)
			}
			after := f.board()
			if out.TraceID == "" || out.Thread.Check != after.Check || after.Draft != v.Draft || after.Draft.Basis != after.Basis || f.state().Messages[0].Status != "open" {
				t.Fatal("draft or source changed", out)
			}
			if tc == "success" {
				if after.Result.Engine != "model" || out.Outcome != "model" || after.Result.TraceID != out.TraceID || after.ModelPreview != nil {
					t.Fatalf("result %+v %+v", out, after.Result)
				}
				f.call("workbench/model", in, 409)
				if calls != 4 {
					t.Fatal("unexpected model request count", calls)
				}
			} else if out.Outcome != "fallback" || after.Check != v.Check || after.Result.TraceID != v.Result.TraceID {
				t.Fatal("failed call overwrote valid suggestion")
			}
		})
	}
}

func TestDeskModelRejectsChangedPricing(t *testing.T) {
	row := domain.Item{ProductID: "p", SKU: "BG-01", Qty: 500, Price: 200, Standard: 200}
	local := domain.Result{Engine: "local", Mode: "new", Reply: "已核价", Draft: domain.Quote{Total: 100000, Items: []domain.Item{row}}}
	candidate := local
	candidate.Engine = "model"
	row.Qty = 1000
	row.Price, row.Standard = 100, 100
	candidate.Draft.Items = []domain.Item{row}
	if sameDeskPricing(&local, &candidate) {
		t.Fatal("equal amount concealed changed quantity and price")
	}
}

func TestDeskModelNoDemo(t *testing.T) {
	f := deskTest(t)
	m := f.ask("来500个牛皮纸袋")
	v := f.work()
	if v.ModelPreview != nil {
		t.Fatal("demo model preview offered")
	}
	f.call("workbench/model", deskModelCommand{MessageID: m.ID, Check: v.Check, Confirm: true}, 403)
}

func TestDeskModelPreflight(t *testing.T) {
	f := modelDeskFixture(t)
	m := f.ask("来500个牛皮纸袋")
	w, err := f.read()
	if err != nil {
		t.Fatal(err)
	}
	executeSuggestion(t.Context(), assistTarget{f.Store, "legacy"}, newJournal(f.Store), w, f.ID, w.conversations[f.ID])
	v := f.board()
	if v.ModelPreview == nil {
		t.Fatal("ineligible ordinary inquiry")
	}
	f.call("workbench/model", deskModelCommand{MessageID: m.ID, Check: v.Check, Confirm: true}, 400)
	for _, tc := range []string{"paused", "handoff", "wechat", "previous", "service", "source", "multiple", "expired", "historical", "quoted", "reviewer", "unowned", "linked", "options"} {
		t.Run(tc, func(t *testing.T) {
			w, err := f.read()
			if err != nil {
				t.Fatal(err)
			}
			actor := Member{ID: f.userID, Role: "sales"}
			c := w.conversations[f.ID]
			room := w.chats.find(f.ID)
			in := w.inboxByID(m.ID)
			switch tc {
			case "paused":
				c.Pause = "暂停"
			case "handoff":
				in.Text += "，我要真人客服"
			case "wechat":
				in.Channel = wechatLabChannel
			case "previous":
				in.Text += "，按昨天的算"
			case "service":
				in.Text += "，还有售后问题"
			case "source":
				room.Lines = nil
			case "multiple":
				c.Sources = append(c.Sources, m.ID)
			case "expired":
				room.Lease = now().Unix() - 1
			case "historical":
				in.CreatedAt = now().AddDate(0, 0, -1).Format(time.RFC3339Nano)
			case "quoted":
				in.QuoteID = "QT-1001"
			case "reviewer":
				actor.Role = "reviewer"
			case "unowned":
				actor.ID = "other"
			case "linked":
				in.AnalysisID = "prior"
			case "options":
				c.Result.Comparison = &domain.OptionComparison{}
			}
			if len(room.Lines) > 0 {
				room.Lines[len(room.Lines)-1].Text = in.Text
			}
			if got := w.conversationView(f.ID, c, actor); got.ModelPreview != nil {
				t.Fatal("private context offered for model", tc)
			}
		})
	}
}

func TestDeskModelRedaction(t *testing.T) {
	c := domain.Customer{Name: "甲公司", Contact: "张三", Contacts: []domain.CustomerContact{{Name: "李四"}}}
	got := deskModelText("甲公司，张三，李四，+86 138-1234-5678，010-12345678，微信号：abc_456，person+tag@example.org，500个牛皮纸袋", c)
	if strings.Count(got, "【已隐藏】") != 7 || !strings.HasSuffix(got, "，500个牛皮纸袋") || strings.ContainsAny(strings.TrimSuffix(got, "，500个牛皮纸袋"), "0123456789@") {
		t.Fatal("incomplete redaction", got)
	}
}
