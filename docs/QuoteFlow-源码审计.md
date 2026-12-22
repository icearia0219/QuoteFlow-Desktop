# QuoteFlow 智能报价跟单 Agent

0.4.0　·　源码审计、架构与回归报告　·　2026 年 12 月 14 日

**0.4 实测**　模拟销售在两个标签页继续同一笔询价，覆盖延迟返回、退出、移除、过期、保存和历史价格冲突。服务进程重启后能按原账号恢复成功解析，技术存储暂时不可写时可补记已提交操作。网页和 CLI 可用相同材料比较规则和模型辅助，逐例查看哪些提案被采纳、哪些由规则接手。

**报价正确和模型执行正确是两件事。** 这次用相同的“牛皮纸袋500个”做故障注入，两个错误执行路径都能算出 1,000 元。加入过程断言后，旧逻辑只通过 18/20。限制提案必须独立一轮提交后，同组通过 20/20。业务结果集另有 125/125，线上表现待测。

本地工作树分支为 main，未找到提交和远程地址。以下证据对应当前文件与本机实跑，无法据此证明个人贡献、上线规模或原始作者。检查范围包括 Go 入口及各包、前端、配置与锁文件、测试、构建分发脚本、两份 README、0.2 设计报告和示例材料。截图、视频只说明展示行为。未读取客户数据库内容用于评测，未使用真实模型凭证。

## 01　场景与系统架构

面向使用商品目录和阶梯价的小型销售团队。销售从聊天或 Excel 得到询价，与客户澄清规格、改数量、核对日期价格，保存并交给同事审核，获批后导出、线下发送，再记录跟进与成交。演示目录是包装用品。仓库未提供真实客户、付费或业务规模证据。

### 整体架构图

```text
销售 / 审核员
    ↓ 浏览器
React 工作台 → shared.tsx 的 HTTP 请求 → Gin 路由 · 身份与团队 · 追踪
                                              ├─ 询价 → Go Runtime ─┬─ 本地中文解析
                                              │                    └─ 可选模型 ↔ 只读工具 / 提案
                                              ├─ 状态变更 → 金额复算与权限校验
                                              ├─ 表格导入导出 → Excelize
                                              └─ 离线评测 → 规则用例 + 模拟模型响应
                                                         ↓
                               业务快照与账号簿  |  团队技术记录
                                  JSON / JSONL 或 PostgreSQL
```

| 层 | 入口与主要符号 | 事实来源与责任 |
| --- | --- | --- |
| 视图 | `web/src/main.tsx App.reload`、`Editor.tsx replyMatches`、`Runs.tsx` | 读取服务端状态，暂存未保存编辑，处理展示、过滤、复制。`Inquiries.tsx` 从服务端恢复成功解析。之后手改和未发送的输入没有跨重启保障。 |
| HTTP 与宿主 | `main.go routes / analyze`、`teams.go authorize`、`connection.go analyze` | Gin 处理路由。项目选择团队、校验版本、组装模型上下文，管理会话级模型连接。 |
| 业务内核 | `internal/agent/agent.go analyzeRequest / build`、`model.go interpret` | 以请求快照为输入，输出报价建议与证据。代码不依赖 Gin 或 React，默认只跑规则。 |
| 核价和提交 | `internal/domain/price.go PriceFor`、`quotes.go checkQuote / changeAs` | 金额使用分。业务服务重查商品、复算总额、检查阶段与角色，模型没有写入口。 |
| 持久化 | `store.go update / persist`、`teams.go persistTeam`、`auth.go saveBook` | 分别保存团队工作区和账号簿。文件路径或 SQL 按服务端会话选择。 |
| 诊断与评测 | `record.go recordRequests`、`internal/observe/trace.go`、`journal.go`、`internal/eval` | 记录技术执行树，保留独立于业务数据的评测摘要。Go CLI 与产品复用评测逻辑。 |

### Agent 执行流程图

```text
消息 / 询价表 → 选客户与当前草稿 → 校验登录、请求大小、客户归属、报价修订号
    ↓
analysisRequest 取同客历史与归档版本 → parseLocal 形成候选动作与问题
    ├─ 未启用模型 ─────────────────────────────────┐
    └─ 模型已启用 → 构建精简上下文 → 模型给出工具调用  │
                    ↑            ├─ 查目录 / 历史 ─┘ 回填结果，再问模型
                    │            ├─ 独立提案 → 校验原话、SKU、动作与数量
                    └─ 仅连接测试可纠正一次           ↓
                         超时或非法提案 → 本地候选 / 合法提案 → build
    ↓
按日期取价、复算、交期与库存检查 → 对客回复 + 内部证据 → 复查版本、写业务日志
    ↓
返回建议及 Trace ID → 人工保存 → 提交 → 审核或退回 → 导出 → 人工标记跟进 / 成交
```

