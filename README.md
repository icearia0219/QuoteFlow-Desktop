<h1 align="center"><img src="web/public/logo.svg" width="32" height="32" align="absmiddle" alt=""> QuoteFlow</h1>

<p align="center">
  <strong>AI 报价与销售跟单助手，把客户询价变成 Excel 报价单，跟进订单直到收齐尾款。</strong><br>
  Local-first sales CRM for Windows · 本地核价无需 API Key
</p>

<p align="center">
  <a href="https://github.com/icearia0219/QuoteFlow-Desktop/releases/latest"><strong>下载 Windows 版</strong></a>　·　<a href="https://icearia0219.github.io/quoteflow/">48 秒操作实录</a>　·　<a href="https://icearia0219.github.io/note.html?id=quoteflow-start">图文上手</a>　·　<a href="#系统架构">系统架构</a>　·　<a href="README.en.md">English</a>
</p>

[![三条来信合并为一笔询价，Agent 为 100 个小号白色礼盒核价 520 元。点击观看 48 秒实录](docs/QuoteFlow-agent.gif)](https://icearia0219.github.io/quoteflow/)

<p align="center">客户临时把 100 个改成 200 个，原来的报价还会发出去吗？<a href="https://icearia0219.github.io/quoteflow/">看 Agent 如何拦下旧报价 →</a></p>

<p align="center">
  <a href="#快速体验">快速体验</a>　·　<a href="docs/QuoteFlow-workspace.png">商机看板</a>　·　<a href="docs/示例报价单.xlsx">Excel 样单</a>　·　<a href="docs/Usage.md">使用手册</a>　·　<a href="CHANGELOG.md">版本记录</a>　·　<a href="LICENSE">MIT</a>
</p>

## 从智能报价到订单回款

QuoteFlow 是一款本地优先的开源 CRM，适合做批发和定制业务的销售。打开商机看板，就能看到今天该联系哪位客户、哪份报价还在等确认。点进一笔报价，还能回看客户原话，核对每次改动。

| ① 会话工作台 | ② 报价版本 | ③ 订单与收款 |
| :--- | :--- | :--- |
| [![来信、商品明细与回复草稿](docs/Inbox-0.34.png)](docs/Inbox-0.34.png) | [![客户修改数量后的报价差异](docs/Revision-0.34.png)](docs/Revision-0.34.png) | [![发货记录和两笔收款](docs/Order-0.34.png)](docs/Order-0.34.png) |
| 对照来信核对多件商品的规格、数量和单价，编辑回复草稿。 | 比较两版差异，按新数量重算阶梯价。确认后导出 Excel 或打印。 | 转单时预占库存，发货时扣减。分别登记定金和尾款，查看未收余额。 |

[跟着图例走一遍，从 2,440 元的初次报价到 720 元的订单结清](docs/Demo-0.34.md#订单练习)

- **客户管理**　联系人、邮箱和历史报价放在同一份[客户档案](docs/工作台与客户管理-0.18.md)里。客户偏好由你确认后才会复用，可以回到原消息，也可以撤销。
- **历史报价**　客户说「还按昨天的价」，系统按客户、商品和日期核对已发出的报价。如果同一天报过两个不同的价格，系统会提示你核实。
- **人工确认**　[个人账号](docs/个人工作台-0.26.md)自行确认报价，团队交给另一位有权限的成员审核。采纳 AI 建议只会填入草稿，发送要单独确认。
- **跟进提醒**　[今日待办](docs/Reminders.md)列出待回复、待发货和应收款项。客户约好晚些联系时，可以暂停跟进。提醒只在应用内显示。

## 快速体验

**Windows x64 · v0.34.1**　[安装版 EXE](https://github.com/icearia0219/QuoteFlow-Desktop/releases/download/v0.34.1/QuoteFlow-Setup-0.34.1-x64.exe)　·　[免安装 ZIP](https://github.com/icearia0219/QuoteFlow-Desktop/releases/download/v0.34.1/QuoteFlow-Desktop-0.34.1-x64.zip)　·　[SHA-256 校验值](https://github.com/icearia0219/QuoteFlow-Desktop/releases/download/v0.34.1/SHA256SUMS.txt)

这个版本未签名，请先核对文件摘要。免安装版需完整解压，再打开 `QuoteFlow.exe`。首次体验无需注册、绑定邮箱或配置模型。

1. 选择「进入演示工作区」，在「会话工作台 → 录入来信」选择客户「木禾生活」。
2. 输入「要一百个小号礼品盒白色的多少钱」，保存后在「消息中心」点「解析并核价」。
3. 核对演示商品和合计 **520 元**，再试着改数量、保存新版本。正式使用时，选择「注册账号」创建独立工作区。

### 从源码运行

在项目根目录运行以下命令。需要 Go 1.25+、Node.js 24 和 npm，首次安装依赖需要联网。

```sh
npm ci --prefix web
npm run build --prefix web
go run -tags=nomsgpack .
```

打开[本机工作台](http://127.0.0.1:8787)，按上面的步骤体验。按 Ctrl+C 结束服务，已保存的数据留在 `data/`。

构建 Windows 桌面端时，用 PowerShell 7 依次执行 `./build-desktop.ps1`、`./verify-desktop.ps1` 和 `./prepare-acceptance.ps1`。在 `release/验收-0.34.1/` 双击「启动验收版.cmd」。[构建要求](docs/Desktop.md) · [安装升级实测](docs/Upgrade.md)

## 系统架构

**AI Agent 负责理解询价，Go 负责核价。** 客户说「改成 300 个」时，Agent 先结合前文识别要改的商品。服务端校验商品和数量，再按阶梯价计算金额。销售可以在「运行记录」按 Trace ID 查看工具调用、耗时和回退原因。

```mermaid
flowchart TD
  UI["React + TypeScript · 会话与报价"] <-->|桌面窗口命令| Host["Electron Main + Preload"]
  Host -->|启动与回收| API["Go / Gin · 会话、权限与版本校验"]
  UI <-->|本机 HTTP| API
  API --> Agent["询价 Agent · 本地规则或可选模型"]
  Agent -->|检索商品、提议变更| Price["Go 核价 · 阶梯价、历史版本与库存"]
  Price --> Review["人工确认 · 报价与回复"]
  Review --> Order["订单 · 预占、发货与应收"]
  API --> Store[("工作区 · JSON 或 PostgreSQL")]
  API --> Trace["Trace · 工具、回退与耗时"]
```

- [桌面宿主](desktop/src/host.ts)负责启动本机服务和管理生命周期。浏览器版复用同一套 [Go 业务接口](main.go)。桌面版与浏览器版默认各自保存数据。
- [Agent](internal/agent)可使用本地规则、OpenAI、Claude、DeepSeek 或兼容接口。模型提案需通过校验，金额由[领域代码](internal/domain)按分重算。外部模型启用后，相关客户消息和商品信息可能传给服务商。
- [固定业务集](docs/eval-delta-v10.json)曾通过 137/137，[模拟工具轨迹](docs/eval-personal-0.21.json)通过 20/20，含失败回退案例。两组历史回归数据均不能代表线上模型准确率。[复测方法](CONTRIBUTING.md)

[Agent 工程笔记](https://icearia0219.github.io/notes.html?series=quoteflow)　·　[工具调用与校验](https://icearia0219.github.io/note.html?id=quoteflow-tool-calls)　·　[客户记忆](https://icearia0219.github.io/note.html?id=quoteflow-customer-memory)　·　[轨迹与评测](https://icearia0219.github.io/note.html?id=quoteflow-evaluations)

## 渠道与数据

网页聊天和演示区的微信客服模拟可触发建议。正式工作区默认关闭自动辅助。邮件和手动来信在消息中心按需解析。**个人微信没有直连入口**。QQ 邮箱可先单独验证登录和自发自收，再决定是否将专用邮箱绑定到工作区。独立登录检查不会读取已有邮件正文。

[真实 QQ 邮箱工作区实测](docs/Workspace-mail.md)中，重复同步只入库一封，认领后核价 **520 元**。本人确认回复，程序在收件箱核对了回信正文和原信引用。测试限本人收发和指定主题，未导入日常邮件。另一次较早的询价未确认入箱。[独立邮箱检查](docs/Mail-check.md)

[渠道矩阵](docs/Channels.md) · [工作区邮件联调](docs/Workspace-mail.md) · [邮箱绑定](docs/ConnectMail.md) · [部署及备份](docs/Deployment.md) · [功能与发布边界](docs/Release-readiness.md)

## 许可

项目自有代码采用 [MIT 许可证](LICENSE)。第三方组件和素材请查看[声明全文](docs/ThirdPartyNotices.txt)与[素材清单](docs/Assets.md)。标志和图标可用[几何源文件](docs/Brand.md)复现。需要不含旧提交和历史附件的版本时，请按[源码包说明](docs/Source-snapshot.md)导出并核对摘要。

## 欢迎提 Issue 和 PR

**你在报价或跟单时，最想省掉哪一步？** 欢迎带着自己的使用场景来讨论。

- [提 Issue](https://github.com/icearia0219/QuoteFlow-Desktop/issues/new?template=change.md)　用虚构的商品和金额，写下原报价、客户怎么说、实际结果和你的预期。遇到安装问题或有功能建议也欢迎反馈。
- [提交 PR](https://github.com/icearia0219/QuoteFlow-Desktop/compare)　第一次贡献可以从[补一条改价测试](internal/agent/reply_test.go)或改进[使用手册](docs/Usage.md)开始。开发和验证步骤见[贡献指南](CONTRIBUTING.md)。

请勿公开真实客户聊天、邮箱授权码、API 密钥或工作区备份。如果 QuoteFlow 对你有帮助，欢迎给项目点个 Star。
