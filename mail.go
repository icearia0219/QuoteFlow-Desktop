package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/observe"
)

const (
	maxMailFile  = 2 << 20
	maxMailText  = 30000
	maxMailDepth = 4
	maxMailParts = 32
)

// Preview is intentionally read-only. A From header is a routing hint, not
// proof of identity. No customer, quote, reply or model run is created here.
type MailPreview struct {
	Sender      string   `json:"sender"`
	Name        string   `json:"name"`
	Subject     string   `json:"subject"`
	Text        string   `json:"text"`
	SentAt      string   `json:"sentAt"`
	ExternalID  string   `json:"externalId"`
	Attachments int      `json:"attachments"`
	References  []string `json:"references,omitempty"`
	Proof       string   `json:"proof,omitempty"`
	messageID   string
}

var (
	errMailSize     = errors.New("请选择非空且不超过 2 MB 的 .eml 文件")
	errMailFormat   = errors.New("邮件格式不完整，请重新导出原始 .eml 文件")
	errMailSender   = errors.New("请确认邮件只有一位发件人，且邮箱地址完整")
	errMailText     = errors.New("未找到可用的纯文本正文。仅含 HTML 或附件时，请复制询价文字手动录入")
	errMailComplex  = errors.New("邮件层级或分段过多，请单独复制本次询价文字")
	errMailEncoding = errors.New("正文编码无法读取，请导出 UTF-8 纯文本邮件或手动录入")
	mailAddressRE   = regexp.MustCompile("^[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9.-]+$")
	mailIDRE        = regexp.MustCompile(`^<[^<>\s@]+@[^<>\s@]+>$`)
)

func mountMail(api *gin.RouterGroup) {
	api.GET("/mail/thread", readMailThread)
	api.POST("/mail/preview", func(c *gin.Context) {
		span := observe.Begin(c.Request.Context(), "mail", "preview_eml")
		reject := func(err error) {
			span.End("error", "validation")
			fail(c, err)
		}
		if typ := c.ContentType(); typ != "application/octet-stream" && typ != "message/rfc822" {
			reject(errors.New("请上传原始 .eml 文件"))
			return
		}
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxMailFile+1))
		if err != nil {
			reject(errMailSize)
			return
		}
		v, err := parseMail(raw)
		if err != nil {
			reject(err)
			return
		}
		span.End("success", "")
		if _, ok := c.Get("requestScope"); ok {
			v.Proof = mailProof(scope(c).actor, record(c).ID, v)
		}
		c.JSON(http.StatusOK, v)
	})
}

// Reject headers and text containing controls that can disguise addresses,
// move content to a different header, or reverse the displayed text.
func validMailString(s string, max int, multiline bool) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max &&
		strings.IndexFunc(s, func(r rune) bool {
			if multiline && (r == '\n' || r == '\t') {
				return false
			}
			return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
		}) == -1
}

