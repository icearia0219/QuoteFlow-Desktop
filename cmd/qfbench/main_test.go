package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNearestRankAndErrorAccounting(t *testing.T) {
	rows := make([]sample, 20)
	for i := range rows {
		rows[i] = sample{latency: time.Duration(20-i) * time.Millisecond, trace: "private-id"}
	}
	rows[0].failure = "trace_readback"
	rows[1].failure = "quote"
	r := summarize("POST /api/analyze", 4, rows, 2*time.Second)
	if r.P50MS != 10 || r.P95MS != 19 || r.RequestsPerSecond != 10 || r.ErrorRate != 0.1 || r.Errors != 2 || r.TracesAfterRestart != 18 || r.Failures["quote"] != 1 {
		t.Fatalf("unexpected summary %+v", r)
	}
	b, err := json.Marshal(r)
	if err != nil || strings.Contains(string(b), "private-id") {
		t.Fatal("report leaked identifier")
	}
}

func TestFixedConcurrencyBudget(t *testing.T) {
	var active, peak, count atomic.Int32
	rows, elapsed := measure(21, 4, func() sample {
		n := active.Add(1)
		for prev := peak.Load(); n > prev && !peak.CompareAndSwap(prev, n); prev = peak.Load() {
		}
		time.Sleep(time.Millisecond)
		active.Add(-1)
		count.Add(1)
		return sample{}
	})
	if count.Load() != 21 || len(rows) != 21 || peak.Load() > 4 || elapsed < time.Millisecond {
		t.Fatalf("incorrect sampling count=%d peak=%d", count.Load(), peak.Load())
	}
}

func TestChildHasNoInheritedConfiguration(t *testing.T) {
	for _, name := range []string{"QUOTEFLOW_API_KEY", "QuoteFlow_data", "QUOTEFLOW_DATABASE_URL", "QUOTEFLOW_DESKTOP_TOKEN", "QUOTEFLOW_CONTAINER", "QUOTEFLOW_PORT", "HTTP_PROXY", "HTTPS_PROXY"} {
		t.Setenv(name, "must-not-inherit")
	}
	dir := t.TempDir()
	env := strings.Join(childEnv(dir, "synthetic"), "\n")
	if strings.Contains(env, "must-not-inherit") || strings.Count(env, "QUOTEFLOW_") != 3 || !strings.Contains(env, "QUOTEFLOW_DATA="+filepath.Join(dir, "demo.json")) || !strings.Contains(env, "QUOTEFLOW_DESKTOP_TOKEN=synthetic") {
		t.Fatal("unsafe process environment")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(t.Context(), exe, dir, 20); err == nil {
		t.Fatal("test runner must not execute an unrelated program")
	}
	for _, invalid := range []int{-1, 3, 101} {
		if _, err := run(t.Context(), "", dir, invalid); err == nil || !strings.Contains(err.Error(), "-n") {
			t.Fatal("accepted unsafe budget")
		}
	}
}

func fake(t *testing.T, h http.HandlerFunc) *session {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	s := newSession(srv.Listener.Addr().(*net.TCPAddr).Port, "local-app")
	s.user = "demo-id"
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

func TestFixtureAuthorizationAmountsAndPersistence(t *testing.T) {
	id := strings.Repeat("a", 32)
	var writes atomic.Int32
	s := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-QuoteFlow-Desktop") != "local-app" || r.Header.Get("X-QuoteFlow-User") != "demo-id" {
			t.Error("missing isolation headers")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/state":
			fmt.Fprint(w, `{"demo":true,"model":"","user":{"id":"demo-id","role":"demo","teamId":"demo"},"quotes":[{"id":"QT-1026","total":244000}]}`)
		case "POST /api/analyze":
			b, _ := io.ReadAll(r.Body)
			if string(b) != inquiry || r.Header.Get("Content-Type") != "application/json" {
				t.Error("unexpected inquiry")
			}
			n := writes.Add(1)
			w.Header().Set("X-Trace-ID", id)
			total := expectedFen
			sku := "BX-02"
			switch n {
			case 2:
				total++
			case 3:
				sku = "BX-01"
			case 4:
				w.Header().Set("X-Trace-ID", "not-the-returned-id")
			case 5:
				w.Header().Set("X-Trace-Storage", "failed")
			}
			fmt.Fprintf(w, `{"traceId":%q,"engine":"local","draft":{"items":[{"sku":%q,"qty":100,"price":520}],"total":%d}}`, id, sku, total)
		case "GET /api/traces/" + id:
			fmt.Fprintf(w, `{"id":%q,"operation":"analyze","status":"success","engine":"local","httpStatus":200,"totalFen":52000,"modelCalls":0,"spans":[{}]}`, id)
		default:
			w.WriteHeader(404)
		}
	})
	if r := s.state(t.Context()); r.failure != "" {
		t.Fatal(r.failure)
	}
	for i, f := range []string{"", "quote", "line_item", "trace_id", "trace_write"} {
		if r := s.analyze(t.Context()); r.failure != f {
			t.Errorf("response %d returned %s", i, r.failure)
		}
	}
	rows := []sample{{trace: id}, {trace: id}, {trace: strings.Repeat("b", 32)}, {failure: "quote"}}
	s.verify(t.Context(), rows)
	for i, f := range []string{"", "duplicate_trace", "trace_readback", "quote"} {
		if rows[i].failure != f {
			t.Errorf("trace %d expected %s, got %s", i, f, rows[i].failure)
		}
	}
}

func TestNeverFollowRedirectOrExposeResponse(t *testing.T) {
	var requests atomic.Int32
	s := fake(t, func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			http.Redirect(w, r, "/forbidden", 307)
		case 2:
			fmt.Fprint(w, `{"demo":true,"model":"unexpected"}`)
		default:
			w.WriteHeader(503)
			fmt.Fprint(w, "credential")
		}
	})
	for i, want := range []string{"http_307", "workspace", "http_503"} {
		if got := s.state(t.Context()); got.failure != want || int(requests.Load()) != i+1 {
			t.Fatalf("request %s: got %s", strconv.Itoa(i), got.failure)
		}
	}
}
