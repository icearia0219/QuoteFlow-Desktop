# QuoteFlow 桌面端 · 0.34.1

[返回首页](../README.md) · [版本更迭](../CHANGELOG.md) · [构建脚本](../build-desktop.ps1) · [验证脚本](../verify-desktop.ps1)

个人账号只需姓名、用户名和密码，保存草稿后可直接确认。模型和推理强度可在输入框下方调整。[个人版操作与限制](个人工作台-0.26.md)

## 第一次打开

Windows x64 下可完整解压免安装包，双击目录中的 `QuoteFlow.exe`。保留同目录的 DLL、语言文件和 `resources`。仓库根目录由网页构建脚本生成的同名程序启动网页服务。

1. 选择「进入演示工作区」体验虚构数据。选择「注册账号」默认创建个人工作区，多人协作时可点「团队注册」。首次使用桌面端需要单独注册，已有网页账号不会自动同步。
2. 在商品中心录入「白色礼品盒（小号）」，货号 BX-02，库存 2,000，首档单价 5.20 元。添加测试客户，在智能询价中输入“要一百个小号礼品盒白色的多少钱”。
3. 核对数量、单价、合计与回复，保存草稿。正式团队由另一名有权限的管理员或审核员审批。个人账号单击「确认报价」即可导出，演示工作区可自行确认。
4. 单击窗口上方「本地运行」查看版本和打开日志目录。要切换账号，请从左下角退出再登录。

![会话中核对多商品金额](Inbox-0.34.png)

在会话工作台打开新询价，核对右侧的单价、数量和小计，点「核对并建报价」进入编辑器。分档询价可先选 A 或 B。保存后从报价详情点「返回会话」。[会话报价操作与验证](工作台与报价衔接-0.19.md)列出了改量、错价和接待人切换时的处理方法。

## 统一验收 0.6 至 0.34

验收目录默认独立。如果检测到 0.33.0、0.32.0、0.26.0、0.31.0 或 0.31.1 的本机验收工作区，准备脚本会额外生成对应的「沿用」入口。请先备份整个原工作区并退出旧程序，再选择匹配的入口。它直接使用旧目录，后续修改也会写回该目录。要从零开始请选择「启动验收版.cmd」。本版不提供个人微信直连。

1. 若要从源码准备体验目录，先完成下方桌面构建、验证，再执行 [prepare-acceptance.ps1](../prepare-acceptance.ps1)。脚本校验本地 ZIP 摘要，解压到新目录，遇到同名目录会停止。
2. 在 `release/验收-0.34.1` 打开 [Acceptance.html](Acceptance.html)，双击同目录的 `启动验收版.cmd`，先注册个人账号，体验个人流程后再进入演示工作区。在消息中心导入 [sample-inquiry.eml](sample-inquiry.eml)，按清单走完收件、报价、定金、发货和尾款。再导入 [sample-reply.eml](sample-reply.eml) 查看邮件往来并按新数量核价。用历史邮件测试时，请先把“昨天”等相对时间改成明确日期，系统按解析日理解这些说法。
3. 启动脚本为 Electron 指定 `%LOCALAPPDATA%\QuoteFlow-Acceptance\0.34.1`。该目录独立保存业务、账号和日志。关闭后再次用脚本启动，已有记录仍在。演示身份会随登录变化，未保存成报价的询价可从原消息重新解析。
4. 清单只在浏览器本地保存勾选。禁用存储时仍可当页使用。重置清单不会修改业务数据。网页版也可在新的演示区使用同一份清单和样例。
5. 在「消息中心」试用[微信模拟和网页会话](Channels.md)，在「今日待办」核对[站内提醒](Reminders.md)。如需测试真实邮箱，在个人账号下复制工作区 ID，退出验收版后用同目录的 `连接QQ邮箱.cmd` 启动，详见[本机授权步骤](ConnectMail.md)。

### 从商机看板查看一笔报价

在演示工作区打开「商机看板」。进行中按报价阶段分列，窄窗口改成两列或单列。点「已逾期」查看需要核对的报价，点同一项取消。选择「等客户联系」只作内部回看。搜索条件可跨三个分组使用，切换分组会清除跟进日期筛选。点开报价后，详情左上角的箭头可返回原看板。筛选和排序仅在当前登录页面保留，刷新页面会重置。

[从会话到结清订单的新版演示](Demo-0.34.md)

## 承载与通信

```mermaid
flowchart TD
    UI["React + TypeScript 工作台"]
    Bridge["Preload · DesktopBridge"]
    Main["Electron Main · 窗口、网络策略、子进程"]
    Runtime["独立 Go 进程 · Gin、Agent、报价与履约"]
    File["本机 workspace · 账户、业务、Trace"]
    UI <-->|"窗口命令和状态"| Bridge
    Bridge <-->|"desktop 命令与 changed 事件"| Main
    Main <-->|"启动、就绪握手、停止"| Runtime
    UI <-->|"本机 HTTP，主进程注入临时凭据"| Runtime
    Runtime --> File
```

