package mailbox

import (
	"net/mail"
	"strings"
	"testing"
)

func TestReplyThreadHeadersTLS(t *testing.T) {
	const parent = "<parent.23@mail.example.org>"
	got := make(chan string, 1)
	mb := serve(t, func(p *peer) {
		got <- p.submit("LOGIN", "250 accepted")
		p.smtp("QUIT", "221 bye")
	})
	if err := mb.send(t.Context(), "buyer@example.com", "答复", "报价", "send-id", parent); err != nil {
		t.Fatal(err)
	}
	req, err := mail.ReadMessage(strings.NewReader(<-got))
	if err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("In-Reply-To") != parent || req.Header.Get("References") != parent ||
		req.Header.Get("Message-ID") != MessageID(mb.Address, "send-id") || req.Header.Get("To") != "buyer@example.com" {
		t.Fatal("reply thread or envelope was changed")
	}
	for _, bad := range []string{"", "x", parent + "\r\nCc: stranger@example.org", parent + " <x@example.org>", "<x..z@example.org>", "<bidi\u202e@example.org>", "<" + strings.Repeat("a", 900) + "@example.org>"} {
		if _, e := mb.message("buyer@example.com", "答复", "报价", "send-id", bad); e == nil {
			t.Fatal("invalid reply header accepted")
		}
	}
}
