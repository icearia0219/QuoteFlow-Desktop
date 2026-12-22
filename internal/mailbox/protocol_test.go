package mailbox

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// The fixture owns a loopback socket and a fresh self-signed certificate.
// No trust settings, real mailbox credentials or network services are shared.
type peer struct {
	t    *testing.T
	conn net.Conn
	*textproto.Reader
}

func serve(t *testing.T, sessions ...func(*peer)) transport {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	listener, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, session := range sessions {
			conn, err := listener.Accept()
			if err != nil {
				t.Errorf("missing test connection: %v", err)
				return
			}
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			session(&peer{t, conn, textproto.NewReader(bufio.NewReader(conn))})
			conn.Close()
		}
	}()
	t.Cleanup(func() { listener.Close(); <-done })
	addr := listener.Addr().String()
	return transport{Config{Address: "sales@example.org", Password: "fake-secret", IMAP: addr, SMTP: addr}, roots}
}

func (p *peer) reply(line string) {
	_, err := io.WriteString(p.conn, line+"\r\n")
	if err != nil {
		p.t.Error(err)
	}
}

func (p *peer) imap(want, result string) {
	line, err := p.ReadLine()
	tag, command, _ := strings.Cut(line, " ")
	if err != nil || command != want {
		p.t.Errorf("IMAP expected %q, got %q (%v)", want, line, err)
		return
	}
	if result != "" {
		p.reply(result)
	}
	p.reply(tag + " OK done")
}

func (p *peer) examine(n, validity, next int) {
	p.reply("* OK [CAPABILITY IMAP4rev1] ready")
	line, err := p.ReadLine()
	tag, cmd, _ := strings.Cut(line, " ")
	if err != nil || cmd != `LOGIN "sales@example.org" "fake-secret"` {
		p.t.Errorf("invalid IMAP login: %v", err)
		return
	}
	p.reply(tag + " OK [CAPABILITY IMAP4rev1 ID] welcome")
	p.imap(`ID ("name" "QuoteFlow")`, "* ID NIL")
	p.imap("EXAMINE INBOX", fmt.Sprintf("* %d EXISTS\r\n* OK [UIDVALIDITY %d] epoch\r\n* OK [UIDNEXT %d] next", n, validity, next))
}

func TestFetchReadOnlyNewestThenOldestUnseenUID(t *testing.T) {
	mb := serve(t,
		func(p *peer) {
			p.examine(12, 7, 21)
			p.imap("UID SEARCH 11:12", "* SEARCH 17 20")
			p.imap("UID FETCH 17,20 (UID RFC822.SIZE)", "* 11 FETCH (UID 17 RFC822.SIZE 2097153)\r\n* 12 FETCH (UID 20 RFC822.SIZE 5)")
			// A request for UID 17 would download a >2 MiB attachment.
			p.imap("UID FETCH 20 (UID BODY.PEEK[])", "* 12 FETCH (UID 20 BODY[] {5}\r\nhello)")
		},
		func(p *peer) {
			p.examine(15, 7, 31)
			p.imap("UID SEARCH UID 21:30", "* SEARCH 30 26 22")
			p.imap("UID FETCH 22,26 (UID RFC822.SIZE)", "* 14 FETCH (UID 26 RFC822.SIZE 3)\r\n* 13 FETCH (UID 22 RFC822.SIZE 4)")
			p.imap("UID FETCH 22,26 (UID BODY.PEEK[])", "* 14 FETCH (UID 26 BODY[] {3}\r\ntwo)\r\n* 13 FETCH (UID 22 BODY[] {4}\r\none!)")
		},
		func(p *peer) {
			p.examine(15, 7, 31)
			p.imap("UID SEARCH UID 27:30", "* SEARCH 30")
			p.imap("UID FETCH 30 (UID RFC822.SIZE)", "* 15 FETCH (UID 30 RFC822.SIZE 3)")
			p.imap("UID FETCH 30 (UID BODY.PEEK[])", "* 15 FETCH (UID 30 BODY[] {3}\r\nend)")
		},
		func(p *peer) { p.examine(15, 7, 31) },
		func(p *peer) {
			p.examine(1, 8, 2)
			p.imap("UID SEARCH 1", "* SEARCH 1")
			p.imap("UID FETCH 1 (UID RFC822.SIZE)", "* 1 FETCH (UID 1 RFC822.SIZE 3)")
			p.imap("UID FETCH 1 (UID BODY.PEEK[])", "* 1 FETCH (UID 1 BODY[] {3}\r\nnew)")
		},
	)
	var cursor string
	for _, want := range []struct {
		suffix string
		bodies []string
	}{
		{":7:20", []string{"", "hello"}}, {":7:26", []string{"one!", "two"}}, {":7:30", []string{"end"}}, {":7:30", nil}, {":8:1", []string{"new"}},
	} {
		items, next, err := mb.fetch(t.Context(), cursor, 2)
		if err != nil || !strings.HasSuffix(next, want.suffix) || len(items) != len(want.bodies) {
			t.Fatalf("expected %s, got %q, %d messages, %v", want.suffix, next, len(items), err)
		}
		if strings.Contains(next, "sales") || strings.Contains(next, "fake-secret") {
			t.Fatal("cursor contained mailbox data")
		}
		for i, item := range items {
			if string(item.Raw) != want.bodies[i] || item.ID == "" {
				t.Fatalf("bad item %d", i)
			}
			if i == len(items)-1 && item.ID != next {
				t.Fatal("skipped unread UID")
			}
		}
		cursor = next
	}
}

