// Package wecom implements the text subset of WeChat Customer Service for
// enterprise self-built applications. Only the server holds credentials.
package wecom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
	"unicode/utf8"
)

type Config struct {
	CorpID   string
	Secret   string `json:"-"`
	OpenKFID string
}

func opaque(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, ch := range s {
		if ch < '!' || ch > '~' {
			return false
		}
	}
	return true
}

func (c Config) Validate() error {
	if !opaque(c.CorpID, 128) || !opaque(c.Secret, 512) || !opaque(c.OpenKFID, 128) {
		return errors.New("请核对企业 ID、自建应用 Secret 和微信客服账号 ID，勿包含空格或换行")
	}
	return nil
}

// The API encodes secrets in query strings. Never expose URLs, remote error
// strings, response bodies or raw HTTP errors to traces or callers.
var (
	errProtocol    = errors.New("微信客服响应不完整，请核对平台状态")
	ErrSendUnknown = errors.New("微信客服受理结果不明，请核对会话记录，勿自动重发")
)

type apiError int

func (e apiError) Error() string {
	reason := "请在企业微信后台核对接口权限和请求限制"
	switch e {
	case 40013, 40001, 40014, 42001:
		reason = "请检查企业 ID 与已启用的自建应用密钥"
	case 60020:
		reason = "请在企业微信后台核对可信出口 IP"
	case 45009:
		reason = "拉取或发送过于频繁，请稍后再试"
	case 95004:
		reason = "请核对微信客服账号 ID 和所属企业"
	case 95001:
		reason = "已达到本轮回复上限，请等待客户再次发言"
	case 95002, 95031:
		reason = "已超出允许回复的时间，请等待客户再次发言"
	case 95013, 95018:
		reason = "当前会话状态不允许接口发送，请在企业微信核对接待状态"
	case 95033:
		reason = "客服消息编号已存在，请核对上一次提交结果"
	}
	return fmt.Sprintf("微信客服返回错误 %d，%s", int(e), reason)
}

// Only internal tests supply a different base URL and trusted TLS client.
var platform = newClient("https://qyapi.weixin.qq.com/cgi-bin", &http.Client{})

type client struct {
	base   string
	http   *http.Client
	mu     sync.Mutex
	tokens map[[32]byte]*token
}
type token struct {
	ready   chan struct{}
	value   string
	expires time.Time
}

func newClient(base string, h *http.Client) *client {
	h.Timeout = 10 * time.Second
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{base: base, http: h, tokens: make(map[[32]byte]*token)}
}

type response struct {
	Code      *int      `json:"errcode"`
	Access    string    `json:"access_token"`
	Lifetime  int64     `json:"expires_in"`
	Next      string    `json:"next_cursor"`
	More      *int      `json:"has_more"`
	Messages  []message `json:"msg_list"`
	MessageID string    `json:"msgid"`
}

func (p *client) request(ctx context.Context, path string, query url.Values, body []byte) (response, error) {
	method := http.MethodPost
	if body == nil {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path+"?"+query.Encode(), bytes.NewReader(body))
	if err != nil {
		return response{}, errProtocol
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	res, err := p.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		return response{}, errors.New("微信客服连接失败或超时，请检查网络")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return response{}, fmt.Errorf("微信客服服务异常，HTTP %d", res.StatusCode)
	}
	const maxResponse = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	var r response
	if err != nil || len(raw) > maxResponse || !utf8.Valid(raw) || json.Unmarshal(raw, &r) != nil || r.Code == nil {
		return response{}, errProtocol
	}
	if *r.Code != 0 {
		return response{}, apiError(*r.Code)
	}
	return r, nil
}

// Serialize refreshes for one application without blocking other tenants.
// Never use the plaintext Secret as a cache key. Invalidation is conditional
// so a late 42001 response cannot invalidate a replacement credential.
func (p *client) access(ctx context.Context, c Config, rejected string) (string, error) {
	k := sha256.Sum256([]byte(c.CorpID + "\x00" + c.Secret))
	for {
		p.mu.Lock()
		t := p.tokens[k]
		if t != nil && t.ready != nil {
			done := t.ready
			p.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		if t != nil && t.value != rejected && time.Now().Before(t.expires) {
			p.mu.Unlock()
			return t.value, nil
		}
		if len(p.tokens) >= 64 {
			for key, cached := range p.tokens {
				if cached.ready == nil {
					delete(p.tokens, key)
					break
				}
			}
		}
		t = &token{ready: make(chan struct{})}
		p.tokens[k] = t
		p.mu.Unlock()
		r, err := p.request(ctx, "/gettoken", url.Values{"corpid": {c.CorpID}, "corpsecret": {c.Secret}}, nil)
		if err == nil && (!opaque(r.Access, 512) || r.Lifetime <= 0) {
			err = errProtocol
		}
		p.mu.Lock()
		if err == nil {
			ttl := time.Duration(min(r.Lifetime, 7200)) * time.Second
			t.value = r.Access
			t.expires = time.Now().Add(ttl - min(time.Minute, ttl/10))
		} else {
			delete(p.tokens, k)
		}
		close(t.ready)
		t.ready = nil
		p.mu.Unlock()
		return t.value, err
	}
}

func (p *client) call(ctx context.Context, c Config, path string, payload any) (response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return response{}, errProtocol
	}
	var rejected string
	for {
		credential, err := p.access(ctx, c, rejected)
		if err != nil {
			return response{}, err
		}
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		r, err := p.request(ctx, path, url.Values{"access_token": {credential}}, body)
		if err == nil {
			return r, nil
		}
		var code apiError
		if errors.As(err, &code) {
			if rejected == "" && (code == 40014 || code == 42001) {
				rejected = credential
				continue
			}
			if code != 95033 {
				return response{}, err
			}
		}
		// Duplicate IDs also need reconciliation: they are not proof of delivery.
		if path == "/kf/send_msg" {
			return response{}, fmt.Errorf("%w（%w）", ErrSendUnknown, err)
		}
		return response{}, err
	}
}
