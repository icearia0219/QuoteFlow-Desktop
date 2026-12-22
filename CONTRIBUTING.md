# 在本地开发 QuoteFlow

[中文首页](README.md) · [功能成熟度与发布清单](docs/Release-readiness.md) · [桌面构建与回归](docs/Desktop.md)

在自己的工作区开发。复现问题请用演示账号、虚构客户和测试商品。把模型和渠道凭据留在本机，默认走本地规则。不要把原始客户聊天、邮箱授权码、工作区目录或个人备份放入提交、截图、Issue 或 PR。涉及私密信息时请先联系仓库维护者，避免在公开问题中贴出复现数据。

## 最小开发环境

使用 Go 1.25+、Node.js 24 和 npm。Windows 桌面构建需要 PowerShell 7 与 Chrome。在仓库根目录按 [README](README.md) 启动网页演示。启动时请避免使用带有真实渠道配置的终端。已有工作区会保留数据，干净复现请使用新的检出目录。

| 修改内容 | 先读 | 验证 |
| --- | --- | --- |
| 会话核价与人工接管 | [来信合并](assist.go)、[工作台操作](workbench.go) | [会话用例](web/workbench-smoke.mjs)、[金额拦截](web/desk-guard-smoke.mjs) |
| 手动来信与邮件 | [消息服务](messages.go)、[录入表单](web/src/Inbox.tsx) | [录入回归](web/manual-entry-smoke.mjs)、[邮件回归](web/mail-thread-smoke.mjs) |
| 报价、库存和履约 | [报价](quotes.go)、[订单](orders.go)、[库存](stock.go) | [完整交易](web/journey-smoke.mjs) |
| 模型、工具与评测 | [Agent](internal/agent)、[评测](internal/eval) | Go 测试、评测中心的离线用例 |
| 桌面宿主 | [主进程](desktop/src/main.ts)、[Go 服务](desktop.go) | 桌面策略测试、解压后运行验证 |

## 提交检查

先针对改动加入失败用例。使用项目锁文件和下列命令核对结果。

```sh
go test -count=1 -tags=nomsgpack ./...
go vet -tags=nomsgpack ./...
npm ci --prefix web
npm run build --prefix web
npm ci --prefix desktop --ignore-scripts
npm test --prefix desktop
node --test scripts/check-source.test.mjs scripts/source-snapshot.test.mjs
node desktop/icon.cjs --check
```

上述桌面单测不启动 Electron。制作安装包请按[桌面说明](docs/Desktop.md)重新运行完整构建。界面变更需在桌面包上检验，并记录是否使用模拟数据、是否触发真实外发。只验证安装包摘要无法证明安装卸载流程可用。

按文件选择要暂存的改动，随后检查将提交的内容。

```sh
git diff --cached --stat
git diff --cached --check
node scripts/check-source.mjs
```

最后一项核对 Git 索引中的版本信息、Markdown 行内文件链接以及项目忽略规则。它会阻止常见本地业务文件、备份、原始邮件和构建目录进入源码提交，无法检查所有文件正文与历史。请逐项审查新增文件，特别是图片、视频、示例表格和配置。

提交后按[独立源码包检查](docs/Source-snapshot.md)复查归档内容。修改媒体或示例需更新来源说明和核对摘要，不要提交日常工作区、真实收件或运行中的凭据。

## 变更说明

用 [Issue 模板](.github/ISSUE_TEMPLATE/change.md)描述问题、期望和可复现步骤。用 [PR 模板](.github/pull_request_template.md)说明变更、验证命令、未覆盖场景和回退方式。更新版本时同步两个包及锁文件、运行时版本、界面、验收清单和 [CHANGELOG](CHANGELOG.md)。向 main 提交 PR 会执行[只读检查](.github/workflows/ci.yml)。

自有代码采用 [MIT](LICENSE)。请确认你有权贡献所提交的代码或素材。新增依赖时核对[第三方声明](docs/Assets.md)并运行 `node scripts/notices.mjs --check`。请用虚构数据制作样例，不附真实客户信息、授权码或工作区备份。