外层请求取消会中止解析。模型阶段超时且父请求仍有效时可以回退。试算页不能保存试算，正式草稿要单独提交。只有报价写入操作才进入报价状态机。技术记录另写，运行轨迹本身没有批准权限。

## 02　按四板斧做设计复盘

| 方向 | 本轮验证与落地 | 未解决的实际问题和下一步判据 |
| --- | --- | --- |
| 场景材料与外部能力 | 目录、阶梯价、同客历史、版本和日期构成证据。复测大小号、换算、缺价、回访措辞。历史查询工具不能接收其他客户 ID。 | 新记录按标记发送日核价。实际送达、补录、渠道和有效期仍缺权威证据。库存无 ERP 实时校验。 |
| Agent 编排 | 有界模型循环、规范化查询去重、混合提案整批拒绝、独立价格与权限校验、可解释回退。 | 探针允许纠错一次，业务没有自动重试。先用脱敏真实请求比较一次纠错的净收益、额外耗时与 Token，再决定要不要开启。 |
| 评测与调优 | 结果与轨迹分开判分。固定输入重放模型响应，测试金额相同而路径错误的情形。网页与 CLI 在相同的 8 组输入上做配对检查，单列提案正确采纳和规则回退。 | 同一合成输入不能估计长尾。收集经允许并脱敏的失败样本，按客户和时间划分调优集、留出集，再由销售盲评语气。 |
| 产品承载 | 浏览器承担交互，Go 进程托管内核。补充跨页面追踪、历史评测回看、存储告警、移动端检查和解压后冒烟。 | 当前是本机全栈产品，未使用 Electron。跨端类型各自定义，无按序事件推送或统一可操作错误信封。已有停止解析、停止对照和询价快照。下一步要验证手工编辑的冲突处理。 |

把用户提供的 Folio 课例映射到本项目时，Renderer 对应 React，命令通道对应 HTTP，Host 对应 Gin 与连接管理，Runtime 对应 Go 包。没有 Preload、Electron Main、Pi 子进程或 IPC。界面从服务端获取已保存状态，仍有前端价格预览和草稿编辑。**服务端是已提交事实源，界面没有完整的事件回放能力。**

## 03　五个值得讲清楚的设计

### A　允许模型提建议，限制建议的证据来源

**问题**　大模型可以猜出货号，也能碰巧算对总额。若工具结果还没有返回给模型就准许提案，无法保证决策依据来自检索。

**链路**　`internal/agent/local.go parseLocal` 提供独立候选。`model.go config.interpret` 发送精简当前单，以 `search_products` 的命中结果更新本次已见 SKU 集合。`previous_quotes` 按客户查前三笔候选，成交记录优先。`validateProposal` 检查已见商品、证据连续子串、规格、数量、动作和本地明确项。提案不能传价格字段。明确业务信息仍由规则合并。无商品变更的澄清另作判断。

**这次修了什么**　新增“同轮先检索后提案”和“提案后夹带其他调用”。修复前第一种会在尚未观察检索结果时被采纳为模型提案，第二种会提前返回并漏记后续调用。现在先检查整批，只要提案与其他调用同轮出现就逐项记拒绝并回退。相同规范化检索跨轮重复，或历史工具跨轮重复，终止并记 `repeat_tool`。测试见 `internal/eval/trajectory.go scenarios` 与 `internal/agent/trace_test.go`。

**取舍**　模型最多 5 轮、累计 10 次工具请求、单轮最多 6 个，模型阶段总时限 22 秒。拒绝混合操作可能增加正常提案所需轮次。保守校验可能拒绝正确但表达新颖的提案。原文子串校验也无法证明对否定、指代、隐含条件的理解正确。

### B　按客户说的日期核价，将对客措辞和内部依据分开

**问题**　“昨天的价格”不等于最近成交价。缺数据时用阶梯价代替客户指定价格，可能造成错误承诺。

**链路**　`main.go analysisRequest` 限定客户和报价时间。`internal/agent/local.go requestedPriceDate` 与 `price_scope.go applyPriceTerm` 识别日期和涉及的商品。`dated.go lookupDatedPrice` 同查当前保存记录与归档版本，限定客户、商品 ID、SKU、单位、有效单价、已发送或已成交，以单号和版本去重。精确日期价格一致才引用，冲突或缺失保留待核价，缺失时最多列三个邻近日期参考。`resolveLine → checkItems → customerReply → quoteAnswer` 分离内部估算与对客措辞。`web/src/Editor.tsx replyMatches` 在手改后隐藏失效建议。

**两个实际返回**　样例目录的小号白盒 100 个，单价 520 分，合计 52,000 分。

> 您好，100 个小号白色礼品盒，单价 5.20 元，合计 520 元。