func TestFetchDisconnectOrChangedSizeRetainsCursor(t *testing.T) {
	mb := serve(t, func(p *peer) { p.examine(0, 22, 10) }, func(p *peer) {
		p.examine(1, 22, 11)
		p.imap("UID SEARCH UID 10", "* SEARCH 10")
		p.imap("UID FETCH 10 (UID RFC822.SIZE)", "* 1 FETCH (UID 10 RFC822.SIZE 5)")
		p.imap("UID FETCH 10 (UID BODY.PEEK[])", "* 1 FETCH (UID 10 BODY[] {3}\r\nbad)")
	}, func(p *peer) {
		p.examine(1, 22, 11)
		p.imap("UID SEARCH UID 10", "* SEARCH 10")
		_, _ = p.ReadLine() // connection closes before size data arrives
	}, func(p *peer) {
		p.examine(1, 22, 11)
		p.imap("UID SEARCH UID 10", "* SEARCH 10")
		p.imap("UID FETCH 10 (UID RFC822.SIZE)", "* 1 FETCH (UID 10 FLAGS ())")
	})
	_, cursor, err := mb.fetch(t.Context(), "", 2)
	if err != nil || !strings.HasSuffix(cursor, ":22:9") {
		t.Fatal(cursor, err)
	}
	for range 3 {
		items, next, err := mb.fetch(t.Context(), cursor, 2)
		if err == nil || next != cursor || len(items) != 0 {
			t.Fatal("partial fetch advanced cursor")
		}
	}
}

func (p *peer) smtp(want, reply string) {
	command, err := p.ReadLine()
	if err != nil || command != want {
		p.t.Errorf("expected %q, got %q (%v)", want, command, err)
		return
	}
	p.reply(reply)
}

func (p *peer) submit(mechanism, receipt string) string {
	p.reply("220 local fixture")
	p.smtp("EHLO localhost", "250-local\r\n250 AUTH "+mechanism)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	if mechanism == "LOGIN" {
		p.smtp("AUTH LOGIN", "334 "+b64("Username:"))
		p.smtp(b64("sales@example.org"), "334 "+b64("Password:"))
		p.smtp(b64("fake-secret"), "235 accepted")
	} else {
		p.smtp("AUTH PLAIN "+b64("\x00sales@example.org\x00fake-secret"), "235 accepted")
	}
	p.smtp("MAIL FROM:<sales@example.org>", "250 sender")
	p.smtp("RCPT TO:<buyer@example.com>", "250 buyer")
	p.smtp("DATA", "354 enter mail")
	msg, err := p.ReadDotBytes()
	if err != nil {
		p.t.Error(err)
	}
	if receipt != "" {
		p.reply(receipt)
	}
	return string(msg)
}

