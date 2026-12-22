package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var fixture = Config{CorpID: "wwTest", Secret: "example+secret&only", OpenKFID: "wk01"}

const okToken = `{"errcode":0,"access_token":"token+test&value","expires_in":7200}`

func service(t *testing.T, handler http.HandlerFunc) *client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	return newClient(server.URL+"/cgi-bin", server.Client())
}

// Common checks keep the test server on loopback and ensure secrets do not
// move from the token URL to the business endpoint or its payload.
func api(t *testing.T, endpoint string, response func(http.ResponseWriter, *http.Request)) *client {
	t.Helper()
	return service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cgi-bin/gettoken" {
			if r.Method != "GET" || r.URL.Query().Get("corpid") != fixture.CorpID || r.URL.Query().Get("corpsecret") != fixture.Secret {
				t.Error("incorrect token request")
			}
			fmt.Fprint(w, okToken)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/cgi-bin/kf/"+endpoint || r.URL.Query().Get("access_token") != "token+test&value" || len(r.URL.Query()) != 1 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Error("incorrect business request")
			w.WriteHeader(400)
			return
		}
		response(w, r)
	})
}

func TestValidationBeforeAnyTraffic(t *testing.T) {
	ctx := t.Context()
	if raw, err := json.Marshal(fixture); err != nil || strings.Contains(string(raw), "secret") {
		t.Fatal("secret must not be serialized")
	}
	invalid := fixture
	invalid.Secret = "bad\nhost"
	if err := invalid.Validate(); err == nil {
		t.Fatal("accepted malformed credentials")
	}
	if _, _, err := invalid.Fetch(ctx, "", 1); err == nil {
		t.Fatal("no validation on Fetch")
	}
	if err := invalid.Send(ctx, "customer", "hi", "id"); err == nil {
		t.Fatal("no validation on Send")
	}
	if platform.base != "https://qyapi.weixin.qq.com/cgi-bin" || platform.http.Timeout <= 0 {
		t.Fatal("wrong platform policy")
	}
	server := service(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected network request") })
	for _, test := range []struct {
		cursor string
		count  int
	}{{"", 0}, {"", -1}, {"", 1001}, {strings.Repeat("x", 65), 5}} {
		if _, next, err := server.fetch(ctx, fixture, test.cursor, test.count); err == nil || next != test.cursor {
			t.Fatal("invalid request accepted")
		}
	}
	for _, test := range []struct{ to, body, id string }{
		{"", "a", "1"}, {"user", "\t", "2"}, {"user", "a", ""}, {"user", string([]byte{255}), "4"}, {"user", strings.Repeat("纸", 683), "5"}, {"user", "a\x00b", "6"},
	} {
		if err := server.send(ctx, fixture, test.to, test.body, test.id); err == nil || errors.Is(err, ErrSendUnknown) {
			t.Fatal("invalid send accepted")
		}
	}
}

func TestFetchScopedTextPagination(t *testing.T) {
	var n atomic.Int32
	server := api(t, "sync_msg", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		i := n.Add(1)
		if req["open_kfid"] != "wk01" || req["token"] != nil || req["cursor"] != []any{nil, "c1", "c2"}[i-1] || req["limit"] != []float64{5, 5, 4}[i-1] {
			t.Error("incorrect pagination parameters")
		}
		switch i {
		case 1:
			fmt.Fprint(w, `{"errcode":0,"next_cursor":"c1","has_more":1,"msg_list":[]}`)
		case 2:
			fmt.Fprint(w, `{"errcode":0,"next_cursor":"c2","has_more":1,"msg_list":[
   {"msgid":"c","open_kfid":"wk02","origin":3,"msgtype":"text","text":{"content":"other account"}},
   {"msgid":"a","open_kfid":"wk01","origin":5,"msgtype":"text","text":{"content":"staff"}},
   {"msgtype":"event","origin":4},
   {"open_kfid":"wk01","origin":3,"msgtype":"image"},
   {"msgid":"a","open_kfid":"wk01","external_userid":"wm01","send_time":1760000000,"origin":3,"msgtype":"text","text":{"content":"小纸袋"}}]}`)
		case 3:
			fmt.Fprint(w, `{"errcode":0,"next_cursor":"c3","has_more":0,"msg_list":[
   {"msgid":"a","open_kfid":"wk01","external_userid":"wm01","send_time":1760000000,"origin":3,"msgtype":"text","text":{"content":"小纸袋"}},
   {"msgid":"c","open_kfid":"wk01","external_userid":"wm02","send_time":1760000001,"origin":3,"msgtype":"text","text":{"content":"礼盒"}}]}`)
		}
	})
	items, next, err := server.fetch(t.Context(), fixture, "", 5)
	want := []Item{{"a", "wm01", "小纸袋", 1760000000}, {"c", "wm02", "礼盒", 1760000001}}
	if err != nil || next != "c3" || !reflect.DeepEqual(items, want) || n.Load() != 3 {
		t.Fatalf("items=%v next=%s err=%v", items, next, err)
	}
}