演示单移除唯一匹配的盒子并改为 3,700 个纸袋。固定样例没有可确认的昨日价格，内部暂估 7,400 元，对外保留核价承诺。

> 好的，牛皮纸袋改为 3700 个，盒子这次先不做。昨天的单价我再核对一下。这周先不打扰您，下周三等您联系。

**取舍**　`quotes.go changeAs` 在销售标记发送时生成 `SentAt`，另存版本时清空新稿的标记。`internal/domain/reference.go ReferenceDay` 按上海日期取价，早于查询时点的发送记录可用，未来或无法解析的标记跳过。旧记录缺少标记时才看报价日期。`PriceReview` 标出两类来源。标记发送不能证明实际送达。若昨天在聊天中谈过、系统未保存，服务无法找回。“按原单价”走 `previousLine`，与指定日期查询语义不同。不能把较近参考价描述成已核定的昨日价。`review.go revisionMessage / review` 允许部分改单沿用原始时间重算，遇到多行合并消息或内容已改会停止。

**多轮边界**　`internal/agent/conversation_test.go` 验证含糊的取消请求得到「两种都要保留」时不丢明细。「单价一块八毛五分」转为 185 分，超过分精度先追问。原指定日未核实的单价在下一轮只改数量时继续按原日期查证，绝不把暂估数自动当作客户已认可的价格。

**跟进方向**　`AwaitCustomer` 表达等待客户、暂停主动联系，`FollowUp` 另存内部查看日。明确勿扰且没有日期时，不补三天后的默认跟进。供销售在日程和详情中查看或修改，没有自动发送功能。

### C　让审核约束落在服务端

**问题**　弹窗确认无法表达谁有权批准，也无法阻止同事覆盖旧版。`teams.go authorize` 根据会话选择仓储并核对当前账号。`auth.go authenticated / checkMembership` 在受保护请求入口复核当前成员，发现移除或权限变更后撤销旧身份的会话。`quotes.go changeAs` 核对客户、版本、修订号、阶段、制单人和提交人。新建或修订都回到草稿。提交和审核时 `checkQuote` 重新核对商品、单价区间、阶梯标准、库存与交期，重新计算整数分总额。批准前还会核对风险列表是否变化及风险确认。正式导出入口另查允许的状态和可选修订号。

**审核人**　演示允许同一人确认。正式团队要求本版制单人与提交人以外的管理员或审核员批准或退回。普通销售没有审批权限。邀请码单次有效。管理员也受自审约束。不能证明两个账号属于两个自然人。旧单缺制单或提交人记录时须退回重存。名册变化由隔离测试直接修改存储模拟，本版没有离职或角色变更管理界面。

**取舍**　`Version` 标识保存版本，`Revision` 用于并发控制。`store.go update / persist` 在进程内串行写快照，文件先临时写入再替换，数据库按旧修订号条件写入。适合本机团队，数据增长会放大全量读写开销。客户和商品共享团队可见性，权限粒度还未细分到单个销售。见 `teams_test.go TestTeamIsolationAndReview` 与 `quotes_test.go TestStoreConcurrentApprovalOnlyCommitsOnce`。

### D　同一笔订单保留业务原因和技术轨迹

**链路**　`record.go recordRequests` 为已接入路由生成服务端 Trace ID，在进程日志记录开始与结束。`internal/observe/trace.go Start / Begin / Context / End / Finish` 组装父子步骤，密封运行结果，标注耗时、轮次、提供方 HTTP 状态和已验证用量。`runWriter` 在发送首段响应前持久化。`Entry.TraceID` 关联业务日志。`journal.proposal` 校验同团队、同操作人、同客户、报价及版本，`RunRecord.previous` 串联后续状态变更。来源关联只说明建议出处，无法证明保存稿逐字等于建议。

**诊断**　模型 HTTP 200 但缺少工具时，连接测试应记为失败，普通业务成功使用本地结果时记为回退。客户补充规格、保存、提交、异人审核与导出各有独立请求编号。打开来源轨迹可以沿上游核对。旧业务日志缺少 ID，跨版本的链可能在此中断。

**取舍**　完整保存一次已结束的技术执行树，不保存模型隐式推理、原始请求和凭证。技术存储写入失败会发出 `X-Trace-Storage: failed`，业务成功不会因此自动重做。工作区提交携带待补记的快照，完整技术记录另存。同步写入会增加响应等待。耗时截至封存，不含本次写日志、网络传输或页面绘制。未接后台采集平台或计费对账。

**异常补记**　`record.go writeWorkspace → outbox.go stageTrace` 在同一份业务快照内写入 `Run.Snapshot`。正常收尾用 `Finish` 写完整轨迹。查看运行记录或下次工作区写入时，`undelivered` 跳过在途请求，按团队和编号去重，每次尝试最多 8 条，首次失败停止本批。`journal.recover` 文件模式持锁判重，PostgreSQL 依赖唯一键。补记只还原到提交前，页面标明 `recovered`，HTTP 状态 0 表示未知。确认过的待补条目由后续成功的工作区编辑清理。持久故障可能使队列增长。