func TestSendTLSOneRecipientAndStableID(t *testing.T) {
	got := make(chan string, 2)
	mb := serve(t, func(p *peer) {
		got <- p.submit("PLAIN", "250 queued")
		p.smtp("QUIT", "221 bye")
	}, func(p *peer) {
		got <- p.submit("LOGIN", "250 accepted") // no QUIT response
	})
	subject := strings.Repeat("白色礼品盒📦", 36)
	body := "您好，100 个小号白色礼品盒\n合计 520 元。\n.\n最后一行"
	var stable string
	for range 2 {
		if err := mb.send(t.Context(), "buyer@example.com", subject, body, "delivery-1"); err != nil {
			t.Fatal(err)
		}
		raw := <-got
		if strings.Contains(raw, "fake-secret") || strings.Contains(raw, "delivery-1") {
			t.Fatal("credential or internal ID leaked")
		}
		for line := range strings.SplitSeq(raw, "\n") {
			if len(line) > 998 || (strings.Contains(line, "=?UTF-8?B?") && len(line) > 76) {
				t.Fatal("overlong header")
			}
		}
		msg, err := mail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Header.Get("To") != "buyer@example.com" || msg.Header.Get("From") != mb.Address {
			t.Fatal("unexpected recipient")
		}
		decoded, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
		if err != nil || decoded != subject {
			t.Fatal("bad subject encoding")
		}
		content, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, msg.Body))
		if err != nil || string(content) != strings.ReplaceAll(body, "\n", "\r\n") {
			t.Fatal("bad MIME body")
		}
		id := msg.Header.Get("Message-ID")
		if id == "" || (stable != "" && stable != id) {
			t.Fatal("unstable message ID")
		}
		stable = id
	}
}

func TestSendAmbiguousAndRejectedAreDistinct(t *testing.T) {
	mb := serve(t, func(p *peer) { p.submit("PLAIN", "") }, func(p *peer) { p.submit("PLAIN", "550 buyer@example.com fake-secret") })
	for _, unknown := range []bool{true, false} {
		err := mb.send(t.Context(), "buyer@example.com", "报价", "测试", "fake-id")
		if err == nil || errors.Is(err, ErrSubmissionUnknown) != unknown || strings.Contains(err.Error(), "fake-secret") || strings.Contains(err.Error(), "buyer@") {
			t.Fatal("unsafe SMTP result", err)
		}
	}
}

func TestTLSVerificationAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	mb := serve(t, func(p *peer) {
		// The public client does not trust this test-only CA.
		if p.conn.(*tls.Conn).Handshake() == nil {
			t.Error("accepted untrusted TLS certificate")
		}
	}, func(p *peer) {
		if err := p.conn.(*tls.Conn).Handshake(); err != nil {
			t.Error(err)
			return
		}
		cancel()
		p.ReadLine()
	})
	if err := mb.Config.Send(t.Context(), "buyer@example.com", "subject", "test", "demo"); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, err := mb.fetch(ctx, "", 1)
	if !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
		t.Fatal("cancel did not interrupt greeting", err)
	}
}

func TestValidationBeforeNetwork(t *testing.T) {
	c := Config{Address: "sales@example.org", Password: "fake-secret", IMAP: "imap.example.org:993", SMTP: "smtp.example.org:465"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(c)
	if strings.Contains(string(out), "fake-secret") {
		t.Fatal("password serialized")
	}
	for _, host := range []string{"", "https://example.org:465", "smtp.example.org:0", "smtp.example.org:65536", "me:pw@host:993", "smtp\n.example.org:465"} {
		test := c
		test.SMTP = host
		if test.Validate() == nil {
			t.Errorf("accepted %q", host)
		}
	}
	for _, addr := range []string{"a@example.org,other@example.org", "<a@example.org>", "a@example.org\r\nBCC:x@example.org", "a@-a.org", "发件人@example.org", "bad@example.org (tag)"} {
		if _, err := c.message(addr, "测试", "正文", "id"); err == nil {
			t.Errorf("accepted %q", addr)
		}
	}
	for _, subject := range []string{"报价\r\nCc:bad@example.org", "含\x00字符", "方向\u202E控制"} {
		if _, err := c.message("a@example.org", subject, "正文", "1"); err == nil {
			t.Error("accepted invalid subject")
		}
	}
	if _, err := c.message("a@example.org", "测试", "正文", "x\r\nBcc:a@example.org"); err == nil {
		t.Error("accepted invalid ID")
	}
	if _, _, err := c.Fetch(t.Context(), "", 0); err == nil {
		t.Error("accepted empty batch")
	}
}
