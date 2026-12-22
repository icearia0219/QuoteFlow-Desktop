package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"quoteflow/internal/mailbox"
)

func TestInteractiveGuard(t *testing.T) {
	for _, tc := range []struct {
		name, provider, account, answer, failAt string
		sendErr                                 error
		code, calls, sends                      int
	}{
		{"skip", "qq", "test@qq.com", "", "", nil, 11, 2, 0},
		{"cancel", "qq", "test@qq.com", "send", "", nil, 12, 2, 0},
		{"confirm", "qq", "test@qq.com", "SEND", "", nil, 0, 2, 1},
		{"enterprise", "exmail", "test@example.org", "SEND", "", nil, 0, 2, 1},
		{"provider mismatch", "qq", "test@example.org", "SEND", "", nil, 13, 0, 0},
		{"tls", "qq", "test@qq.com", "SEND", "TLS", nil, 20, 1, 0},
		{"imap", "qq", "test@qq.com", "SEND", "IMAP", nil, 21, 1, 0},
		{"smtp", "qq", "test@qq.com", "SEND", "SMTP", nil, 22, 2, 0},
		{"submit", "qq", "test@qq.com", "SEND", "", errors.New("private"), 23, 2, 1},
		{"unknown", "qq", "test@qq.com", "SEND", "", mailbox.ErrSubmissionUnknown, 24, 2, 1},
		{"missing", "qq", "test@qq.com", "SEND", "", mailbox.ErrNotReceived, 25, 2, 1},
		{"search", "qq", "test@qq.com", "SEND", "", mailbox.ErrCheckInbox, 26, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			lines := []string{tc.account, "hidden-secret", tc.answer}
			read := func() (string, error) {
				if len(lines) == 0 {
					return "", io.EOF
				}
				line := lines[0]
				lines = lines[1:]
				return line, nil
			}
			calls, sends := 0, 0
			check := func(c mailbox.Config, ctx context.Context, protocol string, tlsOnly bool) error {
				calls++
				if tlsOnly || c.Address != tc.account || c.Password != "hidden-secret" {
					t.Error("wrong config")
				}
				if tc.failAt == "TLS" {
					return mailbox.ErrCheckTLS
				}
				if tc.failAt == protocol {
					return fmt.Errorf("private %s %s", c.Address, c.Password)
				}
				return nil
			}
			send := func(c mailbox.Config, ctx context.Context) error { sends++; return tc.sendErr }
			code := run(t.Context(), []string{"-provider", tc.provider}, &out, read, check, send)
			if code != tc.code || calls != tc.calls || sends != tc.sends {
				t.Fatalf("code=%d calls=%d sends=%d", code, calls, sends)
			}
			for _, private := range []string{tc.account, "hidden-secret", "private"} {
				if strings.Contains(out.String(), private) {
					t.Error("private data in output")
				}
			}
		})
	}
}

func TestTLSOnlyAndNoArgumentsForSecrets(t *testing.T) {
	for _, tc := range []struct {
		args string
		code int
	}{
		{"-provider qq -tls-only", 10},
		{"-provider exmail -tls-only", 10},
		{"-provider smtp.test", 13},
		{"-provider qq -password secret", 13},
		{"-provider qq -tls-only -send", 13},
		{"-provider exmail test@example.org", 13},
	} {
		calls := 0
		check := func(c mailbox.Config, ctx context.Context, protocol string, tlsOnly bool) error {
			calls++
			domain := "qq.com"
			if strings.Contains(tc.args, "exmail") {
				domain = "exmail.qq.com"
			}
			if !tlsOnly || c.Password != "" || c.Address != "" || c.IMAP != "imap."+domain+":993" || c.SMTP != "smtp."+domain+":465" {
				t.Error("invalid TLS-only configuration")
			}
			return nil
		}
		if code := run(t.Context(), strings.Fields(tc.args), io.Discard, nil, check, nil); code != tc.code || code == 10 && calls != 2 || code == 13 && calls != 0 {
			t.Error("unexpected probe path")
		}
	}
}
