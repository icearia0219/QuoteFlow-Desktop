package mailbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

var testSubject = regexp.MustCompile("^(QuoteFlow QA [A-Z2-7]{26}|礼品盒询价 QF-[A-Z2-7]{16})$")

const testInquiry = "小号白色礼品盒100个多少钱？"

type testFetchFailure struct{ code, message string }

func (e testFetchFailure) Error() string { return e.message }

// TestFetchCode only emits internal stage names, never remote error text.
func TestFetchCode(err error) string {
	var failure testFetchFailure
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &failure):
		return failure.code
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "unknown"
	}
}

// FetchTestInquiry reads only the self-addressed QA inquiry. Unlike Fetch,
// a missing result does not return a cursor or advance normal synchronization.
func (c Config) FetchTestInquiry(ctx context.Context, subject, body string) ([]Item, error) {
	return (transport{Config: c}).fetchTest(ctx, subject, body, "")
}

// FetchTestReply verifies a reply with the same subject delivered after the
// original inquiry. The previously returned Item.ID pins the account and epoch.
func (c Config) FetchTestReply(ctx context.Context, subject, body, inquiryID string) ([]Item, error) {
	if inquiryID == "" {
		return nil, testFetchFailure{"missing_original", "缺少测试询价标识"}
	}
	return (transport{Config: c}).fetchTest(ctx, subject, body, inquiryID)
}

// TestWindow is a read-only lower bound captured before submitting the
// inquiry. It stores no password, header, message body or mailbox address.
type TestWindow struct {
	prefix string
	next   imap.UID
}

func (c Config) StartTestWindow(ctx context.Context) (*TestWindow, error) {
	return (transport{Config: c}).startTestWindow(ctx)
}
func (t transport) startTestWindow(ctx context.Context) (*TestWindow, error) {
	if t.login() != t.Address {
		return nil, testFetchFailure{"config", "仅支持本人测试"}
	}
	var w *TestWindow
	_, err := t.withTestInbox(ctx, func(_ *imapclient.Client, box *imap.SelectData, prefix string) ([]Item, error) {
		w = &TestWindow{prefix, box.UIDNext}
		return nil, nil
	})
	return w, err
}

