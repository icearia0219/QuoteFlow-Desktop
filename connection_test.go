package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeepSeekSessionIsPrivate(t *testing.T) {
	a := localAPI(t)
	const fake = "local-placeholder-do-not-send"
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	calls := 0
	http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.deepseek.com/chat/completions" || r.Header.Get("Authorization") != "Bearer "+fake {
			t.Fatal("unexpected probe destination or credentials")
		}
		text, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(text, []byte(fake)) || bytes.Contains(text, []byte("木禾生活")) || !bytes.Contains(text, []byte("deepseek-flash")) || !bytes.Contains(text, []byte("disabled")) {
			t.Fatal("unexpected probe body")
		}
		calls++
		tool, args := "search_products", `{"query":"牛皮纸袋"}`
		if calls%2 == 0 {
			tool = "propose"
			args = `{"changes":[{"sku":"BG-01","action":"set","qty":500,"evidence":"500个牛皮纸袋"}],"questions":[]}`
		}
		res := fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","id":"x%d","function":{"name":"%s","arguments":%q}}]}}]}`, calls, tool, args)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(res))}, nil
	})
	before := a.call("state", nil, 200)
	for _, enable := range []bool{false, true} {
		out := a.call("deepseek", map[string]any{"key": fake, "enable": enable}, 200)
		var status struct {
			Active bool
			Last   struct {
				Passed   bool
				Requests int
			}
		}
		if json.Unmarshal(out, &status) != nil || !status.Last.Passed || status.Last.Requests != 2 || status.Active != enable {
			t.Fatalf("incorrect model result: %s", out)
		}
		for _, b := range [][]byte{out, a.call("deepseek", nil, 200), a.call("state", nil, 200)} {
			if bytes.Contains(b, []byte(fake)) {
				t.Fatal("leak in session status")
			}
		}
		if !enable && !bytes.Equal(before, a.call("state", nil, 200)) {
			t.Fatal("test-only mode changed workspace")
		}
	}
	a.call("deepseek", map[string]any{"disconnect": true}, 200)
	if !bytes.Equal(before, a.call("state", nil, 200)) {
		t.Fatal("disconnect did not restore original mode")
	}
	http.DefaultTransport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(fake))}, nil
	})
	data := a.call("deepseek", map[string]any{"key": fake, "enable": true}, 200)
	if bytes.Contains(data, []byte(fake)) || !bytes.Contains(data, []byte(`"active":false`)) || !bytes.Contains(data, []byte(`"status":401`)) {
		t.Fatal("invalid credential must be rejected without disclosure")
	}
}
