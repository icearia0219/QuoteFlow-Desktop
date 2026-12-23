<h1 align="center"><img src="web/public/logo.svg" width="32" height="32" align="absmiddle" alt=""> QuoteFlow</h1>

<p align="center">
  <strong>A local-first sales CRM for Windows with an AI quoting assistant.</strong><br>
  Turn a customer message into an Excel quote and track the order through final payment.
</p>

<p align="center">
  <a href="https://github.com/icearia0219/QuoteFlow-Desktop/releases/latest"><strong>Download for Windows</strong></a> · <a href="https://icearia0219.github.io/quoteflow/?lang=en">48-second demo</a> · <a href="#quick-start">Quick start</a> · <a href="#architecture">Architecture</a> · <a href="README.md">简体中文</a>
</p>

[![The agent turns three chat messages into a quote of ¥520 for 100 small white gift boxes. Watch the full recording with English subtitles.](docs/QuoteFlow-agent.gif)](https://icearia0219.github.io/quoteflow/?lang=en)

<p align="center">The buyer doubles the quantity just before you hit send. <a href="https://icearia0219.github.io/quoteflow/?lang=en">See how QuoteFlow blocks the outdated quote →</a></p>

<p align="center">
  <a href="docs/QuoteFlow-workspace.png">Sales pipeline</a> · <a href="docs/示例报价单.xlsx">Sample Excel quote</a> · <a href="docs/Demo-0.34.md">Demo walkthrough</a> · <a href="CHANGELOG.md">Changelog</a> · <a href="LICENSE">MIT</a>
</p>

## From inquiry to payment

The sales pipeline shows which quotes need approval and which customers are due for a follow-up. Open a quote to review the original request and see what changed. **The interface and sample data are in Chinese.** Local pricing works offline without an API key.

| 1. Review an inquiry | 2. Compare quotes | 3. Track payment |
| :--- | :--- | :--- |
| [![Customer request and draft reply](docs/Inbox-0.34.png)](docs/Inbox-0.34.png) | [![Quote revision with quantity changes](docs/Revision-0.34.png)](docs/Revision-0.34.png) | [![Shipment and two receipts](docs/Order-0.34.png)](docs/Order-0.34.png) |
| Check items, quantities and prices against the message. Edit the draft reply. | Check changes to quantity tiers and totals. Confirm, then print or export to Excel. | Reserve stock, record dispatch and log verified deposits and balance payments. |

- **Customer records.** Keep contacts, email addresses and past quotes together. Confirm a preference before reusing it, follow it back to the source message or revoke it.
- **Price history.** When a buyer asks for yesterday’s price, QuoteFlow checks sent quotes for the same customer and item. Conflicting prices require a manual decision.
- **Human review.** Personal users confirm their own quotes. Teams require a second authorized reviewer. Accepting an AI suggestion fills a draft. Sending requires separate confirmation.
- **Follow-ups.** Review outstanding replies, shipments and receivables in one agenda. Reminders stay inside the app.

## Quick start

**Windows x64 · v0.34.1**　[Installer](https://github.com/icearia0219/QuoteFlow-Desktop/releases/download/v0.34.1/QuoteFlow-Setup-0.34.1-x64.exe) · [Portable ZIP](https://github.com/icearia0219/QuoteFlow-Desktop/releases/download/v0.34.1/QuoteFlow-Desktop-0.34.1-x64.zip) · [SHA-256 checksums](https://github.com/icearia0219/QuoteFlow-Desktop/releases/download/v0.34.1/SHA256SUMS.txt)

This build is unsigned. Verify the checksum before opening it. For the portable edition, extract the entire ZIP before launching `QuoteFlow.exe`. You can try the demo without signing up or configuring a mailbox or model.

1. Select **进入演示工作区**. Open **会话工作台 → 录入来信** and choose the sample customer **木禾生活**.
2. Paste `要一百个小号礼品盒白色的多少钱` (a request for 100 small white gift boxes). Save it, then choose **解析并核价** in **消息中心**.
3. Check the **CNY 520** total against the demo catalog. Try changing the quantity and saving a revision. Choose **注册账号** for a separate personal workspace.

### Run from source

From the repository root, with Go 1.25+, Node.js 24 and npm installed, run the following commands.

```sh
npm ci --prefix web
npm run build --prefix web
go run -tags=nomsgpack .
```

Open the [local workspace](http://127.0.0.1:8787) and follow the demo steps above. Press Ctrl+C to stop the server. Saved records remain in `data/`. See the [contribution guide](CONTRIBUTING.md) and [release checklist](docs/Release-readiness.md) in Chinese.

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

The AI agent can use local rules or an optional provider such as OpenAI, Anthropic Claude or DeepSeek. Trace IDs connect tool calls, elapsed time and fallback reasons. [137 business cases](docs/eval-delta-v10.json) and [20 scripted trajectories](docs/eval-personal-0.21.json) document historical offline tests. These include tuning examples and do not measure live model accuracy. [Engineering notes in Chinese](https://icearia0219.github.io/notes.html?series=quoteflow)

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

**Which part of quoting or following up takes the most time for you?** Share your workflow and what would make it easier.

- [Open an issue](https://github.com/icearia0219/QuoteFlow-Desktop/issues/new?template=change.md) with a fictional quote, the customer’s request, what happened and what you expected. Setup problems and feature requests are welcome too.
- [Submit a pull request](https://github.com/icearia0219/QuoteFlow-Desktop/compare). A good first contribution is a [quote revision test](internal/agent/reply_test.go) or a clearer step in the [user guide](docs/Usage.md). See the [contribution guide](CONTRIBUTING.md) for setup and checks.

Keep real customer messages, mail credentials, API keys and workspace backups private. If QuoteFlow helps you, consider starring the repository.