func (t transport) withTestInbox(ctx context.Context, read func(*imapclient.Client, *imap.SelectData, string) ([]Item, error)) ([]Item, error) {
	if err := t.Validate(); err != nil {
		return nil, testFetchFailure{"config", "邮箱配置未通过验证"}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	conn, closeConn, err := t.connect(ctx, t.IMAP)
	if err != nil {
		return nil, testFetchFailure{"tls", "收件连接失败"}
	}
	defer closeConn()
	cl := imapclient.New(conn, nil)
	defer cl.Close()
	if err := t.loginIMAP(ctx, cl); err != nil {
		return nil, testFetchFailure{"login", "收件登录失败"}
	}
	box, err := examineInbox(ctx, cl)
	if err != nil {
		return nil, testFetchFailure{"examine", "只读打开收件箱失败"}
	}
	// Same identity as Fetch, including UIDVALIDITY after a mailbox reset.
	account := sha256.Sum256([]byte(t.IMAP + "\x00" + t.Address + "\x00" + t.login()))
	prefix := fmt.Sprintf("%x:%d:", account[:12], box.UIDValidity)
	return read(cl, box, prefix)
}

// Fetch checks an inquiry first, then its reply by the previously verified ID.
func (w TestWindow) Fetch(ctx context.Context, c Config, subject, body, inquiryID string) ([]Item, error) {
	return (transport{Config: c}).fetchInWindow(ctx, subject, body, inquiryID, &w)
}

func (t transport) fetchTest(ctx context.Context, subject, body, inquiryID string) ([]Item, error) {
	return t.fetchInWindow(ctx, subject, body, inquiryID, nil)
}

func (t transport) fetchInWindow(ctx context.Context, subject, body, inquiryID string, window *TestWindow) ([]Item, error) {
	if err := t.Validate(); err != nil {
		return nil, testFetchFailure{"config", "邮箱配置未通过验证"}
	}
	if t.login() != t.Address || !testSubject.MatchString(subject) ||
		(inquiryID == "" && body != testInquiry) ||
		(inquiryID != "" && (!strings.Contains(body, "520") || len(body) > 4096 || !utf8.ValidString(body))) {
		return nil, testFetchFailure{"input", "仅允许核对本次自发自收的测试询价或报价"}
	}
	return t.withTestInbox(ctx, func(cl *imapclient.Client, box *imap.SelectData, prefix string) ([]Item, error) {
		var original imap.UID
		if inquiryID != "" {
			suffix, ok := strings.CutPrefix(inquiryID, prefix)
			n, err := strconv.ParseUint(suffix, 10, 32)
			if !ok || err != nil || n == 0 || imap.UID(n) >= box.UIDNext {
				return nil, testFetchFailure{"original", "原测试询价与当前邮箱或收件箱不匹配"}
			}
			original = imap.UID(n)
		}
		if box.NumMessages == 0 {
			return nil, nil
		}
		var uid imap.UID
		var err error
		if window != nil {
			if window.prefix != prefix || window.next == 0 || window.next > box.UIDNext || (original != 0 && original < window.next) {
				return nil, testFetchFailure{"epoch", "收件箱标识或测试窗口已变化"}
			}
			uid, err = t.newTestMessage(cl, box, prefix, max(window.next, original+1), subject, original != 0)
		} else {
			uid, err = t.resumedTestMessage(cl, box, subject, original)
		}
		if err != nil || uid == 0 {
			return nil, err
		}
		items, err := fetchItems(cl, []imap.UID{uid}, prefix)
		if err != nil || len(items) != 1 {
			return nil, testFetchFailure{"fetch_body", "无法取得唯一测试信，请检查收件箱"}
		}
		m, err := mail.ReadMessage(bytes.NewReader(items[0].Raw))
		if err != nil {
			return nil, testFetchFailure{"message", "测试邮件格式不完整"}
		}
		if err := t.checkTestHeader(m.Header, subject, original != 0); err != nil {
			return nil, err
		}
		if err := checkTestBody(m, body); err != nil {
			return nil, err
		}
		return items, nil
	})
}

func (t transport) resumedTestMessage(cl *imapclient.Client, box *imap.SelectData, subject string, original imap.UID) (imap.UID, error) {
	uid, err := findTestMessage(cl, box, subject, original)
	if err != nil {
		return 0, err
	}
	if uid == 0 {
		return 0, nil
	}
	// Even a SUBJECT search may return substring matches. Read the routing
	// headers before allowing a BODY.PEEK[] for this single UID.
	heads, err := testHeaders(cl, imap.UIDSetNum(uid), []string{"SUBJECT", "FROM", "TO", "CC", "BCC", "IN-REPLY-TO"})
	if err != nil {
		return 0, err
	}
	if len(heads) != 1 || heads[uid] == nil {
		return 0, testFetchFailure{"routing_count", "未取得唯一测试信头"}
	}
	if err := t.checkTestHeader(heads[uid], subject, original != 0); err != nil {
		return 0, err
	}
	return uid, nil
}

// A fresh trial does not depend on SUBJECT search or even the provider's
// search index. Inspect routing information only in the closed arrival window.
func (t transport) newTestMessage(cl *imapclient.Client, box *imap.SelectData, prefix string, first imap.UID, subject string, reply bool) (imap.UID, error) {
	if first >= box.UIDNext {
		return 0, nil
	}
	ids := imap.UIDSet{{Start: first, Stop: box.UIDNext - 1}}
	if box.UIDNext-first > 5 {
		// UIDs may have gaps. Bound by actual number of arrivals, never
		// enumerate an unbounded interval or page into older messages.
		uids, err := pageUIDs(cl, box, prefix, prefix+strconv.FormatUint(uint64(first-1), 10), 6)
		if err != nil || len(uids) > 5 {
			return 0, testFetchFailure{"window", "新增邮件范围无法确认或超过五封"}
		}
		if len(uids) == 0 {
			return 0, nil
		}
		ids = imap.UIDSetNum(uids...)
	}
	data, err := cl.Fetch(ids, &imap.FetchOptions{UID: true, Envelope: true}).Collect()
	if err != nil || len(data) > 5 {
		return 0, testFetchFailure{"envelope", "无法读取测试窗口的信头"}
	}
	var candidate imap.UID
	for _, m := range data {
		if !ids.Contains(m.UID) || m.Envelope == nil {
			return 0, testFetchFailure{"envelope_range", "返回的信头范围异常"}
		}
		env := m.Envelope
		if env.Subject != subject {
			continue
		}
		if candidate != 0 {
			return 0, testFetchFailure{"subject_duplicate", "新增邮件有多封主题完全相同"}
		}
		if len(env.From) != 1 || len(env.To) != 1 || !strings.EqualFold(env.From[0].Addr(), t.Address) || !strings.EqualFold(env.To[0].Addr(), t.Address) || len(env.Cc)+len(env.Bcc) != 0 || len(env.InReplyTo) > 1 || (!reply && len(env.InReplyTo) > 0) {
			return 0, testFetchFailure{"envelope_address", "测试信收发地址或回复关系异常"}
		}
		candidate = m.UID
	}
	if candidate == 0 {
		return 0, testFetchFailure{"different_subject", "收件箱位置变化，未找到唯一测试主题"}
	}
	return candidate, nil
}

func findTestMessage(cl *imapclient.Client, box *imap.SelectData, subject string, original imap.UID) (imap.UID, error) {
	// Search for the high-entropy word alone. Some servers tokenize the
	// query at spaces, matching unrelated subjects containing "QuoteFlow".
	query := &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: strings.TrimPrefix(strings.TrimPrefix(subject, "QuoteFlow QA "), "礼品盒询价 QF-")}}}
	result, err := cl.UIDSearch(query, nil).Wait()
	var set imap.UIDSet
	if err == nil {
		var ok bool
		set, ok = result.All.(imap.UIDSet)
		if !ok || set.Dynamic() {
			return 0, testFetchFailure{"index_set", "测试信索引格式异常"}
		}
	}
	var candidate imap.UID
	ambiguous := false
	for _, r := range set {
		if r.Start == 0 || r.Stop >= box.UIDNext || r.Start > r.Stop {
			return 0, testFetchFailure{"index_range", "测试信索引越界"}
		}
		first := max(r.Start, original+1)
		if r.Stop >= first {
			if first != r.Stop || candidate != 0 {
				ambiguous = true
			}
			candidate = first
		}
	}
	if !ambiguous && (candidate != 0 || box.UIDNext == original+1) {
		return candidate, nil
	}
	// When search is unavailable, empty or over-broad, compare only exact
	// subjects inside the approved five-message window. Never pick the first
	// hit or use a search result alone to authorize a body download.
	candidate = 0
	first := box.NumMessages - min(box.NumMessages, uint32(5)) + 1
	heads, err := testHeaders(cl, imap.SeqSet{{Start: first, Stop: box.NumMessages}}, []string{"SUBJECT"})
	if err != nil {
		return 0, err
	}
	for uid, h := range heads {
		if uid <= original || uid >= box.UIDNext || !testSubjectOK(h, subject) {
			continue
		}
		if candidate != 0 {
			return 0, testFetchFailure{"subject_duplicate", "测试主题匹配多封邮件"}
		}
		candidate = uid
	}
	return candidate, nil
}

