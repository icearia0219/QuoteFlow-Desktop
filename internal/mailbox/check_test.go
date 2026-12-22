package mailbox

import (
	"crypto/tls"
	"errors"
	"mime"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func stopAfterCommand(p *peer) {
	if next, err := p.ReadLine(); err == nil || next != "" {
		p.t.Error("unexpected additional protocol command")
	}
}

func TestCheckProtocolNoDeliveryOrOpeningInbox(t *testing.T) {
	tlsPeer := func(p *peer) {
		if err := p.conn.(*tls.Conn).Handshake(); err != nil {
			t.Error(err)
		}
		stopAfterCommand(p)
	}
	mb := serve(t, tlsPeer, tlsPeer, func(p *peer) {
		p.reply("* OK [CAPABILITY IMAP4rev1] ready")
		line, err := p.ReadLine()
		tag, cmd, _ := strings.Cut(line, " ")
		if err != nil || cmd != "LOGIN \"sales@example.org\" \"fake-secret\"" {
			t.Error("expected IMAP login")
			return
		}
		p.reply(tag + " OK [CAPABILITY IMAP4rev1 ID] done")
		stopAfterCommand(p)
	}, func(p *peer) {
		testSMTPLogin(p)
		stopAfterCommand(p)
	})
	for _, tlsOnly := range []bool{true, false} {
		for _, protocol := range []string{"IMAP", "SMTP"} {
			if err := mb.checkProtocol(t.Context(), protocol, tlsOnly); err != nil {
				t.Error(err)
			}
		}
	}
}

func testSMTPLogin(p *peer) {
	p.reply("220 local")
	p.smtp("EHLO localhost", "250-local\r\n250 AUTH PLAIN")
	p.smtp("AUTH PLAIN AHNhbGVzQGV4YW1wbGUub3JnAGZha2Utc2VjcmV0", "235 accepted")
}

func TestSelfDeliveryUniqueSearchOnly(t *testing.T) {
	const marker = "random-test-marker"
	id := MessageID("sales@example.org", marker)
	send := func(p *peer) {
		testSMTPLogin(p)
		p.smtp("MAIL FROM:<sales@example.org>", "250 sender")
		p.smtp("RCPT TO:<sales@example.org>", "250 receiver")
		p.smtp("DATA", "354 enter mail")
		raw, err := p.ReadDotBytes()
		if err != nil {
			t.Error(err)
			return
		}
		msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
		if err != nil || msg.Header.Get("From") != "sales@example.org" || msg.Header.Get("To") != "sales@example.org" || msg.Header.Get("Message-ID") != id || msg.Header.Get("Cc") != "" || msg.Header.Get("Bcc") != "" {
			t.Error("test message not addressed solely to self")
		} else if subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); err != nil || subject != "QuoteFlow "+marker {
			t.Error("outgoing subject must contain the unique check marker")
		}
		p.reply("250 accepted")
		p.smtp("QUIT", "221 done")
	}
	lookup := "UID SEARCH HEADER \"Message-ID\" \"" + id + "\""
	fallback := "UID SEARCH SUBJECT \"QuoteFlow " + marker + "\""
	for _, tc := range []struct {
		name, answer, bySubject string
		want                    error
	}{
		{"delayed delivery", "* SEARCH 17", "", nil},
		{"ambiguous", "* SEARCH 15 16", "", ErrCheckInbox},
		{"rewritten ID", "* SEARCH", "* SEARCH 17", nil},
		{"duplicate subject", "* SEARCH", "* SEARCH 16 17", ErrCheckInbox},
		{"timeout", "* SEARCH", "* SEARCH", ErrNotReceived},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mb := serve(t, send, func(p *peer) {
				p.examine(15, 7, 21)
				p.imap(lookup, "* SEARCH")
				for range 6 {
					p.imap("NOOP", "")
					p.imap(lookup, tc.answer)
					if tc.bySubject == "" {
						break
					}
				}
				if tc.bySubject != "" {
					p.imap(fallback, tc.bySubject)
				}
				stopAfterCommand(p)
			})
			if err := mb.checkSelfDelivery(t.Context(), marker, time.Millisecond); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
