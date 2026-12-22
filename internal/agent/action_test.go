package agent

import (
	"net/http"
	"sync/atomic"
	"testing"
)

func TestNewLineAddDoesNotAlterExistingQuantities(t *testing.T) {
	for _, existing := range []bool{false, true} {
		req := fixture(t)
		if existing {
			initial := analyze(t, req, "牛皮纸袋100个")
			req.Current = &initial.Draft
		}
		var calls atomic.Int32
		configureMock(t, func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				respondTool(w, 1, "search_products", `{"query":"牛皮纸袋"}`)
				return
			}
			respondTool(w, 2, "propose", `{"changes":[{"sku":"BG-01","action":"add","qty":500,"evidence":"500个牛皮纸袋"}],"questions":[]}`)
		})
		got := analyze(t, req, "请查一下商品目录，我要500个牛皮纸袋。")
		if got.Draft.Total != 100000 || len(got.Draft.Items) != 1 || got.Draft.Items[0].Qty != 500 {
			t.Fatal("the customer asked for 500, not an additional 500")
		}
		if !existing && got.Engine != "model" {
			t.Fatalf("equivalent new-line proposal rejected: %+v", got.Trace)
		}
		if existing && got.Engine != "local" {
			t.Fatal("adding 500 to an existing row should not override set 500")
		}
	}
}