func testHeaders(cl *imapclient.Client, set imap.NumSet, fields []string) (map[imap.UID]mail.Header, error) {
	stage := "routing_"
	if len(fields) == 1 {
		stage = "recent_"
	}
	section := &imap.FetchItemBodySection{Peek: true, Specifier: imap.PartSpecifierHeader, HeaderFields: fields}
	cmd := cl.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}})
	defer cmd.Close()
	headers := make(map[imap.UID]mail.Header)
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		var uid imap.UID
		var header mail.Header
		for part := msg.Next(); part != nil; part = msg.Next() {
			switch x := part.(type) {
			case imapclient.FetchItemDataUID:
				uid = x.UID
			case imapclient.FetchItemDataBodySection:
				if !sameTestFields(x, section) {
					return nil, testFetchFailure{stage + "fields", "返回的信头范围与请求不符"}
				}
				if x.Literal == nil || x.Literal.Size() > 64<<10 || header != nil {
					return nil, testFetchFailure{stage + "size", "信头为空、过大或重复"}
				}
				m, err := mail.ReadMessage(x.Literal)
				if err != nil {
					return nil, testFetchFailure{stage + "format", "无法读取信头格式"}
				}
				header = m.Header
			}
		}
		if uid == 0 || header == nil || headers[uid] != nil || len(headers) >= 5 {
			return nil, testFetchFailure{stage + "index", "返回的信头或索引异常"}
		}
		headers[uid] = header
	}
	if err := cmd.Close(); err != nil {
		return nil, testFetchFailure{stage + "command", "收件服务器未完成信头请求"}
	}
	return headers, nil
}

