package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testDesktopToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestDesktopRejectsInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "workspace.json")
	for _, token := range []string{"", testDesktopToken[:63], testDesktopToken + "0", strings.ToUpper(testDesktopToken), strings.Repeat("z", 64), " " + testDesktopToken} {
		t.Setenv("QUOTEFLOW_DATA", data)
		t.Setenv("QUOTEFLOW_DESKTOP_TOKEN", token)
		var out bytes.Buffer
		if err := runDesktop(strings.NewReader(""), &out); err == nil || out.Len() != 0 || (token != "" && strings.Contains(err.Error(), token)) {
			t.Fatal("invalid launch exposed a token or published readiness")
		}
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("invalid token opened a workspace")
	}
	t.Chdir(dir)
	for _, path := range []string{"", "relative/workspace.json"} {
		t.Setenv("QUOTEFLOW_DESKTOP_TOKEN", testDesktopToken)
		t.Setenv("QUOTEFLOW_DATA", path)
		if err := runDesktop(strings.NewReader(""), io.Discard); err == nil {
			t.Fatal("missing or relative path accepted")
		}
	}
}

func TestDesktopGuard(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-QuoteFlow-Desktop") != "" {
			t.Fatal("desktop token reached application handler")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := desktopGuard(testDesktopToken, next)
	for _, headers := range [][]string{nil, {""}, {"invalid"}, {testDesktopToken[:63] + "0"}, {testDesktopToken, testDesktopToken}, {testDesktopToken}} {
		req := httptest.NewRequest("GET", "http://127.0.0.1/api/health", nil)
		for _, v := range headers {
			req.Header.Add("X-QuoteFlow-Desktop", v)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		want := 403
		if len(headers) == 1 && headers[0] == testDesktopToken {
			want = 204
		}
		if res.Code != want || strings.Contains(res.Body.String(), testDesktopToken) {
			t.Fatalf("unexpected guard status %d", res.Code)
		}
	}
}

// Exercise the actual main entry and its pipe protocol from a disposable
// directory. All sockets use loopback, and the child has no provider settings.
func TestDesktopHost(t *testing.T) {
	if os.Getenv("QUOTEFLOW_TEST_DESKTOP_CHILD") == "1" {
		main()
		os.Exit(0)
	}
	dir := t.TempDir()
	dist := filepath.Join(dir, "web", "dist")
	if err := os.MkdirAll(filepath.Join(dist, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "logo.svg", "assets/app.js"} {
		if err := os.WriteFile(filepath.Join(dist, name), []byte("test-only"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDesktopHost$")
	cmd.Dir = dir
	data := filepath.Join(dir, "data", "workspace.json")
	for _, name := range []string{"SystemRoot", "PATH", "TEMP", "TMP", "USERPROFILE"} {
		cmd.Env = append(cmd.Env, name+"="+os.Getenv(name))
	}
	cmd.Env = append(cmd.Env, "QUOTEFLOW_TEST_DESKTOP_CHILD=1", "QUOTEFLOW_DESKTOP=1", "QUOTEFLOW_DESKTOP_TOKEN="+testDesktopToken,
		"QUOTEFLOW_DATA="+data, "QUOTEFLOW_CONTAINER=1", "QUOTEFLOW_PORT=ignored", "QUOTEFLOW_DATABASE_URL=deliberately-invalid")
	var logs bytes.Buffer
	cmd.Stderr = &logs
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()
	stream := bufio.NewReader(stdout)
	line, err := stream.ReadString('\n')
	var ready struct {
		Port    int    `json:"port"`
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal([]byte(line), &ready) != nil || ready.Port < 1 || ready.Port > 65535 || ready.Version != appVersion ||
		line != fmt.Sprintf("{\"port\":%d,\"version\":%q}\n", ready.Port, appVersion) {
		t.Fatal("invalid desktop stdout handshake")
	}
	if _, err = os.Stat(data); err != nil {
		t.Fatal("workspace not initialized before handshake")
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	check := func(method, path string, authorized bool, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", ready.Port, path), strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if authorized {
			req.Header.Set("X-QuoteFlow-Desktop", testDesktopToken)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want || bytes.Contains(body, []byte(testDesktopToken)) || (!authorized && res.Header.Get("X-Trace-ID") != "") {
			t.Fatalf("unexpected response to %s %s: %d", method, path, res.StatusCode)
		}
		if path == "/api/health" && authorized {
			var health struct {
				Ready   bool   `json:"ready"`
				Version string `json:"version"`
			}
			if json.Unmarshal(body, &health) != nil || !health.Ready || health.Version != ready.Version {
				t.Fatal("health and launcher version disagree")
			}
		}
	}
	for _, path := range []string{"/", "/api/health", "/logo.svg", "/assets/app.js", "/api/state", "/api/health/", "/missing"} {
		check("GET", path, false, 403)
	}
	check("POST", "/api/auth/demo", false, 403)
	for _, path := range []string{"/", "/api/health", "/logo.svg", "/assets/app.js"} {
		check("GET", path, true, 200)
	}
	check("GET", "/api/state", true, 401)
	check("POST", "/api/auth/demo", true, 200)
	if err = stdin.Close(); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(stream)
	if err != nil || cmd.Wait() != nil || ctx.Err() != nil || len(rest) != 0 || !strings.Contains(logs.String(), "op=demo") || strings.Contains(logs.String(), testDesktopToken) {
		t.Fatal("desktop shutdown, log isolation or stdout framing failed")
	}
	err = filepath.WalkDir(filepath.Dir(data), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if bytes.Contains(b, []byte(testDesktopToken)) {
			t.Fatal("desktop token persisted in application storage")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDesktopBrokenLaunchPipe(t *testing.T) {
	input, parent := io.Pipe()
	defer input.Close()
	defer parent.Close()
	child, output := io.Pipe()
	_ = child.Close()
	defer output.Close()
	if err := serveDesktop(input, output, http.NotFoundHandler()); err == nil {
		t.Fatal("host continued without a working readiness pipe")
	}
}

func TestDesktopShutdownCancelsRequests(t *testing.T) {
	input, parent := io.Pipe()
	defer parent.Close()
	defer input.Close()
	output, ready := io.Pipe()
	defer output.Close()
	defer ready.Close()
	started, cancelled := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(cancelled)
		w.WriteHeader(499)
	})
	done := make(chan error, 1)
	go func() {
		err := serveDesktop(input, ready, handler)
		_ = ready.CloseWithError(err)
		done <- err
	}()
	var addr struct {
		Port int `json:"port"`
	}
	if err := json.NewDecoder(output).Decode(&addr); err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	requestDone := make(chan error, 1)
	go func() {
		res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", addr.Port))
		if err == nil {
			res.Body.Close()
		}
		requestDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not start")
	}
	_ = parent.CloseWithError(io.ErrClosedPipe)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("host stuck after parent pipe closed")
	}
	select {
	case <-cancelled:
	default:
		t.Fatal("in-flight request survived the desktop host")
	}
	if err := <-requestDone; err != nil {
		t.Fatal("graceful drain failed", err)
	}
}
