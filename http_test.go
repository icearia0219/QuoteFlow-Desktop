package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"quoteflow/internal/domain"
	"quoteflow/internal/sheets"
)

type testAPI struct {
	t       *testing.T
	handler http.Handler
	cookie  *http.Cookie
	userID  string
}

func localAPI(t *testing.T) testAPI {
	t.Helper()
	for _, key := range []string{"QUOTEFLOW_MODEL", "QUOTEFLOW_BASE_URL", "QUOTEFLOW_API_KEY"} {
		t.Setenv(key, "")
	}
	s, err := openStore(filepath.Join(t.TempDir(), "workspace.json"), "", true)
	if err != nil {
		t.Fatal(err)
	}
	return demoAPI(t, routes(s))
}

func demoAPI(t *testing.T, h http.Handler) testAPI {
	t.Helper()
	req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/auth/demo", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("demo: %d %s", out.Code, out.Body.String())
	}
	m := decoded[struct{ User Member }](t, out.Body.Bytes()).User
	cookies := out.Result().Cookies()
	return testAPI{t, h, cookies[len(cookies)-1], m.ID}
}

func (a testAPI) call(path string, body any, want int, rev ...int) []byte {
	a.t.Helper()
	const xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	method, typ := http.MethodPost, "application/json"
	var data []byte
	switch v := body.(type) {
	case nil:
		method = http.MethodGet
	case []byte:
		data, typ = v, xlsx
	default:
		var err error
		if data, err = json.Marshal(v); err != nil {
			a.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8787/api/"+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", typ)
	req.Header.Set("Origin", "http://127.0.0.1:8787")
	if a.cookie != nil {
		req.AddCookie(a.cookie)
		req.Header.Set("X-QuoteFlow-User", a.userID)
	}
	if len(rev) > 0 {
		req.Header.Set("X-Workspace-Revision", strconv.Itoa(rev[0]))
	}
	out := httptest.NewRecorder()
	a.handler.ServeHTTP(out, req)
	if out.Code != want {
		a.t.Fatalf("%s %s: want %d, got %d: %.300s", method, path, want, out.Code, out.Body.String())
	}
	if want == 200 && method == http.MethodGet && (strings.HasSuffix(path, ".xlsx") || strings.Contains(path, "/export")) {
		if out.Header().Get("Content-Type") != xlsx || !strings.HasSuffix(out.Header().Get("Content-Disposition"), ".xlsx") || !bytes.HasPrefix(out.Body.Bytes(), []byte("PK")) {
			a.t.Fatalf("expected downloadable xlsx for %s", path)
		}
	}
	return out.Body.Bytes()
}

func decoded[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (a testAPI) state() Workspace { return decoded[Workspace](a.t, a.call("state", nil, 200)) }

func TestHTTPCatalogPreviewAndCommit(t *testing.T) {
	api := localAPI(t)
	before := api.state()
	products, err := sheets.Import(api.call("catalog.xlsx", nil, 200))
	if err != nil || len(products) != len(before.Products) {
		t.Fatalf("bad catalog export: %v", err)
	}
	products[0].Stock++
	upload, err := sheets.Catalog(products[:1])
	if err != nil {
		t.Fatal(err)
	}
	preview := decoded[Workspace](t, api.call("catalog.xlsx?preview=1", upload, 200))
	if len(preview.Products) != 1 || preview.Products[0].Stock != products[0].Stock || !reflect.DeepEqual(api.state(), before) {
		t.Fatal("preview was inaccurate or wrote to storage")
	}
	api.call("catalog.xlsx", upload, 200, before.Revision)
	api.call("catalog.xlsx", upload, 409, before.Revision)
	api.call("catalog.xlsx", []byte("not a workbook"), 400)
	after := api.state()
	if after.Revision != before.Revision+1 || len(after.Products) != len(before.Products) || after.Products[0].Stock != products[0].Stock || after.Products[0].ID != before.Products[0].ID {
		t.Fatal("unexpected catalog commit")
	}
	template := api.call("inquiry.xlsx", nil, 200)
	inquiry := decoded[map[string]string](t, api.call("inquiry.xlsx", template, 200))
	if !strings.Contains(inquiry["message"], "牛皮纸袋 500个") {
		t.Fatal("inquiry template round trip failed")
	}
}

func TestHTTPAnalyzeReviewAndExport(t *testing.T) {
	api := localAPI(t)
	before := api.state()
	ask := func(msg string, current *domain.Quote) domain.Result {
		t.Helper()
		body := map[string]any{"message": msg, "customerId": before.Customers[0].ID, "current": current}
		return decoded[domain.Result](t, api.call("analyze", body, 200))
	}
	change := func(action string, q domain.Quote) domain.Quote {
		t.Helper()
		return decoded[domain.Quote](t, api.call("quotes", Change{Action: action, Quote: q}, 200))
	}
	first := ask("牛皮纸袋500个，再加200个白色礼品盒", nil)
	if first.Engine != "local" || len(first.Draft.Questions) != 1 || len(first.Trace) == 0 {
		t.Fatalf("expected clarification: %+v", first)
	}
	q := ask("大号", &first.Draft).Draft
	if len(q.Questions) != 0 || len(q.Items) != 2 || q.Total != 244000 || !reflect.DeepEqual(before.Quotes, api.state().Quotes) {
		t.Fatalf("bad clarification or unsolicited write: %+v", q)
	}
	q.Items[0].Standard++
	api.call("quotes", Change{Action: "save", Quote: q}, 400)
	q.Items[0].Standard--
	q.Total = 1
	saved := change("save", q)
	if saved.Total != 244000 {
		t.Fatal("server trusted supplied total")
	}
	path := "quotes/" + saved.ID + "/export?revision="
	api.call(path+strconv.Itoa(saved.Revision), nil, 400)
	approved := change("approve", change("submit", saved))
	api.call(path+strconv.Itoa(approved.Revision), nil, 200)
	api.call(path+strconv.Itoa(saved.Revision), nil, 409)
	simulated := ask("如果纸袋改成300个多少钱？", &approved)
	if simulated.Mode != "simulate" || simulated.Draft.Total != 216000 {
		t.Fatalf("bad simulation: %+v", simulated)
	}
	proposal := ask("纸袋改成300个，盒子先不要了。", &approved)
	w := api.state()
	_, current := w.quote(approved.ID)
	if proposal.Mode != "update" || !reflect.DeepEqual(current, approved) || len(w.History) != len(before.History) {
		t.Fatal("analysis replaced approved quote before explicit save")
	}
	updated := change("save", proposal.Draft)
	if updated.Version != 2 || updated.Total != 72000 || updated.Status != "draft" || !reflect.DeepEqual(api.state().History[0], approved) {
		t.Fatalf("incorrect revision: %+v", updated)
	}
	api.call("quotes", Change{Action: "sent", Quote: approved}, 409)
	api.call("analyze", map[string]any{"message": "改成200个", "customerId": approved.CustomerID, "current": approved}, 409)
}
