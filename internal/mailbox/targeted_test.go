package mailbox

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"strings"
	"testing"
)

const (
	qaSubject = "QuoteFlow QA ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	qaReply   = "您好，小号白色礼品盒每个 5.20 元，100 个合计 520 元。"
	qaSearch  = "UID SEARCH SUBJECT \"ABCDEFGHIJKLMNOPQRSTUVWXYZ\""
	qaSelect  = "UID FETCH %d (UID BODY.PEEK[HEADER.FIELDS (\"SUBJECT\" \"FROM\" \"TO\" \"CC\" \"BCC\" \"IN-REPLY-TO\")])"
)

func qaHeader(thread string) string {
	return "From: sales@example.org\r\nTo: sales@example.org\r\nSubject: " +
		mime.BEncoding.Encode("utf-8", qaSubject) + "\r\n" + thread + "\r\n"
}

func qaRouting(p *peer, uid int, header string) {
	p.imap(fmt.Sprintf(qaSelect, uid), fmt.Sprintf("* 8 FETCH (UID %d BODY[HEADER.FIELDS (SUBJECT FROM TO CC BCC IN-REPLY-TO)] {%d}\r\n%s)", uid, len(header), header))
}

func qaFetch(p *peer, uid int, body string, parent ...string) {
	cfg := Config{Address: "sales@example.org"}
	raw, err := cfg.message(cfg.Address, qaSubject, body, "qftest", parent...)
	if err != nil {
		p.t.Error(err)
		return
	}
	p.imap(fmt.Sprintf("UID FETCH %d (UID RFC822.SIZE)", uid), fmt.Sprintf("* 8 FETCH (UID %d RFC822.SIZE %d)", uid, len(raw)))
	p.imap(fmt.Sprintf("UID FETCH %d (UID BODY.PEEK[])", uid), fmt.Sprintf("* 8 FETCH (UID %d BODY[] {%d}\r\n%s)", uid, len(raw), raw))
	stopAfterCommand(p)
}

func TestTargetedSelfDelivery(t *testing.T) {
	inquiry := func(p *peer) {
		p.examine(8, 7, 21)
		p.imap(qaSearch, "* SEARCH 20")
		qaRouting(p, 20, qaHeader(""))
		qaFetch(p, 20, testInquiry)
	}
	reply := func(p *peer) {
		p.examine(9, 7, 22)
		p.imap(qaSearch, "* SEARCH 20 21")
		qaRouting(p, 21, qaHeader("In-Reply-To: <abc@example.org>\r\n"))
		qaFetch(p, 21, qaReply, "<abc@example.org>")
	}
	mb := serve(t, inquiry, inquiry, reply)
	var id string
	for range 2 {
		items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
		if err != nil || len(items) != 1 || !strings.HasSuffix(items[0].ID, ":7:20") || (id != "" && id != items[0].ID) {
			t.Fatalf("unstable inquiry %v", err)
		}
		id = items[0].ID
	}
	items, err := mb.fetchTest(t.Context(), qaSubject, qaReply, id)
	if err != nil || len(items) != 1 || !strings.HasSuffix(items[0].ID, ":7:21") || !strings.Contains(string(items[0].Raw), "In-Reply-To: <abc@example.org>") {
		t.Fatalf("reply verification %v", err)
	}
}