func sameTestFields(x imapclient.FetchItemDataBodySection, expected *imap.FetchItemBodySection) bool {
	if x.Section == nil {
		return false
	}
	if x.MatchCommand(expected) {
		return true
	}
	// Only field order and case may vary. Keep the library's checks for
	// section kind, part, NOT lists and offsets.
	normalized := func(names []string) []string {
		fields := make([]string, len(names))
		for i, name := range names {
			fields[i] = strings.ToUpper(name)
		}
		slices.Sort(fields)
		return fields
	}
	actual, want := *x.Section, *expected
	actual.HeaderFields = normalized(actual.HeaderFields)
	want.HeaderFields = normalized(want.HeaderFields)
	x.Section = &actual
	return x.MatchCommand(&want)
}

func testSubjectOK(h mail.Header, subject string) bool {
	decoded, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	return err == nil && len(textproto.MIMEHeader(h).Values("Subject")) == 1 && decoded == subject
}

func (t transport) checkTestHeader(h mail.Header, subject string, reply bool) error {
	mh := textproto.MIMEHeader(h)
	if !testSubjectOK(h, subject) {
		return testFetchFailure{"subject", "测试信主题不符"}
	}
	for _, key := range []string{"Cc", "Bcc"} {
		for _, v := range mh.Values(key) {
			if strings.TrimSpace(v) != "" {
				return testFetchFailure{"copy", "测试信中存在抄送或密送地址"}
			}
		}
	}
	for _, key := range []string{"From", "To"} {
		a, err := mail.ParseAddress(h.Get(key))
		if err != nil || len(mh.Values(key)) != 1 || !strings.EqualFold(a.Address, t.Address) {
			return testFetchFailure{strings.ToLower(key), "测试信地址不符"}
		}
	}
	// A provider may strip In-Reply-To. In that case the prior UID,
	// unguessable subject, exact body and both addresses still have to match.
	refs := mh.Values("In-Reply-To")
	if len(refs) == 0 || (reply && len(refs) == 1 && ValidReplyID(refs[0])) {
		return nil
	}
	return testFetchFailure{"reference", "测试信的回复标识异常"}
}

// Only the single-part UTF-8 text generated by the product is eligible.
// Return the original bytes so the workspace still runs its full MIME parser.
func checkTestBody(m *mail.Message, body string) error {
	h := textproto.MIMEHeader(m.Header)
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || kind != "text/plain" || !strings.EqualFold(params["charset"], "utf-8") ||
		len(h.Values("Content-Type")) != 1 || len(h.Values("Content-Transfer-Encoding")) > 1 || h.Get("Content-Disposition") != "" {
		return testFetchFailure{"mime", "测试信正文类型不符"}
	}
	r := m.Body
	switch strings.ToLower(h.Get("Content-Transfer-Encoding")) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "", "7bit", "8bit":
	default:
		return testFetchFailure{"encoding", "测试信正文编码不支持"}
	}
	b, err := io.ReadAll(io.LimitReader(r, 8193))
	if err != nil || len(b) > 8192 {
		return testFetchFailure{"decode", "测试信正文过长或解码失败"}
	}
	if strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")) != strings.TrimSpace(body) {
		return testFetchFailure{"body", "测试信正文与本次预期不符"}
	}
	return nil
}