### E　跨登录续问与迟到响应

**问题**　模型耗时跨越了用户操作。一个窗口移除询价时，另一个窗口可能还在等回复。只在发出请求时验证一次，会把已经移除的询价重新写回来。

**链路**　`inquiries.go rememberTurn` 以操作者和原追踪编号关联最近一轮。每人最近 10 份、每份最多 20 轮、7 天可访问，演示区额外限制总计 20 份。保存或丢弃后移出。过期按读取时间判定，在后续解析时清理。团队业务日志仍保留原文。`basis / staleReason` 检查目录、客户、依赖的报价历史、相关跨日条件和版本。`verifyContinuation` 在调用前和写入锁内各检查一次，`consumeTurn` 在保存事务中消费来源。带同一解析编号重复保存会被拒绝。

**取舍**　沿用整份商品目录摘要降低漏判风险，不相关的商品变动也可能要求重新核价。会话快照不保存模型上下文和后续手工修改。登录撤销会取消在途模型请求，停止操作无法撤销已经提交的数据。断连、退出或过期之后不会自动重放已发出的请求。

## 04　逐项核查 12 类能力

下表中“已实现”表示存在具体执行链路。“部分实现”会列出实际边界。“依赖实现”标明第三方提供的底层能力。“未实现”表示在检查范围内没有找到执行路径。未实现项所列路径是最相近的排查位置。包内文件名以 `internal/agent/` 为起点，其余文件使用仓库相对路径。

### 1　Agent Runtime　运行时

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 推理与工具执行循环 | 已实现 | `agent.go analyzeRequest`、`model.go interpret`。按上下文、工具结果、再请求迭代。仅启用模型后进入循环。 |
| 状态与会话 | 已实现 | `local.go plan`、`internal/domain/types.go Request / Result`、`auth.go loginSession`。运行候选、报价和登录会话各自独立。 |
| 事件系统、流式输出 | 未实现 | `model.go request` 明确关闭 stream。`observe.Span` 是进程内采集结果，`main.go` 一次返回 JSON。无订阅、事件序列或 SSE。 |
| 超时与取消 | 部分实现 | `main.go analyze` 55 秒外层时限，`interpret` 22 秒，HTTP 继承上下文。`Inquiries.tsx` 与 `Comparison.tsx` 用 AbortController 取消请求，`connection.go stopRequests` 在退出或断开时取消在途模型调用。存储过程和全部本地循环未实现逐步抢占。 |
| 重试、恢复 | 部分实现 | `deepseek.go TestDeepSeek` 与 `interpret` 的探针只对无效提案额外纠正一次。业务回退本地。完成的询价可恢复。无通用网络重试或执行中断点续跑。 |
| 持久化、生命周期 | 部分实现 | `store.go persist`、`journal.go append` 保存业务和技术结果。`auth.go revoke` 回收会话，`connection.go close` 清空会话密钥。没有持久化执行栈。 |

### 2　Agent Harness　执行框架

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 上下文构建、注入、裁剪 | 已实现 | `main.go analysisRequest` 按客户和日期挑选。`model.go compact / productHits` 对当前单和历史只取必要列，单次最多 12 个商品、3 份历史。当前消息和待确认问题仍可能含敏感信息。 |
| 上下文压缩 | 部分实现 | `compact` 是字段投影。无语义摘要、Token 预算压缩、滑动窗口。 |
| Prompt 组织 | 已实现 | `model.go instruction / promptVersion / tools` 维护单组系统指令、版本和工具定义。探针可指定下一步工具。 |
| Middleware、Hook | 部分实现 | Gin 提供管线，项目的 `recordRequests`、`authorize` 处理追踪和权限。内核显式调用 `observe.Begin`，没有插件式模型钩子。 |
| 执行策略、隔离 | 已实现 | `analyzeRequest` 先本地再可选模型。每个请求独立构造 messages、seen、readRound，禁止跨客户传历史，限制轮数与工具数。 |
| 长任务处理 | 未实现 | `main.go routes` 同步处理，有请求超时。没有作业所有者、队列、心跳。 |

### 3　Skills 与 Instructions　指令与领域知识

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 项目级指令与 Agent 指令 | 部分实现 | `model.go instruction` 固定工具选择、禁止操作与证据要求。README 是人的操作说明，无加载项目级指令文件的逻辑。 |
| Skill 定义、管理、自动发现、加载与渐进加载 | 未实现 | `model.go tools` 为编译期清单。开发时使用的外部技能没有进入产品运行链。 |
| 工作流与领域封装 | 已实现 | `language.go normalize / dateIn`、`variants.go unavailableVariant`、`dated.go`、`quotes.go changeAs`。规则编码规格、日期、审批顺序，修改需发版。 |

