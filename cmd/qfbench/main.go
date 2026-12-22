// qfbench starts only a local QuoteFlow Go runtime, never an existing service.
// Each concurrency level gets fresh demo data. Latency includes the local HTTP
// round-trip, JSON decoding and assertions. Restarts and trace reads are untimed.
package main

import (
	"context"
	"crypto/rand"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	inquiry     = `{"customerId":"c01","message":"要一百个小号礼品盒白色的多少钱"}`
	expectedFen = 52000
)

var traceID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var versionID = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

type report struct {
	Suite            string    `json:"suite"`
	Version          string    `json:"version"`
	StartedAt        time.Time `json:"startedAt"`
	ExpectedTotalFen int       `json:"expectedTotalFen"`
	OK               bool      `json:"ok"`
	Cases            []result  `json:"cases"`
}

type result struct {
	Operation          string         `json:"operation"`
	Concurrency        int            `json:"concurrency"`
	Requests           int            `json:"requests"`
	RequestsPerSecond  float64        `json:"requestsPerSecond"`
	P50MS              float64        `json:"p50Ms"`
	P95MS              float64        `json:"p95Ms"`
	Errors             int            `json:"errors"`
	ErrorRate          float64        `json:"errorRate"`
	Failures           map[string]int `json:"failures,omitempty"`
	TracesAfterRestart int            `json:"tracesAfterRestart,omitempty"`
}

// Only internal classification labels are aggregated. Responses, request
// bodies, trace IDs, tokens, filenames and transport errors are never printed.
type sample struct {
	latency time.Duration
	trace   string
	failure string
}

func summarize(op string, workers int, samples []sample, elapsed time.Duration) result {
	r := result{Operation: op, Concurrency: workers, Requests: len(samples), Failures: map[string]int{}}
	latencies := make([]time.Duration, len(samples))
	for i, s := range samples {
		latencies[i] = s.latency
		if s.failure != "" {
			r.Failures[s.failure]++
			r.Errors++
		} else if s.trace != "" {
			r.TracesAfterRestart++
		}
	}
	slices.Sort(latencies)
	// Nearest-rank percentiles include failed attempts. Throughput uses the
	// entire batch wall time, not the sum of concurrent request durations.
	pct := func(n int) float64 {
		return float64(latencies[(len(samples)*n+99)/100-1].Round(time.Microsecond)) / float64(time.Millisecond)
	}
	r.P50MS, r.P95MS = pct(50), pct(95)
	r.RequestsPerSecond = math.Round(float64(r.Requests)*100/float64(max(elapsed, time.Nanosecond).Seconds())) / 100
	r.ErrorRate = float64(r.Errors) / float64(r.Requests)
	return r
}

func measure(n, workers int, task func() sample) ([]sample, time.Duration) {
	rows := make([]sample, n)
	var next atomic.Int32
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(workers)
	done.Add(workers)
	for range workers {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			for {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				t := time.Now()
				row := task()
				row.latency = time.Since(t)
				rows[i] = row
			}
		}()
	}
	ready.Wait()
	t := time.Now()
	close(start)
	done.Wait()
	return rows, time.Since(t)
}

type session struct {
	client            *http.Client
	base, token, user string
}

