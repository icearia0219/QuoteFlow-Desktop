# QuoteFlow · Quotes and follow-ups

[Download for Windows](https://github.com/icearia0219/QuoteFlow-Desktop/releases/latest)　·　[中文](README.md)　·　[Quick start](#quick-start)　·　[Architecture](#architecture)　·　[Changelog](CHANGELOG.md)　·　[MIT](LICENSE)

Turn a customer’s message into a quote, compare revisions and track the order through the final payment. QuoteFlow runs on a Windows desktop or in a local browser. The interface and examples are in Chinese. Quoting works offline without an API key.

[![Watch the 67-second local demo](docs/Showcase-0.34.png)](docs/QuoteFlow-demo-0.34.mp4)

[Watch or download the video](docs/QuoteFlow-demo-0.34.mp4) · [Walkthrough and price breakdown](docs/Demo-0.34.md) · [Sample spreadsheet](docs/示例报价单.xlsx)

## What happens when the customer changes their mind?

The first quote covers 500 paper bags and 200 gift boxes for CNY 2,440. The customer drops the boxes and asks for just 300 bags. The smaller quantity changes the unit price from CNY 2.00 to 2.40. The revised total is **CNY 720**. After a deposit of CNY 216, the balance is **CNY 504**.

| Task | Where to check |
| --- | --- |
| Understand the change | The [conversation workspace](docs/工作台与报价衔接-0.19.md) keeps the source message next to the draft, product lines and revision differences. |
| Recall a preference | [Customer records](docs/工作台与客户管理-0.18.md) hold contacts and email addresses. Confirm a preference before reusing it, review its source or revoke it. |
| Authorize a quote | Personal accounts confirm their own quotes. Teams require another authorized reviewer. Accepting a suggestion writes a draft. Sending is a separate action. |
| Fulfil an order | Reserve stock, record verified receipts and deduct stock on dispatch. Staff verify payment manually. |
| Investigate a result | Check the trace for tool calls, timing and fallbacks. [137 business cases](docs/eval-delta-v10.json) and [20 scripted trajectories](docs/eval-personal-0.21.json) document historical offline checks, including cases used during tuning. |

## Quick start

On Windows x64, download the desktop build from [Releases](https://github.com/icearia0219/QuoteFlow-Desktop/releases/latest) and verify the SHA-256 checksum before opening it. The first release is unsigned. Choose **进入演示工作区** to try it with sample records, or **注册账号** to start a separate workspace.

### Run from source

From a clean shell with Go 1.25+, Node.js 24 and npm, run the following commands in the repository root.

```sh
npm ci --prefix web
npm run build --prefix web
go run -tags=nomsgpack .
```

Open the [local demo](http://127.0.0.1:8787) and select the demo workspace. Use **会话工作台 → 录入来信** to enter a request for 木禾生活, such as “要一百个小号礼品盒白色的多少钱”. Save it and select **解析并核价** in the inbox. The sample catalog totals CNY 520. No model credentials or messaging account are needed. Manual entries do not connect to personal WeChat or send replies. See the [contribution guide](CONTRIBUTING.md) and [release checklist](docs/Release-readiness.md) in Chinese.

## Architecture

```mermaid
flowchart TD
  UI["React + TypeScript workspace"] <-->|Window commands| Host["Electron Main + Preload"]
  Host -->|Starts and stops| API["Go / Gin · sessions and permissions"]
  UI <-->|Local HTTP| API
  API --> Agent["Inquiry agent · rules or optional model"]
  Agent -->|Product lookup and proposed changes| Price["Tier pricing, quote history and inventory"]
  Price --> Review["Human confirmation"]
  Review --> Order["Order, fulfilment and receivables"]
  API --> Store[("JSON or PostgreSQL")]
  API --> Trace["Traces, tools and latency"]
```

The [desktop host](desktop/src/host.ts) manages the local server. Both editions use the [same business API](main.go) with separate default data directories. The [agent](internal/agent) proposes changes. [Go domain code](internal/domain) validates prices in integer cents. External models may receive customer text and product information when enabled.

## Channels and release scope

Local visitor chat and simulated WeChat Customer Service conversations can trigger draft suggestions. Personal WeChat is not connected. Manual and email inquiries need explicit parsing. A separate [QQ Mail check](docs/Mail-check.md) can verify login and a self-addressed test message without importing existing mail. [Binding a mailbox](docs/ConnectMail.md) is a separate operation.

In a [live QQ Mail workspace test](docs/Workspace-mail.md), two syncs imported one inquiry. The operator assigned it to a customer, confirmed a CNY 520 quote and explicitly approved the reply. The inbox check verified the reply text and its reference to the original inquiry. This test used the application routes, one mailbox and a dedicated subject. A separate earlier inquiry was accepted by SMTP but could not be verified in the inbox.

Project-owned code is distributed under the [MIT License](LICENSE). See [asset provenance](docs/Assets.md), [third-party notices](docs/ThirdPartyNotices.txt), [Windows upgrade tests](docs/Upgrade.md) and [release scope](docs/Release-readiness.md). The installer is unsigned. See the [source-only archive](docs/Source-snapshot.md), [reproducible icons](docs/Brand.md) and [workspace mail trial](docs/Workspace-mail.md).

<details>
<summary>Desktop builds, accounts, diagnostics and recovery</summary>

After verifying the portable ZIP, run `./prepare-acceptance.ps1`. In `release/验收-0.34.1`, open the [checklist](docs/Acceptance.html) locally and launch `启动验收版.cmd` to [register a personal account and confirm your first quote](docs/个人工作台-0.26.md). Then sign out, open the demo workspace and import the [sample inquiry](docs/sample-inquiry.eml). After completing the order, import the [customer reply](docs/sample-reply.eml) to check the thread and the new quantity. The sample order totals CNY 520 in two payments of CNY 156 and CNY 364. The [regression comparison](docs/eval-delta-v10.json) covers 137 fixed offline cases, including examples used during tuning.

## Windows desktop 0.34.1

Build from source in PowerShell 7 using Node 24, npm and Go 1.25+. Run `./build-desktop.ps1`, then `./verify-desktop.ps1` with Chrome installed. The builder produces an unsigned per-user installer and a portable ZIP in `release/`. Extract the whole ZIP before launching its QuoteFlow.exe. The Electron application hosts a dedicated Go process. Its accounts, workspace and logs under `%APPDATA%\QuoteFlow` are independent of the browser edition. See [release notes](CHANGELOG.md) and [desktop design](docs/Desktop.md).

A sent or won quotation can become one order. Creation reserves inventory. Staff record verified receipts manually and can ship after a deposit or full payment, depending on the agreement. Shipping deducts all reserved units. An unpaid, unshipped order may be cancelled. The source quote remains locked. No payment or carrier integration is included.

## Web edition

On Windows, run `./build.ps1` in PowerShell with Go 1.25+, Node.js 24 and npm installed. If you already have the built package, open the demo launcher or run `QuoteFlow.exe` from the project root and visit [the local workspace](http://127.0.0.1:8787/). The interface and built-in example messages are in Chinese.

Choose **进入演示工作区** to open the shared demo. Select **填入示例** on the home page, then press the arrow to analyze the change. Review a discounted price against the new quantity tier, compare revisions and approve a draft before exporting. Excel and browser print output omit the private notes and original messages.

## Runtime diagnostics

Open **运行记录** for team-scoped traces, links between requests and redacted JSON export. Technical records persist separately from business messages, in a sibling `.traces` directory or the `quoteflow_traces` PostgreSQL table. Keep both stores private. Workspace updates include a pending trace. Subsequent trace reads and workspace writes can recover missing entries by team and trace ID. A recovered trace only covers execution until the commit. This mechanism does not cover read-only requests, sign-in or evaluations. Verify the saved change before retrying. The connection test's diagnostics remain available after the session ends. **评测中心** runs local scenarios and scripted model trajectories. Run `go run ./cmd/qfeval` for machine-readable output. See the [source audit](docs/QuoteFlow-源码审计.html) and [offline results](docs/evaluation-v3.json).

## Checking a previous price

Use **继续上次询价** to restore your most recent completed inquiries, up to ten per member with twenty turns each for seven days. Demo sessions are temporary. Later manual edits require saving. Stop cancels the current exchange without resubmitting it. Waiting for the customer is an internal reminder and can also be recorded without a date.

When a customer refers to yesterday or the day before, QuoteFlow checks the seller’s send marker in Shanghai time (the document date for legacy quotes) across sent and won versions for that customer, product, SKU and unit. It applies a price only if those records agree. Missing or conflicting prices require a manual check. The sales view shows sources separately from the customer reply. For an unresolved draft with one saved revision message, **重新核对原消息** previews the original request against the preceding version offline. Saving the preview creates another version.

## Operating modes

Local rules work without credentials. Settings lets you select OpenAI, Anthropic Claude, DeepSeek or a compatible public HTTPS endpoint and choose a model and supported reasoning level. The optional connection test uses fictional data for a catalog lookup and a proposal, with at most one correction (up to three billable requests). The model must submit a valid proposal and the backend must price 500 bags at ¥2 each. A local fallback cannot pass the test. The server only keeps the key in memory if you opt in and the test passes. A configured model may receive inquiry text, items, questions, relevant catalog results and recent line items from this customer. Check your data-sharing requirements first. Analysis does not trigger an outbound reply. Automatic conversation drafts stay local. For eligible web inquiries in a registered workspace, the operator can preview and approve one model check per request. The check preserves the personal draft.

An OpenAI-compatible provider can also be configured via QUOTEFLOW_BASE_URL, QUOTEFLOW_MODEL and QUOTEFLOW_API_KEY. The model can propose changes, while Go computes prices and checks approval state. Invalid model responses fall back to local rules with a trace.

The Windows launchers use separate JSON files for demo and business data. For PostgreSQL, copy .env.example to .env, set a unique QUOTEFLOW_DB_PASSWORD, and run `docker compose up --build`. Personal registration asks only for a name, username and password. Confirm your own draft to export a quote. Only flagged quotes need a second check. For a team, use the secondary registration option or an administrator's single-use invite (valid for 24 hours). Only a different admin or reviewer can approve a team quote. The shared demo permits self-confirmation. Only an initial team registration can claim legacy business data. Registering a personal account first keeps the old data separate. Back up the whole data folder including the account book and team directories. Login sessions last 12 hours or until logout or server restart. Model keys entered in settings are scoped to one session. Environment configuration applies to all accounts. Keep the server on loopback. Only one process should write to a given JSON file.

## Verification

Run `go test -tags=nomsgpack ./...`, `go vet -tags=nomsgpack ./...` and, after the Windows build, `node web/customer-regression.mjs` and `node web/smoke.mjs`, then `node web/trace-regression.mjs` with Chrome installed. Run `go run ./cmd/qfcompare` to compare local rules with eight scripted fixtures. [Sample comparison](docs/comparison-v4.json). Scripted output cannot measure external model quality. The optional live comparison on the evaluation page requires an enabled session key and explicit confirmation for up to eight synthetic inputs. Live requests may incur fees. The running service checks in-app reminders every minute. It does not automatically contact customers. Inventory movements cover receipts, counts, reservations, cancellations and dispatch. The receivables view tracks separate deposit and balance deadlines.

</details>

## Issues and pull requests are welcome

**What makes a quote easy to get wrong?** A customer asks for yesterday’s price, but you sent two different quotes for the same item yesterday. What should QuoteFlow do?

- [Open an issue](https://github.com/icearia0219/QuoteFlow-Desktop/issues/new?template=change.md) with a fictional quote, the customer’s request, what happened and what you expected. Setup problems and feature requests are welcome too.
- [Submit a pull request](https://github.com/icearia0219/QuoteFlow-Desktop/compare). A good first contribution is a [quote revision test](internal/agent/reply_test.go) or a clearer step in the [user guide](docs/Usage.md). See the [contribution guide](CONTRIBUTING.md) for setup and checks.

Keep real customer messages, mail credentials, API keys and workspace backups private. If QuoteFlow helps you, consider starring the repository.