### 4　Tool System　工具系统

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| Tool 抽象、Schema、注册 | 已实现 | `model.go function / tools` 生成三个函数工具的 JSON 定义，参数约束包含 required 与 additionalProperties。工具声明不替代后端校验。 |
| 选择、调用与路由 | 已实现 | `interpret` 按工具名分派，可多次查询再独立提案。读取当前请求的商品和同客历史，工具结果编码为消息回填。 |
| 发现、MCP、OpenAPI 自动转工具或 MCP | 未实现 | 静态声明和 switch，未发现运行时注册中心、协议连接或规范转换。 |
| 权限与边界 | 已实现 | `readQuery / validateProposal`、`catalog.go historyFor`。不接受历史客户参数，检索后校验 SKU，未暴露写库、审批、发信工具。 |
| 错误、结果标准化与重试 | 部分实现 | `diagnostics.go problemCode / diagnosis` 提供错误分类与中文原因，查询结果用结构化数组，探针可纠正一次。无统一工具接口重试契约。 |
| API、数据库、搜索、文件、Shell | 部分实现 | `request` 调兼容模型 API，`productHits` 搜索内存目录。`store.go` 与 `internal/sheets` 由宿主操作数据库、表格。模型不能自行查 SQL、联网搜索、读写文件或运行命令。 |
| 低层 HTTP、推理、工作簿编解码 | 依赖实现 | Go 标准库 net/http、外部模型服务、Excelize 分别提供。项目实现消息协议组装、校验和业务列映射。 |

### 5　Memory & State　记忆与状态

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 短期记忆、工作记忆 | 已实现 | `Editor.tsx analyze` 回传当前草稿，`parseLocal` 恢复待答问题，`interpret` 维护单次工具消息。可接续“礼盒200个 → 小号”。 |
| 会话状态与项目记忆 | 部分实现 | `auth.go sessions` 保存会话，`store.go storedWorkspace` 保存团队数据、操作者的待续询价及待补记轨迹。没有任意会话跨时间自动续写或通用项目记忆库。 |
| 长期业务历史、持久化 | 已实现 | `catalog.go historyFor / previousLine`、`dated.go lookupDatedPrice` 使用同客户保存过的报价和归档快照。 |
| 历史经验管理、向量检索 | 未实现 | 未发现失败样本自动归纳、向量生成或相似度查询。`compose.yaml` 虽用带 pgvector 的镜像，实际 SQL 使用 JSONB。 |

### 6　Environment & Sandbox　环境与沙箱

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 文件系统与工作区 | 已实现 | `teams.go forMember` 根据会话解析工作区，本地校验团队标识再选路径，禁止客户端自选任意路径。 |
| Shell、代码执行、浏览器、Git 工具 | 未实现 | `build.ps1` 和 Playwright 仅用于开发验证。Agent 不控制浏览器、终端或 Git。 |
| 容器、虚拟机 | 部分实现 | `Dockerfile` 多阶段构建与非 root 进程、`compose.yaml` 本机端口映射。依赖 Docker，未实跑容器或实现单任务 VM。 |
| 沙箱、网络及凭证隔离 | 部分实现 | `main.go routes` 约束 Host 和来源，`model.go interpret / request` 要求 HTTPS 或回环 HTTP、禁重定向。页面密钥随会话销毁，环境变量为服务共享。无每次运行网络沙箱、出站域名全局白名单或系统钥匙串。 |
| 资源限制 | 部分实现 | `main.go` 请求 5 MiB、消息 30,000 字节，`internal/sheets/read.go inspect` 解压限制 32 MiB，`model.go` 限响应读取、轮次和调用数。未限制进程级 CPU、内存或团队预算。 |

### 7　Multi-Agent　多智能体

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 子 Agent、通信、调度、交接、Agent 作为工具 | 未实现 | `analyzeRequest` 只有一个解释器。本地解析是确定性函数，审核员是应用用户。 |
| 并行执行、Supervisor、动态任务拆分 | 未实现 | `interpret` 顺序遍历调用。多用户并发、测试 goroutine 都不能作为多智能体证据。 |
| 多 Agent 上下文隔离与结果聚合 | 未实现 | `plan` 和上下文边界只覆盖一次请求。未见多角色独立上下文、委派协议或共识算法。 |

