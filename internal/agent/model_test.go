package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"quoteflow/internal/domain"
)

func configureMock(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	service := httptest.NewServer(h)
	t.Cleanup(service.Close)
	t.Setenv("QUOTEFLOW_API_KEY", "test-only-secret")
	t.Setenv("QUOTEFLOW_BASE_URL", service.URL+"/v1/")
	t.Setenv("QUOTEFLOW_MODEL", "mock")
}

func respondTool(w http.ResponseWriter, step int, name string, args string) {
	call := object{"id": fmt.Sprintf("call_%d", step), "type": "function", "function": object{"name": name, "arguments": args}}
	_ = json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"role": "assistant", "tool_calls": []object{call}}}}})
}

func TestModelLoop(t *testing.T) {
	req := fixture(t)
	other := analyze(t, req, "抽屉礼盒500个").Draft
	other.CustomerID = "c-other"
	own := analyze(t, req, "纸袋500个").Draft
	req.History = []domain.Quote{other, own}
	var requests atomic.Int32
	configureMock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-only-secret" {
			t.Error("wrong endpoint or authentication")
		}
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		if has(body, "抽屉礼盒", "private", "confidential", "木禾生活", "test-only-secret") {
			t.Error("unnecessary contact, history or key in model payload")
		}
		switch n := requests.Add(1); n {
		case 1:
			respondTool(w, 1, "previous_quotes", "{}")
		case 2:
			if !has(body, "BG-01") {
				t.Error("expected own history")
			}
			respondTool(w, 2, "search_products", "{\"query\":\"纸袋\"}")
		case 3:
			if !has(body, "手提纸袋") {
				t.Error("missing catalog evidence")
			}
			respondTool(w, 3, "propose", "{\"changes\":[{\"sku\":\"BG-01\",\"action\":\"set\",\"qty\":300,\"evidence\":\"来300个纸袋\"}],\"questions\":[]}")
		default:
			t.Errorf("too many requests: %d", n)
		}
	})
	result := analyze(t, req, "上次那种来300个纸袋")
	if result.Engine != "model" || len(result.Draft.Items) != 1 || result.Draft.Total != 72000 || requests.Load() != 3 {
		t.Errorf("%+v", result)
	}
}

func TestInvalidResponsesFallBack(t *testing.T) {
	for _, failure := range []string{"http", "nontool", "unknown", "unseen", "loop", "bad-quantity", "price", "approval", "missing-source", "duplicate", "garbage"} {
		t.Run(failure, func(t *testing.T) {
			req := fixture(t)
			var requests atomic.Int32
			configureMock(t, func(w http.ResponseWriter, r *http.Request) {
				n := int(requests.Add(1))
				switch failure {
				case "http":
					http.Error(w, "test-only-secret", http.StatusServiceUnavailable)
					return
				case "nontool":
					_, _ = io.WriteString(w, "{\"choices\":[{\"message\":{\"role\":\"assistant\",\"content\":\"test-only-secret\"}}]}")
					return
				case "unknown":
					respondTool(w, n, "approve", "{}")
					return
				case "loop":
					respondTool(w, n, "previous_quotes", "{}")
					return
				}
				if n == 1 && failure != "unseen" {
					respondTool(w, n, "search_products", "{\"query\":\"纸袋\"}")
					return
				}
				row := object{"action": "set", "sku": "BG-01", "qty": 500, "evidence": "500个纸袋"}
				rows := []object{row}
				switch failure {
				case "bad-quantity":
					row["qty"] = 900
				case "price":
					row["unit_price_fen"] = 1
				case "approval":
					row["status"] = "approved"
				case "missing-source":
					row["evidence"] = "1000个"
				case "duplicate":
					rows = append(rows, row)
				}
				args, _ := json.Marshal(object{"changes": rows, "questions": []string{}})
				if failure == "garbage" {
					args = append(args, []byte("unexpected suffix")...)
				}
				respondTool(w, n, "propose", string(args))
			})
			result := analyze(t, req, "来500个纸袋")
			b, _ := json.Marshal(result)
			if has(string(b), "test-only-secret") {
				t.Fatal("raw service error or model key disclosed")
			}
			if result.Engine != "local" || result.Draft.Total != 100000 || result.Draft.Status != "draft" || !has(string(b), "模型回退") || requests.Load() > 5 {
				t.Errorf("%+v requests=%d", result, requests.Load())
			}
		})
	}
}

func TestCanceledAnalysis(t *testing.T) {
	req := fixture(t)
	req.Message = "300个纸袋"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Analyze(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel not propagated: %v", err)
	}
}

func TestContextStopsPendingRequest(t *testing.T) {
	req := fixture(t)
	req.Message = "300个纸袋"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	configureMock(t, func(w http.ResponseWriter, r *http.Request) { cancel() })
	if _, err := Analyze(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel not propagated: %v", err)
	}
}

func TestPartialConfigurationDisablesProvider(t *testing.T) {
	req := fixture(t)
	t.Setenv("QUOTEFLOW_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("QUOTEFLOW_MODEL", "mock")
	got := analyze(t, req, "牛皮纸袋500个")
	if got.Engine != "local" || strings.Contains(got.Trace[0].Tool, "回退") {
		t.Error("model called without all three variables")
	}
}
