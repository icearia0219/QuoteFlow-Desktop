//go:build qfmailqa && windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"quoteflow/internal/localinput"
	"quoteflow/internal/mailbox"
)

var resumeQA = flag.Bool("qq-resume", false, "Resume an existing self-addressed inquiry by its random subject, never resubmit the inquiry")

// Run only via scripts/check-workspace-mail.ps1. Never included in production
// executables or normal tests. The temporary workspace is deleted by t.TempDir.
func TestQQWorkspaceLive(t *testing.T) {
	old := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(old)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal("无法读取本机验证程序路径")
	}
	file, err := os.OpenFile(exe+".steps", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("本次验证已有记录。为防止重复发送，请先核对结果。")
	}
	defer file.Close()
	step := func(code string) {
		// Only fixed stage codes. Never write input, email headers, bodies or tokens.
		fmt.Fprintln(file, time.Now().UTC().Format(time.RFC3339), code)
		file.Sync()
		if text := map[string]string{
			"login": "两项登录通过。", "sent": "询价已提交。等待测试邮件进入收件箱，请勿重发。",
			"workspace": "已创建临时个人工作区和测试商品。", "synced": "已同步一封，第二次同步新增零封。",
			"priced":   "已认领并核价。100 个 × 5.20 元 = 520 元。",
			"draft":    "已确认这份测试报价并保存回复草稿。未确认发送的请求已拦截。",
			"accepted": "报价回复已由服务器受理，请勿重发。",
			"trace":    "重新登录后能查到回执和六步关联记录。正在只读检查入箱。",
			"received": "收件箱已匹配到唯一的报价回复，正文与本次草稿一致。",
			"cancel":   "已按你的选择停止。不会再发信。",
		}[code]; text != "" {
			fmt.Println(text)
		}
	}
	read := func() string {
		v, e := localinput.HiddenLine()
		if e != nil {
			step("console_failed")
			t.Fatal("请使用本机 Windows 终端，禁止从文件或管道输入")
		}
		return v
	}
	step("started")
	fmt.Println("QuoteFlow · QQ 邮箱工作区验收。账号和授权码均隐藏输入。")
	fmt.Println("测试仅向自己发信。请用无自动转发的测试账号。所有发送均需另行确认。")
	fmt.Println("程序只处理本次随机主题的测试信。必要时在内存中核对最近 5 封的必要信头。")
	fmt.Println("工作区含测试邮件和发件地址，正常退出后清理。不要强制结束。")
	fmt.Println("输入完整 @qq.com 邮箱并回车，直接回车退出。")
	addr := strings.ToLower(strings.TrimSpace(read()))
	if addr == "" {
		step("cancel")
		return
	}
	cfg := mailbox.Config{Address: addr, Username: addr, Password: "check", IMAP: "imap.qq.com:993", SMTP: "smtp.qq.com:465"}
	if !strings.HasSuffix(addr, "@qq.com") || cfg.Validate() != nil {
		step("address_invalid")
		t.Fatal("请使用完整 QQ 邮箱地址")
	}
	fmt.Println("请输入客户端授权码并回车。网页版 QQ 邮箱 → 设置 → 账号与安全 → 安全设置 → IMAP/SMTP → 生成授权码。")
	for {
		cfg.Password = strings.TrimSpace(read())
		if cfg.Password == "" {
			step("cancel")
			return
		}
		if len(cfg.Password) <= 256 && strings.IndexFunc(cfg.Password, func(r rune) bool { return r < 33 || r > 126 }) < 0 {
			break
		}
		step("format_invalid")
		fmt.Println("授权码格式不符，尚未登录。请切到英文输入法，只粘贴授权码，不含空格。直接回车退出。")
	}
	for _, protocol := range []string{"IMAP", "SMTP"} {
		if cfg.CheckProtocol(t.Context(), protocol, false) != nil {
			step(protocol + "_failed")
			t.Fatal(protocol + " 登录失败，未发信")
		}
	}
	step("login")
	var subject string
	var window *mailbox.TestWindow
	if *resumeQA {
		step("resume")
		fmt.Println("继续之前的询价，不会重发第一封。请粘贴原测试邮件完整主题或末尾随机标记。")
		fmt.Println("只在此输入测试信的主题，按回车确认定向查收。直接回车退出。")
		for {
			value := strings.TrimSpace(read())
			if value == "" {
				step("cancel")
				return
			}
			value = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(value), "QUOTEFLOW QA ")))
			if token := strings.TrimPrefix(strings.TrimPrefix(value, "礼品盒询价 "), "QF-"); regexp.MustCompile("^[A-Z2-7]{16}$").MatchString(token) {
				subject = "礼品盒询价 QF-" + token
				break
			}
			if regexp.MustCompile("^[A-Z2-7]{26}$").MatchString(value) {
				subject = "QuoteFlow QA " + value
				break
			}
			fmt.Println("格式不符。请输入主题末尾的 16 位或旧版 26 位标记。")
		}
	} else {
		var salt [10]byte
		rand.Read(salt[:])
		subject = "礼品盒询价 QF-" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(salt[:])
		fmt.Println("第 1 封 · 询价。收件人为刚才登录的本人邮箱。")
		fmt.Println("主题", subject)
		fmt.Println("正文", qaInquiry)
		fmt.Println("发送前只记收件箱位置。随后只在内存核对至多五封新增邮件的主题和收发信头，仅取匹配测试信的正文。")
		fmt.Println("同意向自己发这一封并定向同步，请输入大写 ASK 并回车。其他输入结束。")
		if read() != "ASK" {
			step("cancel")
			return
		}
		window, err = cfg.StartTestWindow(t.Context())
		if err != nil {
			step("baseline_" + mailbox.TestFetchCode(err))
			t.Fatal("未能记录初始收件位置，未发信")
		}
		step("baseline")
		step("submitting_inquiry")
		if cfg.Send(t.Context(), addr, subject, qaInquiry, rand.Text()) != nil {
			step("inquiry_uncertain")
			t.Fatal("请核对已发送邮件，程序不会重试")
		}
		step("sent")
	}
	// Do not retry an SMTP submission, even if the IMAP index falls behind.
	var parent, sourceID string
	// Poll outside the 40s interactive sync deadline. The second sync
	// reads the same UID from the mailbox again to exercise deduplication.
	var ready []mailbox.Item
	if window != nil {
		ready, err = waitTestArrival(t.Context(), step, *window, cfg, subject, qaInquiry, "")
		if err != nil {
			step("fetch_" + mailbox.TestFetchCode(err))
			t.Fatal("未能核对询价，程序不会重发。请检查 QQ 收件箱。")
		}
		if len(ready) != 1 {
			step("fetch_timeout")
			t.Fatal("收件箱未出现可确认的询价，请勿重发。")
		}
		step("inquiry_received")
	}
	receive := func(ctx context.Context) ([]mailbox.Item, error) {
		for n := 0; n < 6; n++ {
			if n != 0 {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(4 * time.Second):
				}
			}
			var items []mailbox.Item
			var e error
			switch {
			case ready != nil:
				items, ready = ready, nil
			case window != nil:
				items, e = window.Fetch(ctx, cfg, subject, qaInquiry, "")
			default:
				items, e = cfg.FetchTestInquiry(ctx, subject, qaInquiry)
			}
			if e != nil {
				step("fetch_" + mailbox.TestFetchCode(e))
				return nil, e
			}
			if len(items) == 0 {
				continue
			}
			if len(items) == 1 {
				p, err := parseMail(items[0].Raw)
				if err != nil || p.Subject != subject || p.Text != qaInquiry || !strings.EqualFold(p.Sender, addr) || (parent != "" && parent != p.messageID) {
					step("binding_failed")
					return nil, fmt.Errorf("unexpected message")
				}
				if sourceID != "" && items[0].ID != sourceID {
					step("uid_changed")
					return nil, fmt.Errorf("source UID changed")
				}
				sourceID = items[0].ID
				parent = p.messageID
			}
			return items, nil
		}
		step("fetch_timeout")
		return nil, nil
	}
	q := mailTrial{cfg: cfg, subject: subject, progress: step, receive: receive,
		review: func(reply string) bool {
			fmt.Println("核对报价 · 不发送。客户为虚构测试客户，商品为小号白色礼品盒。")
			fmt.Println(reply)
			fmt.Println("要在临时工作区确认报价、保存草稿，请输入大写 OK 并回车。其他输入停止。")
			return read() == "OK"
		},
		confirm: func(reply string) bool {
			fmt.Println("第 2 封 · 回复。收件人仍为本人，主题与刚才的询价相同。")
			fmt.Println("完整正文", reply)
			fmt.Println("只确认向自己发这封回复，请输入大写 SEND 并回车。其他输入结束。")
			if read() != "SEND" {
				return false
			}
			step("submitting_reply")
			return true
		}}
	body := q.execute(t)
	if body == "" {
		step("cancel")
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 130*time.Second)
	defer cancel()
	for n := 0; n < 7; n++ {
		if n != 0 {
			time.Sleep(4 * time.Second)
		}
		var items []mailbox.Item
		var err error
		if window != nil {
			items, err = waitTestArrival(ctx, step, *window, cfg, subject, body, sourceID)
			if err == nil && len(items) == 0 {
				break
			}
		} else {
			items, err = cfg.FetchTestReply(ctx, subject, body, sourceID)
		}
		if err != nil || len(items) > 1 {
			step("reply_check_" + mailbox.TestFetchCode(err))
			t.Fatal("回信检查失败，请查看收件箱。请勿重发。")
		}
		if len(items) == 0 {
			continue
		}
		p, e := parseMail(items[0].Raw)
		if e != nil || p.Subject != subject || p.Text != body || !strings.EqualFold(p.Sender, addr) || p.messageID != "" && p.messageID == parent {
			step("reply_mismatch")
			t.Fatal("回信与本次草稿不一致，请人工核实")
		}
		linked := false
		for _, v := range p.References {
			if v == mailExternalID(p.Sender, parent) && parent != "" {
				linked = true
			}
		}
		if linked {
			step("thread_linked")
		} else {
			step("thread_header_unverified")
		}
		step("received")
		return
	}
	step("reply_check_timeout")
	t.Fatal("未能自动核对收件箱，请人工核实。请勿重发。")
}

func waitTestArrival(ctx context.Context, step func(string), window mailbox.TestWindow, cfg mailbox.Config, subject, body, original string) ([]mailbox.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	last := ""
	for n := 0; n < 13; n++ {
		if n != 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(min(n*2, 9)) * time.Second):
			}
		}
		items, err := window.Fetch(ctx, cfg, subject, body, original)
		if len(items) > 0 {
			return items, err
		}
		code := "waiting_arrival"
		if err != nil {
			if mailbox.TestFetchCode(err) != "different_subject" {
				return nil, err
			}
			code = "waiting_exact_subject"
		}
		if last != code {
			step(code)
			last = code
		}
		if n == 3 {
			fmt.Println("还在等待收件箱同步。如测试信被分类，可将这封信移至收件箱。请勿重新发送。")
		}
	}
	return nil, nil
}