### 8　Planning & Feedback　规划与反馈

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 任务分解、步骤管理 | 部分实现 | `local.go clauses / parseLocal` 分拆语句，`plan.Changes` 按商品表达 set、add、subtract、remove。`build` 按固定顺序执行，无通用任务图。 |
| 通用 Plan、Todo、Reviewer Agent | 未实现 | `plan` 是报价变更结构体，`changeAs` 是人审流程。没有独立评审模型。 |
| 自检、工具后验证、测试 | 已实现 | `validateProposal` 与本地动作交叉核对，`checkQuote` 重算，`deepseek.go TestDeepSeek` 检查 500 个、200 分、100000 分、无问题和模型路径。 |
| 诊断、自动重试、闭环 | 部分实现 | `diagnosis`、`correct_proposal`、`review.go review` 支持探针纠正、局部回退和人工复核。重算只读，需手动保存。没有自动学习和循环自愈。 |

### 9　Security　安全机制

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 会话、权限与工具权限 | 已实现 | `auth.go setSession / handleAuth`、`teams.go authorize`、`model.go interpret`。会话选择团队，写请求核对操作人。连接测试用虚构商品。 |
| 高风险操作确认、Human-in-the-loop | 已实现 | `quotes.go changeAs` 限制审核、显式风险确认。`main.go` 导出检查状态。人工标记已发送不证明客户收到。无独立身份核验。 |
| Prompt Injection 防护 | 部分实现 | `instruction` 声明客户与工具数据不可信，`readQuery`、`validateProposal`、动作白名单限制可执行后果。没有完备的语义注入检测或对抗集证明。 |
| 输入与输出校验 | 部分实现 | `main.go bind`、`quotes.go checkQuote`、`internal/sheets/read.go inspectSheet`、`customerReply`。限制数量、复算、拒绝公式、分离对客文案。通用 JSON 绑定没有全局拒绝多余键，文本仍需人工核查。 |
| Secret 管理与网络边界 | 部分实现 | `auth.go passwordDigest / tokenHash`、`connection.go close`。密码用带盐 Argon2id，邀请码存摘要。模型配置可能向服务商发送客户原话、商品和近期部分明细。团队内部业务日志有原文。 |
| 密码算法、数据库连接 | 依赖实现 | `go.mod` 中 x/crypto 与 lib/pq 提供底层实现。项目负责参数、会话回收、SQL 条件和存储选择。没有安全认证结论。 |

### 10　Observability　可观测性

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 日志、Trace、Span、执行与工具轨迹 | 已实现 | `record.go`、`internal/observe/trace.go`、`journal.go list / detail`、`web/src/Runs.tsx Timeline`。请求编号、上游关联、父子步骤、状态、调用数、耗时、HTTP 与错误码。 |
| Token、延迟与成本 | 部分实现 | `model.go request`、`Span.SetUsage` 校验三个计数非负且相加一致。`UsageReports` 标明覆盖轮数。部分用量不能推算整次费用。未接入真实计费。 |
| 错误监控、导出 | 部分实现 | 按错误码、状态和 ID 检索，损坏行计数，持久化异常提示。`Runs.tsx exportTrace` 白名单导出。无告警值班、集中式日志聚合、抽样或自动保留策略。 |
| Langfuse / OpenTelemetry | 未实现 | 自建 Go 数据结构和团队查询。无上述 SDK、OTLP 导出、跨服务上下文传播。 |

### 11　Agent Evaluation　评测

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| Golden Dataset、结果评测、规则判分 | 已实现 | `internal/eval/report.go fixture / Run`、`customer.go checkReplies`。预置日期、档位和期望结果，核对金额、动作、问题或措辞。用例内嵌源码，未建独立语料版本平台。 |
| 轨迹、成功率、回归与自动评测 | 已实现 | `internal/eval/trajectory.go evaluateTrajectory` 调 `agent.Simulate`，比较模型轮次、服务状态、工具序列、错误、引擎与结果。`cmd/qfeval/main.go` 失败返回非零退出码。 |
| 工具成功率与真实模型质量 | 部分实现 | `compare.go compareLive` 和 `internal/eval/compare.go CompareWith` 支持逐例比较业务事实、回复检查、工具和用量。未按真实线上流量持续聚合，故障注入分布不代表真实服务。 |
| 模型评审 | 未实现 | 规则和测试脚本判定，没有 LLM 裁判、多人盲标一致性或真实模型留出集。 |

### 12　Production　生产化与长任务

| 能力 | 状态 | 代码、实现与作用 |
| --- | --- | --- |
| 常驻服务、长任务、Checkpoint / Resume、恢复 | 部分实现 | `main.go main` 启动 Go HTTP 服务，已保存数据可重读。`GET /api/inquiries/:id` 可重建本人最近成功的解析和消息。没有任务级 checkpoint 或进程中断续跑。 |
| 后台任务、调度与队列 | 未实现 | 跟进日期供页面查看。`auth.go time.AfterFunc` 是登录到期计时器，无外发调度或持久任务队列。 |
| 并发控制、多租户 | 部分实现 | `Store.update`、`persistTeam`、`journal.teamLock`，按团队选仓储、进程内锁与 SQL 条件更新。团队隔离实测通过。无独立数据库租户、分布式会话、跨进程文件锁。 |
| 限流和成本 | 部分实现 | `auth.go login` 限制失败窗口，`model.go` 有调用上限。没有模型费用配额、按团队限流或预算账本。 |
| 水平扩展 | 未实现 | 账号和快照可进 PostgreSQL，登录态、模型连接和锁仍在进程内。仓库没有多副本验证。 |
| 构建、测试、打包、发布 | 部分实现 | `build.ps1`、`package-windows.ps1`、`verify-package.ps1` 与 `web/smoke.mjs` 覆盖构建、ZIP、SHA256 与解压冒烟。未签名、未自动更新、未配置线上发布和开源许可。 |

