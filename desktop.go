package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const desktopHeader = "X-QuoteFlow-Desktop"

// Guard the complete HTTP handler, including static resources, redirects and
// unmatched routes. A rejected request never enters Gin or the trace journal.
func desktopGuard(token string, next http.Handler) http.Handler {
	secret := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(desktopHeader)
		r.Header.Del(desktopHeader)
		if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), secret) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Desktop startup is independent of the web server's port, container and
// database settings. Only the parent knows the ephemeral token and app path.
func runDesktop(parent io.Reader, output io.Writer) error {
	path := os.Getenv("QUOTEFLOW_DATA")
	token := os.Getenv("QUOTEFLOW_DESKTOP_TOKEN")
	_ = os.Unsetenv("QUOTEFLOW_DESKTOP_TOKEN")
	if !filepath.IsAbs(path) || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(token) {
		return errors.New("桌面服务配置无效，无法启动")
	}
	s, err := openStore(path, "", os.Getenv("QUOTEFLOW_EMPTY") != "1")
	if err != nil {
		return errors.New("无法打开桌面工作区，请检查本地数据目录")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	return serveDesktop(parent, output, desktopGuard(token, appRoutes(s, configuredChannels(), ctx)))
}

func serveDesktop(parent io.Reader, output io.Writer, handler http.Handler) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("无法启动桌面本地服务")
	}
	defer listener.Close()

	root, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := newHTTPServer(handler)
	server.BaseContext = func(net.Listener) context.Context { return root }
	server.DisableGeneralOptionsHandler = true
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()

	// stdout is a one-line protocol. All diagnostics use the normal stderr logger.
	ready := struct {
		Port    int    `json:"port"`
		Version string `json:"version"`
	}{listener.Addr().(*net.TCPAddr).Port, appVersion}
	if err := json.NewEncoder(output).Encode(ready); err != nil {
		cancel()
		_ = server.Close()
		<-finished
		return errors.New("无法向桌面窗口报告启动状态")
	}

	disconnected := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, parent)
		close(disconnected)
	}()
	select {
	case err := <-finished:
		return err
	case <-disconnected:
		// End any model request through its inherited context. Let handlers
		// finish their final writes before forcibly closing stalled connections.
		cancel()
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if err := server.Shutdown(ctx); err != nil {
			_ = server.Close()
		}
		if err := <-finished; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