// Only the port supplied through our child process's stdout is accepted.
// Proxies and redirections are disabled, even when configured on the host.
func newSession(port int, token string) *session {
	jar, _ := cookiejar.New(nil)
	return &session{
		client: &http.Client{Timeout: 8 * time.Second, Jar: jar, Transport: &http.Transport{MaxIdleConnsPerHost: 4},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base: fmt.Sprintf("http://127.0.0.1:%d/api/", port), token: token,
	}
}

func (s *session) request(ctx context.Context, route, body string, out any) sample {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+route, strings.NewReader(body))
	if err != nil {
		return sample{failure: "request"}
	}
	req.Header.Set("X-QuoteFlow-Desktop", s.token)
	if s.user != "" {
		req.Header.Set("X-QuoteFlow-User", s.user)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return sample{failure: "transport"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return sample{failure: fmt.Sprintf("http_%d", resp.StatusCode)}
	}
	if resp.Header.Get("X-Trace-Storage") == "failed" {
		return sample{failure: "trace_write"}
	}
	const maxBody = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(raw) > maxBody || json.Unmarshal(raw, out) != nil {
		return sample{failure: "response"}
	}
	if route == "analyze" {
		return sample{trace: resp.Header.Get("X-Trace-ID")}
	}
	return sample{}
}

func (s *session) state(ctx context.Context) sample {
	var w struct {
		Demo   bool
		Model  *string
		User   struct{ ID, Role, TeamID string }
		Quotes []struct {
			ID    string
			Total int
		}
	}
	r := s.request(ctx, "state", "", &w)
	if r.failure != "" {
		return r
	}
	if !w.Demo || w.Model == nil || *w.Model != "" || w.User.ID != s.user || w.User.TeamID != "demo" || w.User.Role != "demo" {
		return sample{failure: "workspace"}
	}
	for _, q := range w.Quotes {
		if q.ID == "QT-1026" && q.Total == 244000 {
			return sample{}
		}
	}
	return sample{failure: "demo_quote"}
}

func (s *session) analyze(ctx context.Context) sample {
	var out struct {
		Engine, TraceID string
		Draft           struct {
			Total int
			Items []struct {
				SKU        string
				Qty, Price int
			}
		}
	}
	r := s.request(ctx, "analyze", inquiry, &out)
	if r.failure != "" {
		return r
	}
	if out.Engine != "local" || out.Draft.Total != expectedFen || len(out.Draft.Items) != 1 {
		return sample{failure: "quote"}
	}
	item := out.Draft.Items[0]
	if item.SKU != "BX-02" || item.Qty != 100 || item.Price != 520 {
		return sample{failure: "line_item"}
	}
	if !traceID.MatchString(r.trace) || out.TraceID != r.trace {
		return sample{failure: "trace_id"}
	}
	return r
}

func (s *session) verify(ctx context.Context, rows []sample) {
	seen := map[string]bool{}
	for i, item := range rows {
		if item.failure != "" {
			continue
		}
		if seen[item.trace] {
			rows[i].failure = "duplicate_trace"
			continue
		}
		seen[item.trace] = true
		var rec struct {
			ID, Operation, Status, Engine string
			TotalFen, HTTPStatus          int
			ModelCalls                    *int
			Spans                         []json.RawMessage
		}
		r := s.request(ctx, "traces/"+item.trace, "", &rec)
		if r.failure != "" || rec.ID != item.trace || rec.Operation != "analyze" || rec.Engine != "local" || rec.Status != "success" || rec.HTTPStatus != 200 || rec.TotalFen != expectedFen || rec.ModelCalls == nil || *rec.ModelCalls != 0 || len(rec.Spans) == 0 {
			rows[i].failure = "trace_readback"
		}
	}
}

func childEnv(dir, token string) []string {
	// No inherited QUOTEFLOW_ values, credentials, proxy or user profile.
	env := []string{"QUOTEFLOW_DESKTOP=1", "QUOTEFLOW_DESKTOP_TOKEN=" + token,
		"QUOTEFLOW_DATA=" + filepath.Join(dir, "demo.json"), "TEMP=" + dir, "TMP=" + dir, "TMPDIR=" + dir}
	for _, name := range []string{"SYSTEMROOT", "WINDIR", "SYSTEMDRIVE"} {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}

type executable struct{ file, root string }

// Desktop mode makes the runtime bind a fresh 127.0.0.1:0 listener and require
// a new bearer. Closing stdin requests graceful shutdown before dir cleanup.
func (exe executable) withRuntime(parent context.Context, dir string, version *string, fn func(*session)) (err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var nonce [32]byte
	rand.Read(nonce[:])
	token := hex.EncodeToString(nonce[:])
	cmd := exec.CommandContext(ctx, exe.file)
	cmd.Dir = exe.root
	cmd.Env = childEnv(dir, token)
	in, e := cmd.StdinPipe()
	if e != nil {
		return errors.New("无法配置测试进程输入")
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return errors.New("无法配置测试进程输出")
	}
	if cmd.Start() != nil {
		return errors.New("无法启动 QuoteFlow 测试实例")
	}
	defer func() {
		in.Close()
		kill := time.AfterFunc(5*time.Second, cancel)
		defer kill.Stop()
		if e := cmd.Wait(); e != nil && err == nil {
			err = errors.New("测试实例异常退出")
		}
	}()
	var hello struct {
		Port    int
		Version string
	}
	timeout := time.AfterFunc(15*time.Second, cancel)
	e = json.NewDecoder(io.LimitReader(out, 512)).Decode(&hello)
	timeout.Stop()
	if e != nil || hello.Port < 1 || hello.Port > 65535 || !versionID.MatchString(hello.Version) || (*version != "" && *version != hello.Version) {
		return errors.New("测试实例端口或版本握手失败")
	}
	*version = hello.Version
	s := newSession(hello.Port, token)
	defer s.client.CloseIdleConnections()
	var auth struct{ User struct{ ID, Role string } }
	if s.request(ctx, "auth/demo", "{}", &auth).failure != "" || auth.User.Role != "demo" || auth.User.ID == "" {
		return errors.New("演示登录失败")
	}
	s.user = auth.User.ID
	if s.state(ctx).failure != "" {
		return errors.New("演示数据或离线模式校验失败")
	}
	fn(s)
	return nil
}

func (exe executable) pair(ctx context.Context, rep *report, workers, n int) (err error) {
	dir, err := os.MkdirTemp("", "quoteflow-bench-")
	if err != nil {
		return errors.New("无法创建独立测试目录")
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			err = errors.New("临时测试目录清理失败")
		}
	}()
	var rows []sample
	var elapsed time.Duration
	err = exe.withRuntime(ctx, dir, &rep.Version, func(s *session) {
		reads, t := measure(n, workers, func() sample { return s.state(ctx) })
		rep.Cases = append(rep.Cases, summarize("GET /api/state", workers, reads, t))
		// Each concurrency group starts with the same seed and one untimed warm-up.
		s.analyze(ctx)
		rows, elapsed = measure(n, workers, func() sample { return s.analyze(ctx) })
	})
	if err != nil {
		return err
	}
	// A new session in a fresh process must still see every measured trace.
	if err = exe.withRuntime(ctx, dir, &rep.Version, func(s *session) { s.verify(ctx, rows) }); err != nil {
		return err
	}
	rep.Cases = append(rep.Cases, summarize("POST /api/analyze", workers, rows, elapsed))
	return nil
}

func run(ctx context.Context, file, root string, n int) (report, error) {
	var rep report
	if n < 4 || n > 100 {
		return rep, errors.New("-n 取值应为 4 到 100")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return rep, errors.New("请检查 -root 目录")
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	info, err := buildinfo.ReadFile(file)
	if err != nil || info.Path != "quoteflow" {
		return rep, errors.New("请通过 -exe 指定已编译的 QuoteFlow Go 服务程序")
	}
	exe := executable{file, root}
	rep = report{Suite: "local-demo-file-v1", StartedAt: time.Now().UTC(), ExpectedTotalFen: expectedFen, OK: true}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for _, workers := range []int{1, 4} {
		if err := exe.pair(ctx, &rep, workers, n); err != nil {
			return report{}, err
		}
	}
	for _, r := range rep.Cases {
		if r.Errors > 0 {
			rep.OK = false
		}
	}
	return rep, nil
}

func main() {
	file := flag.String("exe", "QuoteFlow.exe", "Go runtime path, absolute or relative to -root")
	root := flag.String("root", ".", "working directory for the isolated child")
	n := flag.Int("n", 20, "measured requests per operation and concurrency (4–100)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	rep, err := run(ctx, *file, *root, *n)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if enc.Encode(rep) != nil {
		os.Exit(2)
	}
	if !rep.OK {
		os.Exit(1)
	}
}