func TestTargetedFallbackOnlyReadsSubjects(t *testing.T) {
	subject := "Subject: " + qaSubject + "\r\n\r\n"
	other := "Subject: unrelated\r\n\r\n"
	format := "* %d FETCH (UID %d BODY[HEADER.FIELDS (SUBJECT)] {%d}\r\n%s)"
	mb := serve(t, func(p *peer) {
		p.examine(8, 7, 21)
		p.imap(qaSearch, "* SEARCH")
		p.imap("FETCH 4:8 (UID BODY.PEEK[HEADER.FIELDS (\"SUBJECT\")])", fmt.Sprintf(format, 7, 19, len(other), other)+"\r\n"+fmt.Sprintf(format, 8, 20, len(subject), subject))
		qaRouting(p, 20, qaHeader(""))
		qaFetch(p, 20, testInquiry)
	}, func(p *peer) {
		p.examine(9, 7, 22)
		p.imap(qaSearch, "* SEARCH 20")
		p.imap("FETCH 5:9 (UID BODY.PEEK[HEADER.FIELDS (\"SUBJECT\")])", fmt.Sprintf(format, 8, 20, len(subject), subject)+"\r\n"+fmt.Sprintf(format, 9, 21, len(subject), subject))
		qaRouting(p, 21, qaHeader(""))
		qaFetch(p, 21, qaReply)
	})
	items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("fallback inquiry %v", err)
	}
	items, err = mb.fetchTest(t.Context(), qaSubject, qaReply, items[0].ID)
	if err != nil || len(items) != 1 || !strings.HasSuffix(items[0].ID, ":7:21") {
		t.Fatalf("fallback reply %v", err)
	}
}

func TestTargetedBroadIndexRequiresUniqueExactSubject(t *testing.T) {
	for _, tc := range []struct{ name, previous, code string }{
		{"shared word", "QuoteFlow older diagnostic", ""},
		{"substring", qaSubject + " extra", ""},
		{"two exact matches", qaSubject, "subject_duplicate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mb := serve(t, func(p *peer) {
				p.examine(8, 7, 21)
				p.imap(qaSearch, "* SEARCH 7 19 20")
				row := func(seq, uid int, value string) string {
					h := "Subject: " + value + "\r\n\r\n"
					return fmt.Sprintf("* %d FETCH (UID %d BODY[HEADER.FIELDS (SUBJECT)] {%d}\r\n%s)", seq, uid, len(h), h)
				}
				p.imap("FETCH 4:8 (UID BODY.PEEK[HEADER.FIELDS (\"SUBJECT\")])",
					row(7, 19, tc.previous)+"\r\n"+row(8, 20, qaSubject))
				if tc.code != "" {
					stopAfterCommand(p)
					return
				}
				qaRouting(p, 20, qaHeader(""))
				qaFetch(p, 20, testInquiry)
			})
			items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
			if tc.code == "" {
				if err != nil || len(items) != 1 || !strings.HasSuffix(items[0].ID, ":7:20") {
					t.Fatal("failed to narrow a broad search")
				}
			} else if len(items) != 0 || TestFetchCode(err) != tc.code {
				t.Fatal("duplicate exact subjects must stop before body retrieval")
			}
		})
	}
}

func TestTargetedRejectsBeforeRead(t *testing.T) {
	for _, tc := range []struct{ name, result, header string }{
		{"invalid index", "* SEARCH 23", ""},
		{"wrong sender", "* SEARCH 20", strings.Replace(qaHeader(""), "sales@", "other@", 1)},
		{"extra recipient", "* SEARCH 20", qaHeader("Cc: other@example.org\r\n")},
		{"wrong recipient", "* SEARCH 20", strings.Replace(qaHeader(""), "To: sales@", "To: other@", 1)},
		{"partial subject", "* SEARCH 20", strings.Replace(qaHeader(""), qaSubject, qaSubject+" extra", 1)},
		{"reply instead of inquiry", "* SEARCH 20", qaHeader("In-Reply-To: <abc@example.org>\r\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mb := serve(t, func(p *peer) {
				p.examine(8, 7, 21)
				p.imap(qaSearch, tc.result)
				if tc.header != "" {
					qaRouting(p, 20, tc.header)
				}
				stopAfterCommand(p)
			})
			items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
			if err == nil || len(items) > 0 || strings.Contains(err.Error(), "@") || strings.Contains(err.Error(), qaSubject) {
				t.Fatalf("unverified or leaked result %v", err)
			}
		})
	}
}