| 关注点 | 实际实现与选择 |
| --- | --- |
| 业务状态 | [Go 服务入口](../main.go)复用网页端的报价、权限、金额和库存校验。React 展示服务返回的结果。窗口不维护另一份订单账本。 |
| 子进程 | [RuntimeHost](../desktop/src/host.ts)用允许列表构造子进程环境，每次启动生成临时凭据。[Go 入口](../desktop.go)绑定 `127.0.0.1:0`，经标准输出报告端口和版本。15 秒未就绪或版本不符会中止启动。 |
| 网络 | [Main](../desktop/src/main.ts)只给当前服务源的请求附加临时请求头。Go 在路由前校验，页面、静态文件和 API 同样受限。该机制只约束访问入口，同一系统账号下的数据文件仍需由操作系统保护。 |
| 窗口 | [共享协议](../web/src/desktop-bridge.d.ts)和 [Preload](../desktop/src/preload.ts)提供状态、导航、日志目录、重试和状态订阅。Main 校验来源、主框架与参数，渲染进程隔离上下文并关闭 Node 集成。业务接口仍走本机 HTTP。 |
| 故障恢复 | [DesktopBar](../web/src/DesktopBar.tsx)接收窗口状态变化。运行中断时提示复制未保存输入并重连，首次启动失败时使用[内置恢复页](../desktop/assets/recovery.html)。重连会创建新服务和会话，已完成的个人询价可从首页恢复。 |
| 退出 | 主进程关闭子进程输入管道，Go 取消请求并等待最多 2 秒结束服务。宿主在 4 秒后对仍未退出的子进程执行终止。 |

### 保存位置和排障

- 桌面版使用当前 Windows 用户的 `%APPDATA%\QuoteFlow\workspace\`。安装版与免安装版默认共用这一目录。退出桌面程序后整体备份该目录，保留账户、团队和轨迹子目录。业务数据含原始消息，请限制文件访问。
- 网页版默认使用启动目录的 `data\`，可选 PostgreSQL。桌面版只使用本机文件。请勿把两个进程指向同一份文件。暂无跨端同步或自动迁移。
- `%APPDATA%\QuoteFlow\logs\desktop.log` 记录启动、就绪、中断、退出和通过格式检查的服务摘要。按 Trace ID 到「运行记录」查看业务操作、工具、耗时与错误。诊断日志不保存模型密钥、客户消息全文或付款凭证。业务日志和订单明细仍需保密。
- 如果在登记收款或发货时中断，重新登录后先查订单、凭证和运行记录，再决定是否补录。程序不会自动重放这些业务写入。
- 本机重启后需要重新登录和启用临时模型连接。离线规则可以独立运行。未保存编辑、未完成模型请求不保证恢复。

## 从代码构建

使用 Windows x64、PowerShell 7、Go 1.25+、Node.js 24、npm 和 Chrome。在项目根目录运行，首次下载安装依赖需要网络。

```powershell
.\build-desktop.ps1
.\verify-desktop.ps1
```

构建脚本用两个 npm 锁文件安装依赖，执行 Go 测试、go vet、TypeScript 检查、渲染端构建和桌面策略测试，再用 electron-builder 生成应用。已按锁文件安装依赖时可加 `-SkipInstall`，只需要免安装包时可加 `-SkipInstaller`。同一版本再次构建会覆盖对应产物。开发运行可先构建一次，再执行 `npm.cmd start --prefix desktop`。

| 本机文件 | 用途 |
| --- | --- |
| `release/QuoteFlow-Desktop-0.34.1-x64.zip` | 免安装，解压后启动 |
| `release/QuoteFlow-Setup-0.34.1-x64.exe` | NSIS 当前用户安装程序，未签名 |
| 同名 `.sha256` | 校验文件与本次构建是否一致，无法证明发布者身份 |

首次准备验收目录时如需独立验证邮箱，可在已配置 Go 的 PowerShell 中运行 `./prepare-acceptance.ps1 -WithMailCheck`。双击「验证QQ邮箱.cmd」只检查本次输入的账号。双击「连接QQ邮箱.cmd」会启动绑定渠道的应用。两种入口的差异见[邮箱验证说明](Mail-check.md)。

### 验收范围

1. [verify-desktop.ps1](../verify-desktop.ps1)核对 ZIP 摘要、目录与关键资源，解压到临时目录。设置 `QF_BASELINE` 时拒绝验收，以保证回复断言生效。
2. [desktop/smoke.cjs](../desktop/smoke.cjs)在独立临时用户目录启动包内 Electron，使用隐藏窗口与 Playwright CDP 测试注册、询价、重启、服务中断、恢复、草稿、收件、待办、商机看板、库存、应收和日志。设置 `QF_DESKTOP_SHOTS` 为本机输出目录可保存合成截图。
3. 用解压出的 Go 程序及前端文件，在浏览器中另跑[客户回复](../web/customer-regression.mjs)、[主要流程](../web/smoke.mjs)、[订单](../web/order-smoke.mjs)、[消息](../web/inbox-smoke.mjs)、[邮件文件](../web/mail-smoke.mjs)、[访客会话](../web/chat-smoke.mjs)、[渠道配置](../web/channels-smoke.mjs)、[微信模拟](../web/wechat-lab-smoke.mjs)、[站内提醒](../web/reminders-smoke.mjs)、[库存](../web/stock-smoke.mjs)、[应收](../web/receivables-smoke.mjs)、[待办](../web/agenda-smoke.mjs)、[商机看板](../web/board-smoke.mjs)、[完整交易](../web/journey-smoke.mjs)和[轨迹恢复](../web/trace-regression.mjs)。这些浏览器用例使用临时数据、离线规则和本机模拟服务。
4. PostgreSQL 用例仅针对共享后端。需要验证时，将 `QUOTEFLOW_TEST_PG_BIN` 设为本机 PostgreSQL 的 bin 目录再执行 Go 测试，测试自行启动隔离实例。

上述脚本只验证便携版。另一次[安装与升级验证](Upgrade.md)实际执行了当前用户安装 0.32、升级 0.33、冷启动及卸载。签名、自动更新和其他操作系统未覆盖。
