package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/observe"
)

func TestMailPreviewSample(t *testing.T) {
	data, err := os.ReadFile("docs/sample-inquiry.eml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseMail(data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "林晓" || m.Sender != "lin@example.com" || m.Subject != "小号白色礼品盒询价" ||
		m.Text != "要一百个小号礼品盒白色的多少钱" || m.SentAt != "2026-12-14T10:00:00+08:00" ||
		m.Attachments != 0 || !strings.HasPrefix(m.ExternalID, "eml:") || len(m.ExternalID) != 68 {
		t.Fatalf("unexpected sample preview %+v", m)
	}
}

func TestMailPreviewStableKey(t *testing.T) {
	parse := func(raw string) MailPreview {
		t.Helper()
		v, err := parseMail([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := "From: Li+Sales@Example.com\nMessage-ID: <abc@foo.test>\n\nA"
	a := parse(first)
	if a.Sender != "li+sales@example.com" || a.SentAt != "" || a.Subject != "" {
		t.Fatal("missing date or subject should not be invented")
	}
	if parse("Received: by local\n"+first).ExternalID != a.ExternalID {
		t.Fatal("transport headers changed message identity")
	}
	for _, changed := range []string{strings.Replace(first, "Li+Sales", "Other", 1), strings.Replace(first, "<abc", "<def", 1)} {
		if parse(changed).ExternalID == a.ExternalID {
			t.Fatal("unrelated inquiry suppressed")
		}
	}
	noID := "From: sales@example.com\n\nA"
	if parse(noID).ExternalID != parse(noID).ExternalID || parse(noID).ExternalID == parse(noID+"B").ExternalID {
		t.Fatal("message without ID must deduplicate exact file bytes only")
	}
}

func TestMailPreviewNestedParts(t *testing.T) {
	raw := strings.Join([]string{
		"From: buyer@example.com",
		"Subject: =?UTF-8?Q?=E7=BA=B8=E8=A2=8B?=",
		" =?UTF-8?Q?=E8=AF=A2=E4=BB=B7?=",
		"Date: Mon, 14 Dec 2026 21:35:00 +0000",
		"Content-Type: multipart/mixed; boundary=outer", "",
		"preamble", "--outer",
		"Content-Type: text/plain; name=quotes.txt", "", "do not import from attachments",
		"--outer", "Content-Type: multipart/alternative; boundary=body", "",
		"--body", "Content-Type: text/html; charset=UTF-8", "", "<img src='https://example.com/pixel'>",
		"--body", "Content-Type: text/plain; charset=UTF-8", "Content-Transfer-Encoding: quoted-printable", "",
		"=E7=BA=B8=E8=A2=8B=20=", "500", "=E8=AF=A2=E4=BB=B7", "--body--",
		"--outer", "Content-Type: message/rfc822", "", "From: forwarded@example.net", "", "ignored",
		"--outer", "Content-Disposition: attachment; filename=invoice.txt", "", "ignored", "--outer--", "",
	}, "\r\n")
	m, err := parseMail([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "纸袋询价" || m.Text != "纸袋 500\n询价" || m.Attachments != 3 ||
		m.Sender != "buyer@example.com" || m.SentAt != "2026-12-15T05:35:00+08:00" {
		t.Fatalf("unexpected preview %+v", m)
	}
}

func TestMailPreviewRejectsAmbiguousOrUnsupportedInput(t *testing.T) {
	from := "From: secret@example.com\n"
	for name, raw := range map[string]string{
		"empty":                  "",
		"no sender":              "Subject: SECRET\n\ntest",
		"two senders":            "From: secret@example.com, a@example.net\n\ntest",
		"duplicate from":         from + from + "\ntest",
		"duplicate date":         from + "Date: Mon, 14 Dec 2026 10:00:00 +0800\nDate: Mon, 14 Dec 2026 11:00:00 +0800\n\ntest",
		"duplicate content type": from + "Content-Type: text/plain\nContent-Type: text/html\n\ntest",
		"duplicate ID":           from + "Message-ID: <a@b>\nMessage-ID: <b@c>\n\ntest",
		"bad ID":                 from + "Message-ID: <secret sender>\n\ntest",
		"bad address":            "From: a@-secret.com\n\ntest",
		"bad date":               from + "Date: infuture\n\ntest",
		"encoded linebreak":      from + "Subject: =?UTF-8?Q?x=0D=0ABcc?=\n\ntest",
		"subject too long":       from + "Subject: " + strings.Repeat("字", 201) + "\n\ntest",
		"html only":              from + "Content-Type: text/html\n\n<p>secret</p>",
		"attachment only":        from + "Content-Disposition: attachment\n\ntest",
		"bad encoding":           from + "Content-Transfer-Encoding: base64\n\n!!!",
		"unsupported transfer":   from + "Content-Transfer-Encoding: unsupported\n\ntest",
		"bad charset":            from + "Content-Type: text/plain; charset=x-unknown\n\ntest",
		"broken utf8":            from + "\n\xff",
		"bidi":                   from + "\n\u202eSECRET",
		"empty text":             from + "\n \n",
		"broken multipart":       from + "Content-Type: multipart/mixed; boundary=b\n\n--b\n\nsecret",
		"two inline bodies":      from + "Content-Type: multipart/mixed; boundary=b\n\n--b\n\none\n--b\n\ntwo\n--b--\n",
		"text over byte limit":   from + "\n" + strings.Repeat("字", 10001),
		"file too large":         from + "\n" + strings.Repeat("A", maxMailFile+1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseMail([]byte(raw))
			if err == nil || strings.Contains(strings.ToLower(err.Error()), "secret") {
				t.Fatalf("wanted a redacted error, got %v", err)
			}
		})
	}
}

func TestMailPreviewResourceLimits(t *testing.T) {
	const from = "From: buyer@example.org\n"
	text := strings.Repeat("字", maxMailText/3)
	if m, err := parseMail([]byte(from + "\n" + text)); err != nil || m.Text != text {
		t.Fatal("valid maximum text rejected", err)
	}
	layer := "Content-Type: text/plain\n\nhello\n"
	for i := 0; i <= maxMailDepth; i++ {
		layer = fmt.Sprintf("Content-Type: multipart/mixed; boundary=part%d\n\n--part%d\n%s--part%d--\n", i, i, layer, i)
	}
	wide := "Content-Type: multipart/mixed; boundary=x\n\n" + strings.Repeat("--x\nContent-Type: image/png\n\nx\n", maxMailParts) + "--x--\n"
	for _, s := range []string{layer, wide} {
		if _, err := parseMail([]byte(from + s)); !errors.Is(err, errMailComplex) {
			t.Fatalf("expected complexity limit, got %v", err)
		}
	}
}

func TestMailPreviewHTTPAndTrace(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	mountMail(router.Group("/api"))
	const msg = "From: secret@example.org\r\nSubject: PRIVATE\r\n\r\ninquiry-text"
	for _, c := range []struct {
		kind, body string
		status     int
	}{
		{"message/rfc822", msg, 200},
		{"application/octet-stream", msg, 200},
		{"application/json", msg, 400},
		{"message/rfc822", msg + "\x00", 400},
		{"application/octet-stream", strings.Repeat("x", maxMailFile+1), 400},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/mail/preview", strings.NewReader(c.body))
		req.Header.Set("Content-Type", c.kind)
		ctx, run := observe.Start(req.Context(), "mail_preview")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(ctx))
		if w.Code != c.status {
			t.Fatalf("%s wanted %d, got %d", c.kind, c.status, w.Code)
		}
		status := "success"
		if c.status != 200 {
			status = "error"
		}
		result := run.Finish(status, "")
		if len(result.Spans) != 1 || result.Spans[0].Status != status || result.ModelCalls != 0 {
			t.Fatalf("unexpected trace %+v", result)
		}
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"secret@example.org", "PRIVATE", "inquiry-text"} {
			if bytes.Contains(data, []byte(secret)) || (c.status != 200 && strings.Contains(w.Body.String(), secret)) {
				t.Fatal("mail text leaked")
			}
		}
	}
}
