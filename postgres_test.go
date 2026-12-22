//go:build windows

package main

import (
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"quoteflow/internal/domain"
)

// Set QUOTEFLOW_TEST_PG_BIN to a local Windows PostgreSQL bin directory.
// This test never takes a database URL and can only use a new private cluster.
func TestPostgresIsolatedWorkspace(t *testing.T) {
	bin := os.Getenv("QUOTEFLOW_TEST_PG_BIN")
	if bin == "" {
		t.Skip("set QUOTEFLOW_TEST_PG_BIN to launch a disposable PostgreSQL cluster")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("use the absolute path to PostgreSQL bin")
	}
	for _, k := range []string{"QUOTEFLOW_MODEL", "QUOTEFLOW_API_KEY", "QUOTEFLOW_BASE_URL", "QUOTEFLOW_DATABASE_URL"} {
		t.Setenv(k, "")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(cwd, ".tools")
	if err = os.MkdirAll(tools, 0700); err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(tools); err != nil || !strings.EqualFold(real, tools) {
		t.Fatal("use a local non-linked project directory")
	}
	t.Setenv("TMP", tools)
	t.Setenv("TEMP", tools)
	dir := t.TempDir()
	if rel, err := filepath.Rel(tools, dir); err != nil || rel == "." || !filepath.IsLocal(rel) {
		t.Fatal("expected an isolated temporary folder under .tools")
	}
	data := filepath.Join(dir, "cluster")
	password := authToken(24)
	user := id("qftest")
	pwfile := filepath.Join(dir, "password.tmp")
	if err = os.WriteFile(pwfile, []byte(password+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(tool string, args ...string) error {
		cmd := exec.Command(filepath.Join(bin, tool+".exe"), args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Dir = dir
		for _, name := range []string{"SystemRoot", "ComSpec", "PATH", "TMP", "TEMP", "USERPROFILE"} {
			cmd.Env = append(cmd.Env, name+"="+os.Getenv(name))
		}
		// Don't use CombinedOutput here. Windows postgres inherits pipe handles
		// from pg_ctl and prevents the reader from reaching EOF on startup.
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", tool, err)
		}
		return nil
	}
	if err = run("initdb", "-D", data, "--auth=scram-sha-256", "--locale=C", "-E", "UTF8", "--no-sync", "-U", user, "--pwfile="+pwfile); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(pwfile); err != nil {
		t.Fatal(err)
	}
	listen, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listen.Addr().(*net.TCPAddr).Port
	if err = listen.Close(); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		if _, err := os.Stat(filepath.Join(data, "postmaster.pid")); os.IsNotExist(err) {
			return
		}
		if err := run("pg_ctl", "-D", data, "-m", "fast", "-w", "-t", "20", "stop"); err != nil {
			if hard := run("pg_ctl", "-D", data, "-m", "immediate", "-w", "-t", "20", "stop"); hard != nil {
				t.Errorf("cluster stop failed: %v", hard)
			}
		}
	}
	t.Cleanup(stop)
	if err = run("pg_ctl", "-D", data, "-l", filepath.Join(dir, "postgres.log"), "-o", fmt.Sprintf("-h 127.0.0.1 -p %d", port), "-w", "-t", "20", "start"); err != nil {
		t.Fatal(err)
	}
	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=%s password=%s dbname=postgres sslmode=disable connect_timeout=5", port, user, password)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("disposable connection failed")
	}
	defer db.Close()
	var root, version string
	var empty bool
	err = db.QueryRow("SELECT current_setting('data_directory'),current_setting('server_version'), NOT EXISTS(SELECT 1 FROM pg_tables WHERE schemaname='public')").Scan(&root, &version, &empty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Clean(root), data) || !empty {
		t.Fatal("refusing to run outside a new empty cluster")
	}
	t.Log("verified empty local PostgreSQL", version)
	open := func() *Store {
		s, err := openStore(filepath.Join(dir, "unused.json"), dsn, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.db.Close() })
		return s
	}
	s := open()
	assertJournal(t, s)
	if err = s.update(func(w *Workspace) error {
		w.Customers = []domain.Customer{{ID: "old-client", Name: "迁移客户"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f := &authFixture{T: t, handler: routes(s)}
	account := func(action, name, invite string) testAPI {
		in := testRegistration(name)
		in["invite"] = invite
		view, cookie := f.authCall(nil, action, in, 200)
		return testAPI{t, f.handler, cookie, view.User.ID}
	}
	first := account("/register", "first-owner", "")
	owner := account("/register", "new-owner", "")
	if len(first.state().Customers) != 1 || len(owner.state().Customers) != 0 {
		t.Fatal("legacy data leaked across accounts")
	}
	invite := decoded[accountView](t, owner.call("auth/invite", map[string]string{"role": "reviewer"}, 200)).Invite
	owner.call("customers", domain.Customer{Name: "新团队客户"}, 200)
	p := seed(true).Products[2]
	p.ID = ""
	owner.call("products", p, 200)
	w := owner.state()
	msg := decoded[inboxMessage](t, owner.call("messages", messageCommand{Action: "capture", Channel: "wechat", Text: "要一百个小号礼品盒白色的多少钱", CustomerID: w.Customers[0].ID}, 200))
	in := map[string]any{"customerId": w.Customers[0].ID, "message": msg.Text, "messageId": msg.ID, "messageRevision": msg.Revision}
	result := decoded[domain.Result](t, owner.call("analyze", in, 200))
	if result.Draft.Total != 52000 {
		t.Fatal("wrong quote total")
	}
	change := func(by testAPI, action string, q domain.Quote) domain.Quote {
		return decoded[domain.Quote](t, by.call("quotes", Change{Action: action, Quote: q, Acknowledge: true}, 200))
	}
	// Simulate a commit whose final journal entry was never delivered.
	// This cluster and schema are created solely for this test above.
	if _, err := s.db.Exec("DELETE FROM quoteflow_traces WHERE trace_id=$1", result.TraceID); err != nil {
		t.Fatal(err)
	}
	oldHandler := f.handler
	f.handler = routes(open())
	owner = account("/login", "new-owner", "")
	if len(recent(t, owner)) != 1 {
		t.Fatal("lost SQL inquiry checkpoint")
	}
	owner.call("inquiries/"+result.TraceID, nil, 200)
	recovered := readRecord(t, owner, result.TraceID)
	if !recovered.Recovered || !recovered.Committed || recovered.TotalFen != 52000 {
		t.Fatal("SQL pending trace was not restored", recovered)
	}
	if before := decoded[journalPage](t, owner.call("traces?operation=analyze", nil, 200)); before.Total != 1 || before.PendingTraces != 0 {
		t.Fatal("SQL repair duplicated")
	}
	f.handler = oldHandler
	owner = account("/login", "new-owner", "")
	q := decoded[domain.Quote](t, owner.call("quotes", Change{Action: "save", Quote: result.Draft, SourceTraceID: result.TraceID}, 200))
	if len(recent(t, owner)) != 0 {
		t.Fatal("saved SQL turn remains open")
	}
	q = change(owner, "submit", q)
	owner.call("quotes", Change{Action: "approve", Quote: q, Acknowledge: true}, 403)
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.handler = routes(open())
	testAPI{t, f.handler, owner.cookie, owner.userID}.call("state", nil, 401)
	reviewer := account("/register", "second-check", invite)
	q = change(reviewer, "approve", reviewer.state().Quotes[0])
	owner = account("/login", "new-owner", "")
	q = change(owner, "sent", q)
	if q.Status != "sent" || q.ReviewedBy != reviewer.userID || q.AuthorID != owner.userID {
		t.Fatal("approval ownership lost")
	}
	owner.call("quotes/"+q.ID+"/export", nil, 200)
	f.handler = routes(open())
	after := account("/login", "second-check", "").state()
	before := account("/login", "first-owner", "").state()
	if len(before.Customers) != 1 || before.Customers[0].Name != "迁移客户" || len(before.Quotes) != 0 ||
		len(after.Quotes) != 1 || after.Quotes[0].Status != "sent" || after.Quotes[0].Total != 52000 ||
		after.Quotes[0].ReviewedBy != reviewer.userID || after.Logs[0].ActorID != owner.userID {
		t.Fatal("account isolation or persisted audit trail failed")
	}
	t.Log("legacy isolation, independent approval, export, sent state, and audit trail verified across store reloads")
	// Reload between reservation, collection, shipping and settlement. Each phase
	// must use the server snapshot and preserve the links between technical runs.
	owner = account("/login", "new-owner", "")
	order := decoded[domain.Order](t, owner.call("orders", newOrder(q, 15600), 200))
	agreement := decoded[CollectionPlan](t, owner.call("receivables", collectionChange{OrderID: order.ID, OrderRevision: order.Revision, DepositDue: day(-1), FinalDue: day(3), Note: "private SQL collection"}, 200))
	if len(collectionPage(t, owner).Rows) != 2 || agreement.OwnerID != owner.userID {
		t.Fatal("SQL installment plan not created")
	}
	moveOrder := func(action string, amount int64, ref, tracking string) {
		f.handler = routes(open())
		owner = account("/login", "new-owner", "")
		cur := owner.state()
		if len(cur.Orders) != 1 || cur.Orders[0].TraceID != order.TraceID || cur.Orders[0].Paid != order.Paid {
			t.Fatal("SQL order state lost")
		}
		prev := order
		command := orderChange{Action: action, OrderID: order.ID, Revision: order.Revision, Amount: amount, Reference: ref, Tracking: tracking}
		order = decoded[domain.Order](t, owner.call("orders", command, 200))
		trace := readRecord(t, owner, order.TraceID)
		if trace.OrderID != order.ID || trace.ParentTraceID != prev.TraceID || !trace.Committed {
			t.Fatal("broken SQL order trace")
		}
	}
	moveOrder("receive", 15600, "fixture-deposit", "")
	f.handler = routes(open())
	reviewer = account("/login", "second-check", "")
	bank := collectionPage(t, reviewer)
	if len(bank.Rows) != 1 || bank.Rows[0].Kind != "尾款" || bank.Rows[0].Amount != 36400 || bank.Rows[0].Plan.TraceID != agreement.TraceID || bank.Rows[0].Plan.Note != "private SQL collection" || bank.Rows[0].Status != "未到期" {
		t.Fatal("SQL receivable did not survive restart")
	}
	reviewer.call(statementLink(bank, order.CustomerID, "未到期", ""), nil, 200)
	first = account("/login", "first-owner", "")
	if len(collectionPage(t, first).Rows) > 0 || len(first.state().CollectionPlans) > 0 {
		t.Fatal("SQL receivable team leak")
	}
	t.Log("SQL installment dates, collection balance, scoped export and team isolation verified after reopen")
	moveOrder("ship", 0, "", "fixture-delivery")
	moveOrder("receive", 36400, "fixture-balance", "")
	f.handler = routes(open())
	reviewer = account("/login", "second-check", "")
	after = reviewer.state()
	if order.Status != "completed" || after.Orders[0].Paid != 52000 || after.Products[0].Reserved != 0 || after.Products[0].Stock != p.Stock-100 {
		t.Fatal("incorrect SQL fulfillment")
	}
	if len(after.Messages) != 1 || after.Messages[0].QuoteID != q.ID || after.Messages[0].AnalysisID != result.TraceID {
		t.Fatal("SQL inbox linkage did not survive restart")
	}
	if view := decoded[journalPage](t, reviewer.call("traces?query="+msg.ID, nil, 200)); view.Total < 3 {
		t.Fatal("SQL inbox trace search", view.Total)
	}
	ledger := decoded[stockPage](t, reviewer.call("stock/"+after.Products[0].ID, nil, 200))
	if ledger.Total != 3 || len(ledger.Items) != 3 || ledger.Items[0].Action != "ship" || ledger.Items[1].Action != "reserve" || ledger.Items[0].OrderID != order.ID || ledger.Items[2].Action != "catalog" {
		t.Fatalf("SQL stock history mismatch: %+v", ledger)
	}
	if len(collectionPage(t, reviewer).Rows) > 0 {
		t.Fatal("settled SQL receivable visible")
	}
	if view := decoded[journalPage](t, reviewer.call("traces?query="+order.ID, nil, 200)); view.Total != 5 {
		t.Fatal("SQL order trace search", view.Total)
	}
	first = account("/login", "first-owner", "")
	if len(first.state().Orders) != 0 || len(first.state().Messages) != 0 {
		t.Fatal("order crossed teams")
	}
	first.call("traces/"+order.TraceID, nil, 404)
	t.Log("SQL order deposit, shipment, balance, lineage, search and isolation verified")
}
