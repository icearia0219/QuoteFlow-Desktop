package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func TestProbeReportsToolFailure(t *testing.T) {
	for _, tc := range []struct{ name, expected string }{
		{"success", ""}, {"badqty", "quantity"}, {"text", "no_tool"}, {"badsource", "evidence"}, {"incomplete", "truncated"}, {"correction", ""}, {"empty", "no_match"},
		{"mismatch", "sku"}, {"malformed", "schema"}, {"unresolved", "questions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := localAPI(t)
			orig := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = orig })
			n := 0
			liveQuote := false
			http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				n++
				var params struct {
					Choice   json.RawMessage `json:"tool_choice"`
					Messages []struct {
						Role    string
						ID      string `json:"tool_call_id"`
						Content json.RawMessage
					}
				}
				if json.NewDecoder(r.Body).Decode(&params) != nil {
					t.Fatal("invalid request")
				}
				tool, args := "search_products", `{"query":"牛皮纸袋"}`
				if tc.name == "empty" {
					args = `{"query":"不存在的商品"}`
				}
				if n >= 2 && !(liveQuote && n == 3) {
					tool = "propose"
					args = `{"changes":[{"sku":"BG-01","action":"add","qty":500,"evidence":"500个牛皮纸袋"}],"questions":[]}`
					if tc.name == "badqty" || tc.name == "correction" && n == 2 {
						args = strings.Replace(args, "500", "999", 1)
					}
					switch tc.name {
					case "mismatch":
						args = strings.Replace(args, "BG-01", "BG-02", 1)
					case "malformed":
						args = `{"changes":[]}`
					case "unresolved":
						args = strings.Replace(args, "[]", `["private-raw-text"]`, 1)
					}
					if tc.name == "badsource" {
						args = strings.Replace(args, "500个牛皮纸袋", "private-raw-text", 1)
					}
				}
				var choice struct {
					Type     string
					Function struct{ Name string }
				}
				if !liveQuote && n == 3 {
					last := params.Messages[len(params.Messages)-1]
					if last.Role != "tool" || last.ID != "c2" || !bytes.Contains(last.Content, []byte("propose")) || bytes.Contains(last.Content, []byte("private-raw-text")) {
						t.Fatal("correction did not refer to the rejected tool call safely")
					}
				}
				if liveQuote {
					if string(params.Choice) != `"required"` {
						t.Fatal("business inquiry should be free to choose a tool")
					}
				} else if json.Unmarshal(params.Choice, &choice) != nil || choice.Type != "function" || choice.Function.Name != tool {
					t.Errorf("request %d did not ask for %s", n, tool)
				}
				res := fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","id":"c%d","function":{"name":"%s","arguments":%q}}]}}]}`, n, tool, args)
				if n >= 2 && tc.name == "text" {
					res = `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"private-raw-text"}}]}`
				}
				if n >= 2 && tc.name == "incomplete" {
					res = `{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":null}}]}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(res))}, nil
			})
			data := a.call("deepseek", map[string]any{"key": "unusable-test-token", "enable": true}, 200)
			var got struct {
				Active bool
				Last   struct {
					Passed   bool
					Code     string
					Retry    string
					Requests int
					Tools    []string
				}
			}
			if json.Unmarshal(data, &got) != nil || bytes.Contains(data, []byte("private-raw-text")) || bytes.Contains(data, []byte("unusable-test-token")) {
				t.Fatal("invalid or unredacted diagnostic")
			}
			if got.Active != (tc.expected == "") || got.Last.Passed != got.Active || got.Last.Code != tc.expected {
				t.Errorf("expected %q, got %s", tc.expected, data)
			}
			if got.Last.Requests != n || (got.Last.Retry != "") != (n == 3) {
				t.Fatal("inconsistent diagnostic report")
			}
			if n > 3 || tc.name == "correction" && n != 3 {
				t.Errorf("unexpected requests: %d", n)
			}
			if tc.name == "badqty" && (!strings.Contains(strings.Join(got.Last.Tools, ","), "propose")) {
				t.Fatal("rejected proposal missing from trace")
			}
			if tc.name == "success" {
				liveQuote = true
				body := map[string]any{"customerId": a.state().Customers[0].ID, "message": "请查一下商品目录，我要500个牛皮纸袋。"}
				gotQuote := decoded[domain.Result](t, a.call("analyze", body, 200))
				if gotQuote.Engine != "model" || gotQuote.Draft.Total != 100000 || n != 4 {
					t.Fatal("connected session failed to price a regular inquiry")
				}
			}
		})
	}
}