func TestTargetedMismatchAndEmpty(t *testing.T) {
	mb := serve(t, func(p *peer) {
		p.examine(8, 7, 21)
		p.imap(qaSearch, "* SEARCH 20")
		qaRouting(p, 20, qaHeader(""))
		qaFetch(p, 20, "unexpected private body")
	}, func(p *peer) {
		p.examine(0, 7, 21)
		stopAfterCommand(p)
	})
	items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
	if err == nil || len(items) > 0 || strings.Contains(err.Error(), "private") {
		t.Fatal("wrong body was accepted or leaked")
	}
	items, err = mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
	if err != nil || len(items) > 0 {
		t.Fatal("empty inbox should have no result")
	}
}

func TestTargetedPreflightAndAccountBoundary(t *testing.T) {
	// Cancelling before the call makes a connection impossible. The request
	// must be rejected by input validation first, not by the network layer.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := Config{Address: "test@example.org", Password: "test-pass", IMAP: "imap.example.org:993", SMTP: "smtp.example.org:465"}
	for _, tc := range []struct{ username, subject, body, prior string }{
		{"other@example.org", qaSubject, testInquiry, ""},
		{"", "QuoteFlow QA too short", testInquiry, ""},
		{"", strings.ToLower(qaSubject), testInquiry, ""},
		{"", qaSubject, "arbitrary mail", ""},
		{"", qaSubject, "wrong amount", "test"},
		{"", qaSubject, "520" + strings.Repeat("x", 4096), "test"},
	} {
		cfg.Username = tc.username
		items, err := (transport{Config: cfg}).fetchTest(ctx, tc.subject, tc.body, tc.prior)
		if err == nil || err == context.Canceled || len(items) > 0 {
			t.Fatal("preflight did not reject out-of-scope query")
		}
	}
	if _, err := cfg.FetchTestReply(ctx, qaSubject, qaReply, ""); err == nil || err == context.Canceled {
		t.Fatal("missing prior ID must fail before connecting")
	}
	mb := serve(t, func(p *peer) {
		p.examine(8, 7, 21)
		stopAfterCommand(p)
	})
	if _, err := mb.fetchTest(t.Context(), qaSubject, qaReply, "other-account:7:20"); err == nil {
		t.Fatal("wrong account must fail before searching")
	}
}

func TestTargetedSearchRejectedAndReorderedFields(t *testing.T) {
	mb := serve(t, func(p *peer) {
		p.examine(8, 7, 21)
		line, err := p.ReadLine()
		tag, command, _ := strings.Cut(line, " ")
		if err != nil || command != qaSearch {
			t.Error("expected bounded subject search")
			return
		}
		p.reply(tag + " BAD unsupported search")
		subject := "Subject: " + qaSubject + "\r\n\r\n"
		p.imap("FETCH 4:8 (UID BODY.PEEK[HEADER.FIELDS (\"SUBJECT\")])",
			fmt.Sprintf("* 8 FETCH (UID 20 BODY[HEADER.FIELDS (subject)] {%d}\r\n%s)", len(subject), subject))
		h := qaHeader("Cc:   \r\nBcc:\t\r\n")
		p.imap(fmt.Sprintf(qaSelect, 20),
			fmt.Sprintf("* 8 FETCH (UID 20 BODY[HEADER.FIELDS (From TO subject bcc CC In-Reply-To)] {%d}\r\n%s)", len(h), h))
		qaFetch(p, 20, testInquiry)
	})
	items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("subject fallback or reordered header failure %v", err)
	}
}

func TestTargetedStageCodesDoNotExposePrivateData(t *testing.T) {
	mb := serve(t, func(p *peer) {
		p.examine(8, 7, 21)
		p.imap(qaSearch, "* SEARCH 20")
		qaRouting(p, 20, qaHeader("Cc:\t \r\nBcc: private@example.org\r\n"))
		stopAfterCommand(p)
	}, func(p *peer) {
		p.examine(8, 7, 21)
		p.imap(qaSearch, "* SEARCH 20")
		h := qaHeader("")
		p.imap(fmt.Sprintf(qaSelect, 20),
			fmt.Sprintf("* 8 FETCH (UID 20 BODY[HEADER.FIELDS (From TO subject CC In-Reply-To)] {%d}\r\n%s)", len(h), h))
		stopAfterCommand(p)
	})
	for _, code := range []string{"copy", "routing_fields"} {
		items, err := mb.fetchTest(t.Context(), qaSubject, testInquiry, "")
		if got := TestFetchCode(err); got != code || len(items) != 0 || strings.Contains(err.Error(), "private") {
			t.Fatalf("diagnostic mismatch %q", got)
		}
	}
	if TestFetchCode(errors.New("private@example.org")) != "unknown" || TestFetchCode(nil) != "ok" {
		t.Fatal("expected fixed codes only")
	}
}

