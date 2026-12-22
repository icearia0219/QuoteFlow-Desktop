# 邮箱收发适配器

[配置与连接](../internal/mailbox/config.go) · [IMAP 收件](../internal/mailbox/imap.go) · [SMTP 发件](../internal/mailbox/smtp.go) · [本地协议测试](../internal/mailbox/protocol_test.go)

## 适用范围

使用专门的测试邮箱，确认服务商允许 IMAP LOGIN 和 SMTP AUTH PLAIN 或 LOGIN。仅支持直接建立 TLS 连接的端点，常见端口为 IMAP 993、SMTP 465。具体地址以邮箱服务商为准。[RFC 8314](https://www.rfc-editor.org/rfc/rfc8314.html#section-3) 描述了这种连接方式。适配器不支持明文、STARTTLS、OAuth 或仅提供网页 API 的邮箱。

| Config 字段 | 含义 | 示例 |
| --- | --- | --- |
| Address | 发件邮箱，单个 ASCII 地址 | `sales@example.org` |
| Username | 收发共用的登录名，留空使用 Address | `sales@example.org` |
| Password | 服务商签发的客户端授权码 | 仅保存在可信运行环境 |
| IMAP | 收件主机和端口 | `imap.example.org:993` |
| SMTP | 发件主机和端口 | `smtp.example.org:465` |

示例域名不提供测试服务。授权码不要写进源码、截图、Issue 或聊天。管理员应核实两个主机的归属，避免将客户提交的网址作为邮件端点。`Validate` 只检查格式。建立连接时使用系统信任库，验证服务端证书与主机名，最低 TLS 1.2。连接超时 10 秒，收件一次最长 45 秒，发件一次最长 30 秒，调用方可提前取消。

## 收件行为

- 仅读取 `INBOX`。通过 [go-imap/v2](https://pkg.go.dev/github.com/emersion/go-imap/v2@v2.0.0-beta.10/imapclient) 使用 `EXAMINE` 和 `BODY.PEEK[]`，不主动标记已读，不删除原信。若服务端提供 [ID 扩展](https://www.rfc-editor.org/rfc/rfc2971.html#section-3.1)，登录后仅报告应用名 QuoteFlow。
- 每批 1 至 50 封。首次取最新一批，按 UID 升序返回，较早的历史邮件不会自动回补。后续从上次 UID 之后按升序分页，允许 UID 有间隔。游标含账号和服务器摘要、[UIDVALIDITY 与 UID](https://www.rfc-editor.org/rfc/rfc9051.html#section-2.3.1.1)。账号、IMAP 主机或 UIDVALIDITY 改变时重新初始化，同一封邮件可能再次出现。
- 先查 `RFC822.SIZE`。零字节或超过 2 MiB 的邮件只返回标识，`Raw` 为空，跳过正文下载。其他邮件返回完整原始内容，包含可能存在的附件。此适配器不解析 HTML 或附件，也不验证邮件发件人的真实身份。
- 同步中断、缺失大小或正文长度不符会放弃整批，返回原游标。应在整批成功处理后保存新游标。服务端必须提供 UIDVALIDITY 和 UIDNEXT。适配器不提供 IDLE 推送或持久化。

## 发件与回执

仅支持一个收件人、UTF-8 纯文本、最多 30,000 字节的正文和 240 个字符的主题。空主题使用“询价回复”。标题按 [RFC 2047](https://www.rfc-editor.org/rfc/rfc2047.html#section-2) 折行编码。不会携带抄送、附件或原信的会话头，也不会主动向已发送文件夹追加副本。

发送标识与发件邮箱共同生成稳定的 Message-ID。每次独立发送应分配不同标识。重复提交同一个 Message-ID 仍可能产生多封邮件。适配器本身不自动重试。

| 结果 | 如何处理 |
| --- | --- |
| DATA 最终返回 250 | [SMTP 服务端已接收](https://www.rfc-editor.org/rfc/rfc5321.html#section-6.1)。实际到达和阅读状态未知。后续 QUIT 断线不改变结果。 |
| 明确拒绝或提交前中断 | 核对授权、地址和配额，再决定是否重新提交。适配器不返回原始服务端报错。 |
| `ErrSubmissionUnknown` | 提交后缺少明确回执。先查服务商发件记录或与收件方核对，避免重复发送。 |

## 本地验证

运行 `go test -count=1 ./internal/mailbox`。测试只连接回环地址上的临时 TLS 服务，使用一次性证书和虚构账号。覆盖只读分页、UIDVALIDITY 变化、过大邮件、断线和游标保护、取消及证书校验、单收件人和头部注入拦截、中文长标题、两种 SMTP 认证、明确拒绝与回执不明。未使用真实服务商账号验证兼容性。