func TestFetchWatermark(t *testing.T) {
	first := `{"errcode":0,"next_cursor":"c1","has_more":1,"msg_list":[{"msgid":"a","open_kfid":"wk01","external_userid":"wm01","send_time":1760000000,"origin":3,"msgtype":"text","text":{"content":"请报价"}}]}`
	for _, bad := range []string{
		`{"errcode":45009,"errmsg":"do not expose"}`,
		`{"errcode":0,"next_cursor":"original","has_more":1}`,
		`{"errcode":0,"next_cursor":"c1","has_more":1}`,
		`{"errcode":0,"next_cursor":"c2","has_more":2}`,
		`{"errcode":0,"has_more":1}`, `{"errcode":0}`, `{"has_more":0}`, `null`, `{} {}`,
		`{"errcode":0,"has_more":0,"next_cursor":"c2","msg_list":[{"msgtype":"text","open_kfid":"wk01","origin":3}]}`,
	} {
		var count atomic.Int32
		server := api(t, "sync_msg", func(w http.ResponseWriter, r *http.Request) {
			if count.Add(1) == 1 {
				fmt.Fprint(w, first)
			} else {
				fmt.Fprint(w, bad)
			}
		})
		items, next, err := server.fetch(t.Context(), fixture, "original", 2)
		if err == nil || len(items) != 0 || next != "original" || count.Load() != 2 || strings.Contains(err.Error(), "do not expose") {
			t.Fatalf("partial read accepted: %v %s %v", items, next, err)
		}
	}
	var calls atomic.Int32
	capped := api(t, "sync_msg", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"errcode":0,"next_cursor":"c%d","has_more":1}`, calls.Add(1))
	})
	items, next, err := capped.fetch(t.Context(), fixture, "", 20)
	if err != nil || len(items) != 0 || next != "c4" || calls.Load() != 4 {
		t.Fatalf("ignored budget: %v %s %v", items, next, err)
	}
	full := api(t, "sync_msg", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, first) })
	items, next, err = full.fetch(t.Context(), fixture, "", 1)
	if err != nil || next != "c1" || len(items) != 1 {
		t.Fatalf("batch boundary: %v %s %v", items, next, err)
	}
	idle := api(t, "sync_msg", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"errcode":0,"has_more":0}`) })
	items, next, err = idle.fetch(t.Context(), fixture, "original", 2)
	if err != nil || len(items) != 0 || next != "original" {
		t.Fatal("empty result must not erase prior cursor")
	}
}

