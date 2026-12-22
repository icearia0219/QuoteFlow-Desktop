package main

import (
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

const reviewMessage = "纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。"

func reviewWorkspace(t *testing.T, modify func(*Workspace)) (testAPI, string) {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), "workspace.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	err = s.update(func(w *Workspace) error {
		q := w.Quotes[0]
		q.Date = "2026-12-14"
		q.Delivery = "2026-12-28"
		w.Quotes[0] = q
		w.log(q, "解析询价", reviewMessage, nil, "model")
		w.Logs[0].ActorID = "demo"
		// The analysis ran after midnight in Shanghai, before the later save.
		w.Logs[0].At = "2026-12-13T16:05:00Z"
		q.Items = append([]domain.Item{}, q.Items[:1]...)
		q.Items[0].Qty = 3700
		q.Title, q.Issuer, q.Terms, q.Note = "手动标题", "测试报价方", "保留条款", "保留备注"
		q.Questions = []string{"是否整行删除？"}
		q.FollowUp = "2026-12-23"
		q.AwaitCustomer = true
		if _, err := w.change(Change{Action: "save", Quote: q, Message: reviewMessage}); err != nil {
			return err
		}
		w.Logs[0].At = "2026-12-15T09:12:23+08:00"
		w.Quotes[0].Date = "2026-12-15"
		if modify != nil {
			modify(w)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	a := demoAPI(t, routes(s))
	q := a.state().Quotes[0]
	return a, "quotes/" + q.ID + "/review?revision=" + strconv.Itoa(q.Revision)
}

func TestReviewReplaysReadOnly(t *testing.T) {
	api, path := reviewWorkspace(t, nil)
	before := api.state()
	current := before.Quotes[0]
	result := decoded[struct {
		Message string
		Source  domain.Quote
		Res     domain.Result
	}](t, api.call(path, nil, 200))
	if result.Message != reviewMessage || result.Res.Engine != "local" || !reflect.DeepEqual(current, result.Source) || !reflect.DeepEqual(before, api.state()) {
		t.Fatal("read-only review changed the quote or workspace")
	}
	d := result.Res.Draft
	if d.ID != current.ID || d.Date != current.Date || d.Version != current.Version || d.Revision != current.Revision || d.Status != "draft" || d.Title != current.Title || d.Terms != current.Terms || d.Note != current.Note || d.Issuer != current.Issuer || len(d.Items) != 1 || d.Items[0].Qty != 3700 || d.FollowUp != current.FollowUp || strings.Contains(result.Res.Reply, "整行删除") {
		t.Fatalf("incorrect review: %+v", result.Res)
	}
	if len(result.Res.PriceLookups) != 1 || result.Res.PriceLookups[0].Date != "2026-12-13" {
		t.Fatalf("expected the date relative to the original analysis in Shanghai: %+v", result.Res.PriceLookups)
	}
	api.call(strings.Split(path, "?")[0], nil, 409)
	api.call(path+"9", nil, 409)
	saved := decoded[domain.Quote](t, api.call("quotes", Change{Action: "save", Quote: d, Message: result.Message}, 200))
	if saved.Version != current.Version+1 {
		t.Fatal("explicit save did not create a version")
	}
	api.call(path, nil, 409)
}

func TestReviewBindsInquiryToItsSellerAndSource(t *testing.T) {
	// The same customer sent the same text twice to one seller and once to
	// another. Only the source of this revision fixes the meaning of "yesterday".
	for _, tc := range []struct {
		name, source, expected string
	}{
		{"explicit source", strings.Repeat("a", 32), "2026-12-13"},
		{"legacy same seller", "", "2026-12-14"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, path := reviewWorkspace(t, func(w *Workspace) {
				save, original := w.Logs[0], w.Logs[1]
				save.ActorID, save.SourceTraceID, save.At = "seller1", tc.source, "2026-12-16T09:20:00+08:00"
				original.ActorID, original.TraceID = "seller1", strings.Repeat("a", 32)
				newer := original
				newer.TraceID, newer.At = strings.Repeat("b", 32), "2026-12-15T08:00:00+08:00"
				unrelated := newer
				unrelated.ActorID, unrelated.TraceID, unrelated.At = "seller2", strings.Repeat("c", 32), "2026-12-16T09:00:00+08:00"
				w.Logs = []Entry{save, unrelated, newer, original}
			})
			result := decoded[struct{ Res domain.Result }](t, api.call(path, nil, 200))
			if len(result.Res.PriceLookups) != 1 || result.Res.PriceLookups[0].Date != tc.expected {
				t.Fatalf("wrong date for the selected inquiry: %+v", result.Res.PriceLookups)
			}
		})
	}
}

func TestReviewRejectsUnsafeReplay(t *testing.T) {
	for name, modify := range map[string]func(*Workspace){
		"missing archived version": func(w *Workspace) { w.History = nil },
		"wrong customer":           func(w *Workspace) { w.History[0].CustomerID = "other" },
		"no current message":       func(w *Workspace) { w.Logs = append([]Entry{w.Logs[0]}, w.Logs...); w.Logs[0].Message = "" },
		"multiple turns":           func(w *Workspace) { w.Logs[0].Message += "\n还有一条" },
		"different quantity":       func(w *Workspace) { w.Quotes[0].Items[0].Qty++ },
		"different follow up":      func(w *Workspace) { w.Quotes[0].FollowUp = "2026-12-24" },
		"different contact owner":  func(w *Workspace) { w.Quotes[0].AwaitCustomer = false },
		"wrong status":             func(w *Workspace) { w.Quotes[0].Status = "pending" },
	} {
		t.Run(name, func(t *testing.T) {
			api, path := reviewWorkspace(t, modify)
			before := api.state()
			api.call(path, nil, 400)
			if !reflect.DeepEqual(before, api.state()) {
				t.Fatal("failed review wrote to workspace")
			}
		})
	}
}
