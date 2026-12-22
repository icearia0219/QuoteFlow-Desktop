package mailbox

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"net/textproto"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrSubmissionUnknown means DATA could have been accepted. Check the mailbox
// or provider logs before deciding whether another submission is appropriate.
var ErrSubmissionUnknown = errors.New("邮件提交后未收到明确回执，请先核实发信记录，避免重复发送")

// Send submits one plain-text message to one recipient. A successful return
// records SMTP acceptance, not delivery to the recipient's inbox.
func (c Config) Send(ctx context.Context, to, subject, body, id string) error {
	return (transport{Config: c}).send(ctx, to, subject, body, id)
}

// Reply belongs to the same confirmed submission as Send. The sender's
// original Message-ID is used solely for threading, never for routing.
func (c Config) Reply(ctx context.Context, to, subject, body, id, parent string) error {
	return (transport{Config: c}).send(ctx, to, subject, body, id, parent)
}

func (t transport) send(ctx context.Context, to, subject, body, id string, parent ...string) error {
	if err := t.Validate(); err != nil {
		return err
	}
	msg, err := t.message(to, subject, body, id, parent...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, closeConn, err := t.connect(ctx, t.SMTP)
	if err != nil {
		return err
	}
	defer closeConn()
	client, err := t.loginSMTP(ctx, conn)
	if err != nil {
		return err
	}
	if client.Mail(t.Address) != nil || client.Rcpt(to) != nil {
		return safeError(ctx, "SMTP 拒绝发件人或收件人，请核实邮箱和发送权限")
	}
	w, err := client.Data()
	if err != nil {
		return safeError(ctx, "SMTP 未允许提交邮件内容")
	}
	if _, err = io.WriteString(w, msg); err != nil {
		// Do not close the DATA writer on a partial write. Close would submit it.
		return safeError(ctx, "邮件正文未写完，连接已中断")
	}
	if err = w.Close(); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 600 {
			return errors.New("SMTP 已拒绝本次邮件，请检查发信限制")
		}
		return ErrSubmissionUnknown
	}
	// QUIT is best effort. Losing that reply after 250 must not trigger a retry.
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	_ = client.Quit()
	return nil
}

func (t transport) loginSMTP(ctx context.Context, conn net.Conn) (*smtp.Client, error) {
	host, _, _ := net.SplitHostPort(t.SMTP)
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return nil, safeError(ctx, "SMTP 服务无响应，请检查发件服务")
	}
	ok, mechanisms := client.Extension("AUTH")
	methods := strings.Fields(strings.ToUpper(mechanisms))
	var auth smtp.Auth
	switch {
	case ok && slices.Contains(methods, "PLAIN"):
		auth = smtp.PlainAuth("", t.login(), t.Password, host)
	case ok && slices.Contains(methods, "LOGIN"):
		auth = &loginAuth{host: host, user: t.login(), pass: t.Password}
	default:
		return nil, safeError(ctx, "SMTP 服务器未提供 PLAIN 或 LOGIN 认证")
	}
	if client.Auth(auth) != nil {
		return nil, safeError(ctx, "SMTP 登录失败，请检查发信权限和授权码")
	}
	return client, nil
}

// Some submission services offer AUTH LOGIN only. Never downgrade to cleartext
// or negotiate another method after an authentication rejection.
type loginAuth struct {
	host, user, pass string
	step             int
}

var errAuth = errors.New("invalid SMTP authentication exchange")

func (a *loginAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS || s.Name != a.host {
		return "", nil, errAuth
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		if a.step != 2 {
			return nil, errAuth
		}
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.user), nil
	case 2:
		return []byte(a.pass), nil
	}
	return nil, errAuth
}

func MessageID(address, id string) string {
	_, domain, _ := strings.Cut(address, "@")
	token := sha256.Sum256([]byte(address + "\x00" + id))
	return fmt.Sprintf("<qf-%x@%s>", token[:16], domain)
}

var messageIDPattern = regexp.MustCompile("^<[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9.-]+>$")

func ValidReplyID(s string) bool {
	return len(s) <= 900 && messageIDPattern.MatchString(s) && !strings.Contains(s, "..")
}

func (c Config) message(to, subject, body, id string, parent ...string) (string, error) {
	if !address(to) {
		return "", errors.New("请填写唯一且完整的收件邮箱地址")
	}
	if !singleLine(id) || strings.TrimSpace(id) == "" || len(id) > 512 || !singleLine(subject) || utf8.RuneCountInString(subject) > 240 {
		return "", errors.New("请核对邮件主题和发送标识")
	}
	if len(body) > 30000 || !utf8.ValidString(body) || strings.TrimSpace(body) == "" || strings.ContainsRune(body, 0) {
		return "", errors.New("请填写不超过 30,000 字节的有效邮件正文")
	}
	if strings.TrimSpace(subject) == "" {
		subject = "询价回复"
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if strings.ContainsRune(body, '\r') {
		return "", errors.New("请检查正文换行格式")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nDate: %s\r\nMessage-ID: %s\r\n",
		c.Address, to, time.Now().Format(time.RFC1123Z), MessageID(c.Address, id))
	if len(parent) > 0 {
		if len(parent) != 1 || !ValidReplyID(parent[0]) {
			return "", errors.New("请核对回复邮件标识")
		}
		fmt.Fprintf(&b, "In-Reply-To: %s\r\nReferences: %s\r\n", parent[0], parent[0])
	}
	b.WriteString("Subject: ")
	// 39 bytes fit the 76-character limit including "Subject: " and
	// RFC 2047 delimiters. Fold only between words, never inside a rune.
	for len(subject) > 0 {
		n := min(39, len(subject))
		for n < len(subject) && !utf8.RuneStart(subject[n]) {
			n--
		}
		fmt.Fprintf(&b, "=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(subject[:n])))
		subject = subject[n:]
		if subject != "" {
			b.WriteString("\r\n ")
		}
	}
	b.WriteString("\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	text := base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	for len(text) > 0 {
		n := min(76, len(text))
		b.WriteString(text[:n])
		b.WriteString("\r\n")
		text = text[n:]
	}
	return b.String(), nil
}