func TestSendCredentialRefreshAndStableID(t *testing.T) {
	var tokens, posts atomic.Int32
	ids := make(chan string, 5)
	body := strings.Repeat("纸", 682) + "OK"
	server := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cgi-bin/gettoken" {
			fmt.Fprintf(w, `{"errcode":0,"access_token":"credential%d","expires_in":7200}`, tokens.Add(1))
			return
		}
		var msg struct {
			To      string  `json:"touser"`
			Account string  `json:"open_kfid"`
			ID      string  `json:"msgid"`
			Kind    string  `json:"msgtype"`
			Text    content `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		if msg.To != "wm01" || msg.Account != fixture.OpenKFID || msg.Kind != "text" || msg.Text.Content != body || r.URL.Path != "/cgi-bin/kf/send_msg" {
			t.Error("send payload changed")
		}
		ids <- msg.ID
		switch posts.Add(1) {
		case 1:
			if r.URL.Query().Get("access_token") != "credential1" {
				t.Error("missing first token")
			}
			fmt.Fprint(w, `{"errcode":42001}`)
		default:
			if r.URL.Query().Get("access_token") != "credential2" {
				t.Error("credential was not refreshed exactly once")
			}
			fmt.Fprintf(w, `{"errcode":0,"msgid":%q}`, msg.ID)
		}
	})
	for _, id := range []string{"qf:send:example:1", "qf:send:example:2", "order-123_A"} {
		if err := server.send(t.Context(), fixture, "wm01", body, id); err != nil {
			t.Fatal(err)
		}
	}
	if posts.Load() != 4 || tokens.Load() != 2 {
		t.Fatal("unexpected retry or cache behavior")
	}
	id1, id2, id3, id4 := <-ids, <-ids, <-ids, <-ids
	if len(id1) != 32 || !platformID.MatchString(id1) || id1 != id2 || id2 == id3 || id4 != "order-123_A" {
		t.Fatal("unstable msgid")
	}
}

func TestSendIndeterminateAndExplicitDenial(t *testing.T) {
	for _, tc := range []struct {
		httpCode int
		raw      string
		unknown  bool
		calls    int32
	}{
		{200, `{"errcode":95033}`, true, 1},
		{200, `{"errcode":95018,"errmsg":"private input"}`, false, 1},
		{200, `{"errcode":40014,"errmsg":"private input"}`, false, 2},
		{200, `{"errcode":0,"msgid":"wrong"}`, true, 1},
		{200, `{"errcode":0}`, true, 1},
		{200, `{}`, true, 1},
		{200, `{`, true, 1},
		{502, `private input`, true, 1},
	} {
		var count atomic.Int32
		server := api(t, "send_msg", func(w http.ResponseWriter, r *http.Request) {
			count.Add(1)
			w.WriteHeader(tc.httpCode)
			fmt.Fprint(w, tc.raw)
		})
		err := server.send(t.Context(), fixture, "wm01", "private input", "send_1")
		if err == nil || errors.Is(err, ErrSendUnknown) != tc.unknown || count.Load() != tc.calls {
			t.Fatalf("unexpected retry or status: %v for %s", err, tc.raw)
		}
		for _, secret := range []string{"private input", "wm01", "token+test", "example+secret", "access_token="} {
			if strings.Contains(err.Error(), secret) {
				t.Fatal("sensitive adapter error")
			}
		}
	}
}

func TestNoRedirectOrCredentialLeak(t *testing.T) {
	var calls atomic.Int32
	server := service(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/private", http.StatusTemporaryRedirect)
	})
	if err := server.send(t.Context(), fixture, "wm01", "hi", "id"); err == nil || errors.Is(err, ErrSendUnknown) || calls.Load() != 1 {
		t.Fatalf("followed auth redirect: %v", err)
	}
	broken := httptest.NewTLSServer(http.NotFoundHandler())
	down := newClient(broken.URL, broken.Client())
	broken.Close()
	_, _, err := down.fetch(t.Context(), fixture, "", 2)
	if err == nil || strings.Contains(err.Error(), "example") || strings.Contains(err.Error(), "corpid") || strings.Contains(err.Error(), broken.URL) {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestTokenConcurrencyIsolationAndCancellation(t *testing.T) {
	var calls atomic.Int32
	start, release := make(chan struct{}), make(chan struct{})
	server := service(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(start)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprint(w, okToken)
	})
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := server.access(t.Context(), fixture, ""); err != nil {
				t.Error(err)
			}
		}()
	}
	select {
	case <-start:
	case <-time.After(3 * time.Second):
		t.Fatal("token call did not start")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := server.access(ctx, fixture, "")
	close(release)
	wg.Wait()
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("refresh not coordinated: %v calls=%d", err, calls.Load())
	}
	duplicate := fixture
	duplicate.OpenKFID = "wk02"
	if _, err := server.access(t.Context(), duplicate, ""); err != nil || calls.Load() != 1 {
		t.Fatal("did not reuse credential for same application")
	}
	duplicate.Secret = "rotated"
	if _, err := server.access(t.Context(), duplicate, ""); err != nil || calls.Load() != 2 {
		t.Fatal("mixed two application credentials")
	}
	duplicate.CorpID = "wwOther"
	if _, err := server.access(t.Context(), duplicate, ""); err != nil || calls.Load() != 3 {
		t.Fatal("mixed two enterprises")
	}
	server.mu.Lock()
	for _, cached := range server.tokens {
		cached.expires = time.Now().Add(-time.Minute)
	}
	server.mu.Unlock()
	if _, err := server.access(t.Context(), duplicate, ""); err != nil || calls.Load() != 4 {
		t.Fatal("failed to replace expired token")
	}
}