func validMailbox(s string) bool {
	if len(s) > 254 || !mailAddressRE.MatchString(s) || strings.Contains(s, "..") {
		return false
	}
	local, domain, _ := strings.Cut(s, "@")
	if len(local) > 64 || local[0] == '.' || strings.HasSuffix(local, ".") || !strings.Contains(domain, ".") {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

func parseMail(raw []byte) (MailPreview, error) {
	var v MailPreview
	if len(raw) == 0 || len(raw) > maxMailFile {
		return v, errMailSize
	}
	head := raw[:min(len(raw), 64<<10)]
	if !bytes.Contains(head, []byte("\n\n")) && !bytes.Contains(head, []byte("\r\n\r\n")) {
		return v, errMailFormat
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return v, errMailFormat
	}
	h := textproto.MIMEHeader(m.Header)
	if len(h.Values("From")) != 1 {
		return v, errMailSender
	}
	for _, key := range []string{"Subject", "Date", "Message-ID"} {
		if len(h.Values(key)) > 1 {
			return v, errMailFormat
		}
	}
	from, err := mail.ParseAddress(h.Get("From"))
	if err != nil || !validMailbox(from.Address) || !validMailString(from.Name, 100, false) {
		return v, errMailSender
	}
	v.Sender = strings.ToLower(from.Address)
	v.Name = strings.TrimSpace(from.Name)
	subject, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if err != nil || !validMailString(subject, 200, false) {
		return v, errors.New("主题过长或编码不支持，请使用 200 字以内的 UTF-8 主题")
	}
	v.Subject = strings.TrimSpace(subject)
	if rawDate := h.Get("Date"); rawDate != "" {
		date, err := mail.ParseDate(rawDate)
		if err != nil || date.Year() < 1900 || date.In(zone).Year() > 9999 {
			return v, errors.New("无法识别邮件日期，请核对原始文件")
		}
		v.SentAt = date.In(zone).Format(time.RFC3339)
	}
	// Namespace the ID by sender so an unrelated sender reusing a Message-ID
	// cannot hide this inquiry. Without an ID only identical files deduplicate.
	if mid := strings.TrimSpace(h.Get("Message-ID")); mid != "" {
		if len(mid) > 998 || !mailIDRE.MatchString(mid) || strings.IndexFunc(mid, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			return v, errors.New("邮件标识格式不正确，请重新导出原邮件或手动录入")
		}
		v.messageID = mid
		v.ExternalID = mailExternalID(v.Sender, mid)
	} else {
		digest := sha256.Sum256(raw)
		v.ExternalID = "eml:" + hex.EncodeToString(digest[:])
	}
	v.References = mailReferences(h, v.Sender)
	p := mailParts{}
	if err := p.read(h, m.Body, 0); err != nil {
		return MailPreview{}, err
	}
	if p.text == "" {
		return MailPreview{}, errMailText
	}
	v.Text = p.text
	v.Attachments = p.attachments
	return v, nil
}

type mailParts struct {
	count, attachments int
	text               string
}

func (p *mailParts) read(h textproto.MIMEHeader, body io.Reader, depth int) error {
	p.count++
	if p.count > maxMailParts || depth > maxMailDepth {
		return errMailComplex
	}
	for _, key := range []string{"Content-Type", "Content-Disposition", "Content-Transfer-Encoding"} {
		if len(h.Values(key)) > 1 {
			return errMailFormat
		}
	}
	ct := h.Get("Content-Type")
	if ct == "" {
		ct = "text/plain"
	}
	kind, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return errMailFormat
	}
	disposition, options, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err != nil && h.Get("Content-Disposition") != "" {
		return errMailFormat
	}
	if (disposition != "" && disposition != "inline") || options["filename"] != "" || params["name"] != "" {
		p.attachments++
		return nil
	}
	switch kind {
	case "multipart/mixed", "multipart/alternative", "multipart/related":
		boundary := params["boundary"]
		if boundary == "" || len(boundary) > 70 {
			return errMailFormat
		}
		m := multipart.NewReader(body, boundary)
		for {
			part, err := m.NextRawPart()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return errMailFormat
			}
			if err := p.read(part.Header, part, depth+1); err != nil {
				return err
			}
		}
	case "text/html":
		// Never interpret HTML, load remote images or follow links.
		return nil
	case "text/plain":
		switch strings.ToLower(params["charset"]) {
		case "", "utf-8", "utf8", "us-ascii":
		default:
			return errMailEncoding
		}
	default:
		// Attached messages, documents, images and unsupported structures
		// cannot contribute text or replace the outer sender.
		p.attachments++
		return nil
	}

	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "", "7bit", "8bit", "binary":
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	default:
		return errMailEncoding
	}
	b, err := io.ReadAll(io.LimitReader(body, maxMailText+1))
	if err != nil {
		return errMailEncoding
	}
	if len(b) > maxMailText {
		return errors.New("邮件正文超过 30,000 字节，请复制本次询价文字分批录入")
	}
	s := strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r\n", "\n")
	if !validMailString(s, maxMailText, true) {
		return errMailEncoding
	}
	if s = strings.TrimSpace(s); s != "" {
		if p.text != "" {
			return errors.New("邮件中有多段纯文本，请手工选择本次询价文字录入")
		}
		p.text = s
	}
	return nil
}