func qaEnvelope(uid int, subject string) string {
	a := "((NIL NIL \"sales\" \"example.org\"))"
	return fmt.Sprintf("* 8 FETCH (UID %d ENVELOPE (NIL %q %s NIL NIL %s NIL NIL NIL NIL))", uid, subject, a, a)
}

func TestTargetedWindowBoundsAndDelivery(t *testing.T) {
	mb := serve(t, func(p *peer) {
		p.examine(7, 7, 20)
		stopAfterCommand(p)
	}, func(p *peer) {
		p.examine(7, 7, 20)
		stopAfterCommand(p)
	}, func(p *peer) {
		p.examine(8, 7, 21)
		p.imap("UID FETCH 20 (UID ENVELOPE)", qaEnvelope(20, qaSubject))
		qaFetch(p, 20, testInquiry)
	}, func(p *peer) {
		p.examine(10, 7, 23)
		p.imap("UID FETCH 21:22 (UID ENVELOPE)", qaEnvelope(21, "unrelated")+"\r\n"+qaEnvelope(22, qaSubject))
		qaFetch(p, 22, qaReply, "<abc@example.org>")
	})
	w, err := mb.startTestWindow(t.Context())
	if err != nil || w == nil || w.next != 20 {
		t.Fatal("failed baseline")
	}
	items, err := mb.fetchInWindow(t.Context(), qaSubject, testInquiry, "", w)
	if err != nil || len(items) != 0 {
		t.Fatal("empty window")
	}
	items, err = mb.fetchInWindow(t.Context(), qaSubject, testInquiry, "", w)
	if err != nil || len(items) != 1 || !strings.HasSuffix(items[0].ID, ":7:20") {
		t.Fatalf("missing inquiry %v", err)
	}
	items, err = mb.fetchInWindow(t.Context(), qaSubject, qaReply, items[0].ID, w)
	if err != nil || len(items) != 1 || !strings.HasSuffix(items[0].ID, ":7:22") {
		t.Fatalf("missing reply %v", err)
	}
}

func TestTargetedWindowRefusesUnsafeCandidates(t *testing.T) {
	for _, tc := range []struct{ code, responses string }{
		{"different_subject", qaEnvelope(20, "another subject")},
		{"envelope_address", strings.Replace(qaEnvelope(20, qaSubject), "sales", "other", 1)},
		{"subject_duplicate", qaEnvelope(20, qaSubject) + "\r\n" + qaEnvelope(21, qaSubject)},
		{"epoch", ""},
		{"window", ""},
	} {
		t.Run(tc.code, func(t *testing.T) {
			mb := serve(t, func(p *peer) { p.examine(7, 7, 20); stopAfterCommand(p) }, func(p *peer) {
				switch tc.code {
				case "epoch":
					p.examine(9, 8, 22)
				case "window":
					p.examine(13, 7, 26)
					p.imap("UID SEARCH UID 20:25", "* SEARCH 20 21 22 23 24 25")
				default:
					p.examine(9, 7, 22)
					p.imap("UID FETCH 20:21 (UID ENVELOPE)", tc.responses)
				}
				stopAfterCommand(p)
			})
			w, err := mb.startTestWindow(t.Context())
			if err != nil {
				t.Fatal("baseline")
			}
			items, err := mb.fetchInWindow(t.Context(), qaSubject, testInquiry, "", w)
			if len(items) > 0 || TestFetchCode(err) != tc.code {
				t.Fatalf("got code %s", TestFetchCode(err))
			}
		})
	}
}
