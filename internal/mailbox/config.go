// Package mailbox receives and submits mail using implicitly encrypted connections.
// It never logs credentials, mailbox contents or third-party response text.
package mailbox

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Config belongs to a trusted administrator. Never derive an endpoint or
// credentials from a customer message.
type Config struct {
	Address  string
	Username string
	Password string `json:"-"`
	IMAP     string
	SMTP     string
}

func (c Config) login() string {
	if c.Username == "" {
		return c.Address
	}
	return c.Username
}

var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)

func hostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > 63 || !hostLabel.MatchString(label) || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

func endpoint(addr string) bool {
	h, p, err := net.SplitHostPort(addr)
	port, parseErr := strconv.ParseUint(p, 10, 16)
	return err == nil && parseErr == nil && port > 0 && (net.ParseIP(h) != nil || hostname(h))
}

// Accept one bare ASCII mailbox, with no display name or comment. This same
// value is used in both the SMTP envelope and the visible address header.
func address(s string) bool {
	if len(s) > 254 || strings.IndexFunc(s, func(r rune) bool { return r < 33 || r > 126 }) != -1 {
		return false
	}
	local, domain, _ := strings.Cut(s, "@")
	if len(local) > 64 || !strings.Contains(domain, ".") || !hostname(domain) {
		return false
	}
	v, err := mail.ParseAddress(s)
	return err == nil && v.Address == s && v.Name == ""
}

func singleLine(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func (c Config) Validate() error {
	if !address(c.Address) {
		return errors.New("请填写单个完整的发件邮箱地址")
	}
	if !endpoint(c.IMAP) || !endpoint(c.SMTP) {
		return errors.New("IMAP 和 SMTP 均须填写隐式 TLS 的主机名和端口")
	}
	if len(c.login()) > 512 || !singleLine(c.login()) || strings.TrimSpace(c.login()) == "" ||
		len(c.Password) > 2048 || !singleLine(c.Password) || strings.TrimSpace(c.Password) == "" {
		return errors.New("请检查邮箱登录名和授权码")
	}
	return nil
}

// Both protocols can block in the middle of a response. Closing the underlying
// socket on cancellation also interrupts clients that change their own deadlines.
type transport struct {
	Config
	roots *x509.CertPool // nil uses system roots. Local protocol tests trust a private test CA.
}

func (t transport) connect(ctx context.Context, addr string) (net.Conn, func(), error) {
	host, _, _ := net.SplitHostPort(addr)
	dialer := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: t.roots},
	}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, safeError(ctx, "邮箱 TLS 连接失败，请检查地址、端口和证书")
	}
	stop := context.AfterFunc(ctx, func() { conn.(*tls.Conn).NetConn().Close() })
	return conn, func() { stop(); conn.Close() }, nil
}

func safeError(ctx context.Context, msg string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New(msg)
}
