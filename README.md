# QuoteFlow · 智能报价跟单

[下载 Windows 版](https://github.com/icearia0219/QuoteFlow-Desktop/releases/latest)　·　[English](README.en.md)　·　[快速体验](#快速体验)　·　[系统架构](#系统架构)　·　[使用手册](docs/Usage.md)　·　[版本记录](CHANGELOG.md)　·　[MIT](LICENSE)

**给经常在聊天里改数量、查旧价、追尾款的销售。** QuoteFlow 把客户原话、报价版本和收款记录连在一起。可以在 Windows 桌面或本机浏览器里使用，离线核价无需模型密钥。

[![播放 67 秒演示，从客户询价到收齐尾款](docs/Showcase-0.34.png)](docs/QuoteFlow-demo-0.34.mp4)

[观看或下载 67 秒演示](docs/QuoteFlow-demo-0.34.mp4)　·　[按时间查看操作与验算](docs/Demo-0.34.md)　·　[示例报价单](docs/示例报价单.xlsx)

## 客户改了数量，报价怎么变？

> 纸袋改成 300 个，盒子先不要了。

第一版有 500 个纸袋和 200 个礼盒，合计 **2,440 元**。取消礼盒后，纸袋数量也降到了下一档，单价从 2 元变为 2.40 元。第二版报价 **720 元**。如果客户还说“沿用昨天的价”，系统会按客户、商品和日期查找已发出的历史报价。查不到或有冲突时，留给销售核实。

| 你要处理的事 | 在哪里核对 |
| --- | --- |
| 连续几条消息改了同一笔订单 | [会话工作台](docs/工作台与报价衔接-0.19.md)把来信、回复草稿和商品明细放在一起。可回看原话和两版差异，金额冲突时提示核对 |
| 客户习惯先看总价，或要求晚些联系 | [客户档案](docs/工作台与客户管理-0.18.md)保留联系人与邮箱。[偏好](docs/个人版-记忆溯源与模型选择.md)经本人确认才生效，可以追溯来源或撤销 |
| 报价要发出，谁来拍板 | [个人账号](docs/个人工作台-0.26.md)自己确认，团队由另一位授权成员审核。采纳建议只写入草稿，外发另行确认 |
| 已经收了定金，还差多少 | [转单](docs/Usage.md#订单与库存规则)预占库存，发货扣减。登记 216 元定金后还应收 504 元。凭证由人核对，系统不代收款 |
| 想知道为什么选了这个商品 | [运行记录与评测](docs/Usage.md#续接询价运行记录与评测)可按 Trace ID 查看工具调用、耗时、回退原因与核价依据 |

## 快速体验

**Windows x64**　从[发布页](https://github.com/icearia0219/QuoteFlow-Desktop/releases/latest)下载桌面版，核对 SHA-256 后启动。首版未签名。选择「进入演示工作区」即可用虚构数据试算。正式使用请选择「注册账号」，个人账号自行确认报价。

**从源码运行**

准备 Go 1.25+、Node.js 24 和 npm，首次安装依赖需要联网。在项目根目录运行以下命令。

```sh
npm ci --prefix web
npm run build --prefix web
go run -tags=nomsgpack .
```

1. 打开 [本机演示](http://127.0.0.1:8787)，选择「进入演示工作区」。
2. 从「会话工作台 → 录入来信」选择木禾生活，填入「要一百个小号礼品盒白色的多少钱」。
3. 保存后在「消息中心」点「解析并核价」，应看到 **100 × 5.20 元 = 520 元**。这是一笔独立练习。按 Ctrl+C 结束服务，已保存的数据留在 `data/`。

**Windows 桌面端**　用 PowerShell 7 执行 `./build-desktop.ps1`、`./verify-desktop.ps1`、`./prepare-acceptance.ps1`。在 `release/验收-0.34.1/` 双击「启动验收版.cmd」。安装包未签名，源码仓库不含安装程序。[构建要求](docs/Desktop.md) · [安装升级实测](docs/Upgrade.md)

## 系统架构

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

## 渠道与数据

网页聊天和演示区的微信客服模拟可触发建议。正式工作区默认关闭自动辅助。邮件和手动来信在消息中心按需解析。**个人微信没有直连入口**。QQ 邮箱可先单独验证登录和自发自收，再决定是否将专用邮箱绑定到工作区。独立登录检查不会读取已有邮件正文。

[真实 QQ 邮箱工作区实测](docs/Workspace-mail.md)中，重复同步只入库一封，认领后核价 **520 元**。本人确认回复，程序在收件箱核对了回信正文和原信引用。测试限本人收发和指定主题，未导入日常邮件。另一次较早的询价未确认入箱。[独立邮箱检查](docs/Mail-check.md)

[渠道矩阵](docs/Channels.md) · [工作区邮件联调](docs/Workspace-mail.md) · [邮箱绑定](docs/ConnectMail.md) · [部署及备份](docs/Deployment.md) · [功能与发布边界](docs/Release-readiness.md)

## 许可

项目自有代码采用 [MIT 许可证](LICENSE)。第三方组件和素材请查看[声明全文](docs/ThirdPartyNotices.txt)与[素材清单](docs/Assets.md)。标志和图标可用[几何源文件](docs/Brand.md)复现。需要不含旧提交和历史附件的版本时，请按[源码包说明](docs/Source-snapshot.md)导出并核对摘要。

## 欢迎提 Issue 和 PR

**哪句话最容易让你报错价？** 比如，客户说“还是按昨天的价”，但昨天同一款纸袋发过两版报价。你希望 QuoteFlow 怎么处理？

- [提 Issue](https://github.com/icearia0219/QuoteFlow-Desktop/issues/new?template=change.md)　用虚构的商品和金额，写下原报价、客户怎么说、实际结果和你的预期。遇到安装问题或有功能建议也欢迎反馈。
- [提交 PR](https://github.com/icearia0219/QuoteFlow-Desktop/compare)　第一次贡献可以从[补一条改价测试](internal/agent/reply_test.go)或改进[使用手册](docs/Usage.md)开始。开发和验证步骤见[贡献指南](CONTRIBUTING.md)。

请勿公开真实客户聊天、邮箱授权码、API 密钥或工作区备份。如果 QuoteFlow 对你有帮助，欢迎给项目点个 Star。