## 05　评测、复现与证据

### 这次跑出了什么

| 检查 | 结果 | 判定范围 |
| --- | --- | --- |
| 固定业务结果 | 125 / 125 | 商品与阶梯价 22、组合与多轮 12、改单试算 16、折扣审核 10、库存交期 12、信息不足与越权 24、跟进 15、日期查价与回复 2、对客回复 12。 |
| 模拟模型轨迹 | 18 / 20 → 20 / 20 | 同一组 20 个脚本，修复前后各跑一次。2 个正常、18 个要求回退。实际模拟模型请求 32 次，工具尝试 30 次，其中 16 次被拦截。 |
| 工具计数口径 | 14 / 30 未被拒绝 | 包含刻意构造的异常。无命中查询也可能是一次成功返回。该比值既非模型准确率，也非生产工具成功率。 |
| 配对对照 | 两侧各 8 / 8 | 固定模拟响应中 5 例提案被采纳且正确，3 例按预期回退。15 次模拟请求，14 次工具尝试，其中 2 次被拒。包含制单与发送跨日、跟进方向校验。 |
| 隔离 HTTP 对客用例 | 24 / 24 | 编译后进程、临时数据、真实 HTTP，对照报价事实及禁用措辞。与上表对客场景有重叠，不合并计算。 |
| Go 与存储 | 通过 | Go 测试含临时 PostgreSQL 实例、并发写入、损坏日志、取消与落盘失败，另跑 go vet。语句覆盖率为根包 84.9%、agent 86.2%、observe 92.0%、eval 92.7%、domain 100%、sheets 90.9%。qfcompare 命令行包 75.8%，qfeval 入口 0%，另行实跑。 |
| 构建与浏览器 | 通过 | TypeScript 严格检查、Vite 生产构建、Chrome 无头流程。模拟多人异账号审核、团队隔离、旧回复收起、轨迹筛选、刷新、移动布局、脱敏 JSON 导出。 |
| 真实模型、生产指标 | 待测 | 没有使用真实 DeepSeek 密钥。本次无法归因用户之前那笔连接异常。未测客户采纳率、真实延迟分布、每单费用或成交率。 |

[配对结果 JSON](comparison-v4.json) 使用虚构数据。网页真实对照需在本次登录中启用 DeepSeek，并在每次选择 1、4 或 8 个样例后确认。总时限 60 秒，每例至多 5 次模型请求，服务故障停止后续样例。已发出的请求可能计费。`compare_test.go` 以替代传输层验证同意、身份隔离、真实模式计数和 HTTP 429 停止，未向提供商发送请求。

[逐条评测结果 JSON](evaluation-v3.json) 保留输入、期望和实际输出。`TestTrajectoryDetectsFalseSuccess` 刻意改错期望工具路径和回退判据，验证判分器能拒绝错误执行。`TestProbeCorrectionTrace` 验证探针先出错、纠正一次再通过。`TestRecordedFallbackProbeAndPrivacy` 验证 HTTP 200 下的失败与降级分开记录。只在本轮套件中执行的脚本不会访问模型服务。

### 如何追查一次问题

1. 在「运行记录 → 请求轨迹」按 Trace ID、报价 ID、客户 ID、操作人 ID 或错误码检索。技术摘要与业务日志都可进入详情。可从评测中心重新运行，或打开历史评测详情核对当时的业务通过数、失败序号和轨迹结果。
2. 先看根状态，再看模型轮次、HTTP 和工具挂在哪个父步骤上。`success` 表示执行完成，可能仍有业务待确认。`fallback` 表示模型链路未采纳，本地规则产生了结果。`error` 表示该操作失败。`cancelled` 表示请求取消。
3. 例如显示“2 次请求 · search_products”时，先看第二次 `model/chat`。`no_tool` 表示没有得到所需工具，`truncated` 表示输出被截断。若出现 `validate_proposal`，再检查 `sku`、`quantity`、`evidence` 或 `schema`。不要仅凭请求次数推断根因。
4. 技术详情可导出 JSON，剔除账号、客户、报价编号与金额。对外分享前仍应复核。历史业务日志含客户消息，不能直接当作公开样本。

### 存储、范围与复现

