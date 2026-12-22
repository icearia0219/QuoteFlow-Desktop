// qfmailcheck is a standalone diagnostic. It never accesses an app workspace.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"quoteflow/internal/mailbox"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, hiddenLine, mailbox.Config.CheckProtocol, mailbox.Config.CheckSelfDelivery)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, output io.Writer, read func() (string, error), check func(mailbox.Config, context.Context, string, bool) error, deliver func(mailbox.Config, context.Context) error) int {
	say := func(line string) { fmt.Fprintln(output, line) }
	flags := flag.NewFlagSet("qfmailcheck", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	provider := flags.String("provider", "", "qq or exmail")
	tlsOnly := flags.Bool("tls-only", false, "skip login")
	if flags.Parse(args) != nil || flags.NArg() != 0 || (*provider != "qq" && *provider != "exmail") {
		say("用法 qfmailcheck -provider qq|exmail [-tls-only]。邮箱和授权码只能在 Windows 终端交互输入。")
		return 13
	}
	domain := "qq.com"
	if *provider == "exmail" {
		domain = "exmail.qq.com"
	}
	c := mailbox.Config{IMAP: "imap." + domain + ":993", SMTP: "smtp." + domain + ":465"}
	if !*tlsOnly {
		say("仅使用独立测试邮箱。账号和授权码均隐藏输入，不写入工作区。登录后默认不收发。")
		say("输入完整测试邮箱地址后按回车。直接回车取消。")
		line, err := read()
		if ctx.Err() != nil {
			return 12
		}
		if err != nil {
			say("请在本机 Windows 控制台手动输入，禁止重定向。")
			return 13
		}
		c.Address = strings.TrimSpace(line)
		if c.Address == "" {
			return 12
		}
		c.Password = "check-format"
		if c.Validate() != nil || strings.HasSuffix(strings.ToLower(c.Address), "@qq.com") != (*provider == "qq") {
			say("请检查地址与所选服务商是否一致。")
			return 13
		}
		if *provider == "qq" {
			say("授权码是 QQ 邮箱给第三方客户端使用的专用密码。")
			say("在网页版 QQ 邮箱打开 设置 → 账号与安全 → 安全设置，开启 IMAP/SMTP，生成授权码。")
		}
		say("输入客户端授权码后按回车。请勿使用网页登录密码或短信验证码。")
		c.Password, err = read()
		if ctx.Err() != nil {
			return 12
		}
		if err != nil {
			return 13
		}
		if c.Password == "" {
			return 12
		}
		if len(c.Password) > 256 || strings.IndexFunc(c.Password, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
			say("授权码格式不正确，请检查空格、长度和字符。")
			return 13
		}
	}
	for _, protocol := range []string{"IMAP", "SMTP"} {
		if ctx.Err() != nil {
			return 12
		}
		say("正在检查 " + protocol + "…")
		err := check(c, ctx, protocol, *tlsOnly)
		if ctx.Err() != nil {
			return 12
		}
		if err != nil {
			if *tlsOnly || errors.Is(err, mailbox.ErrCheckTLS) {
				say(protocol + " TLS 连接失败，请检查网络、证书和服务状态。")
				return 20
			}
			say(protocol + " 登录验证未通过，请检查服务是否开启、授权码及网络。")
			if protocol == "IMAP" {
				return 21
			}
			return 22
		}
		if *tlsOnly {
			say(protocol + " TLS 通过，未登录。")
		} else {
			say(protocol + " 登录验证通过。")
		}
	}
	if *tlsOnly {
		return 10
	}
	say("可选自发自收测试，只向刚登录的邮箱发送一封 QuoteFlow 测试信，然后在收件箱搜索该信的随机标识。不读取邮件正文。请确认测试邮箱没有自动转发。")
	say("输入大写 SEND 并回车确认本次发送（隐藏输入）。直接回车仅验证登录。")
	answer, err := read()
	if ctx.Err() != nil || err != nil {
		return 12
	}
	if answer != "SEND" {
		say("未发送邮件。")
		if answer == "" {
			return 11
		}
		return 12
	}
	say("正在提交一封测试信并等待回查，不会自动重发。")
	switch err := deliver(c, ctx); {
	case err == nil:
		say("已通过。SMTP 已受理，收件箱找到唯一测试标识。")
		return 0
	case errors.Is(err, mailbox.ErrSubmissionUnknown):
		say("提交结果不明，请人工核实发件记录，避免重复发送。")
		return 24
	case errors.Is(err, mailbox.ErrNotReceived):
		say("SMTP 已受理，按邮件编号和随机主题都未找到。请在收件箱及垃圾邮件搜索 QuoteFlow，请勿重发。")
		return 25
	case errors.Is(err, mailbox.ErrCheckInbox):
		say("SMTP 已受理，收件箱回查失败或结果不唯一，请人工核实。")
		return 26
	default:
		say("提交失败，请核实服务状态和发件记录。")
		return 23
	}
}