文件模式在工作区文件旁创建 `.traces/<团队>/<北京时间日期>.jsonl`，按行追加并同步。数据库模式使用 `quoteflow_traces`。`GET /api/traces` 返回分页摘要，`GET /api/traces/:id` 按会话团队取详情。无有效成员归属的失败进入 `_system`，不会暴露给任一业务团队。支持的操作由 `record.go operations` 明列，涵盖登录、注册、演示、注销、邀请、询价、核对、连接、评测、报价变更、客户与商品维护、表格进出与报价导出。静态资源、健康检查、状态查询、成员列表与追踪读取等不在范围内。

技术字段中没有密钥、Cookie、原始客户消息、完整模型出入参或思维链。团队日志仍含 ID、价格等内部信息。控制台输出开始与完成摘要，工作区提交可按编号补记。没有工作区提交的登录、读取、评测、失败请求等在崩溃或技术日志写入失败后仍可能缺记录。文件查询扫描团队历史，暂不自动清理。存储异常时以业务状态为准，先检查已有结果再决定是否重试。

在源码根目录执行以下命令。指定 `QUOTEFLOW_TEST_PG_BIN` 为本机 PostgreSQL bin 目录时才会额外启动独立测试库。浏览器回归使用临时数据和随机端口。打包脚本使用当前已有的可执行文件和 web/dist，构建新包前先确认两者版本一致。

```powershell
go test -tags=nomsgpack -count=1 -cover ./...
go vet -tags=nomsgpack ./...
go run ./cmd/qfeval
go run ./cmd/qfcompare
node web/customer-regression.mjs
node web/smoke.mjs
node web/trace-regression.mjs
.\package-windows.ps1
.\verify-package.ps1
```

## 06　第四板斧的产品验收与后续优先级

| 产品状态 | 实际落点 | 尚缺的验证 |
| --- | --- | --- |
| Loading | `Editor.tsx busy`、`Evaluation.tsx`、`Runs.tsx useRead` 标记等待、禁止部分重复提交 | 解析与对照可停止，尚无进度流和暂停续跑。 |
| Empty | `Runs.tsx`、`main.tsx BusinessLogs` 与空团队初次进入提示 | 仍需用新销售做首次体验观察。 |
| Partial | 本地回退仍出建议，未解决价格和规格另列，`changeAs` 拦截未解决项提交 | 应用真实失败样本检查用户是否理解“暂估”。 |
| Stale | `replyMatches` 隐藏过期文案，报价 Revision 与工作区修订头拦截旧写入，`useRead` 丢弃过期请求结果 | 未提供跨窗口实时协同或逐字段冲突合并。 |
| Error / Retry | `shared.tsx requestError / request` 附追踪编号，读失败可刷新，技术存储失败提示核对 | 无全局错误信封和幂等提交键，不能安全地盲目重放写入。 |
| 视觉退化与发布 | `web/smoke.mjs` 验证 390 像素下页面宽度及桌面流程。`web/trace-regression.mjs` 验证解压后跨重启恢复、取消以及脱敏导出。`verify-package.ps1` 检查本地 ZIP 校验值及内容范围，并从解压目录启动程序 | 校验值不能验证发布者身份。未验证安装程序、签名、自动更新或跨系统兼容性。 |

**数据一致性。** `outbox_test.go` 在技术存储不可写时完成解析与保存，恢复存储并重启两次后，核对没有重复报价、业务日志或版本递增。`postgres_test.go` 用独立库验证补记。`continuation_test.go` 阻塞模拟服务，在途移除与注销都不能创建新快照。后续可补日志保留期限、积压告警、索引和故障清理演练。

**再补真实效果基线。** 留出脱敏且未参加调优的询价，按规格歧义、历史价、改单、跟进分层，分别比较规则和启用模型两种方式。记录首轮提案有效率、按单回退率、报价事实正确率、无需改写可发送率、人工核价时长、P50/P95 与用量上报覆盖率。失败、取消、无效数据要单列，费用需按真实用量和账单核验。没有这些数据前不承诺提升幅度。

**之后再扩承载。** 优先统一 HTTP 契约和错误行动提示，补充用户手动修改字段的保存与冲突处理。只有出现离线安装、系统托盘或系统凭证库等明确需要时再评估 Electron。现阶段不增加多 Agent 调度、向量库或桌面迁移成本。

### 方法参考与证据边界

结果与过程分别评分的设计参考 [Anthropic 的 Agent 评测方法](https://www.anthropic.com/research/demystifying-evals-for-ai-agents)。用量和模型操作字段的设计对照 [OpenTelemetry GenAI 属性目录](https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/)。二者仅用于方法比较，项目实现以本地源码和测试为准。四板斧来自本次对话与用户提供的承载案例，不把 Folio 的技术栈计为 QuoteFlow 能力。
