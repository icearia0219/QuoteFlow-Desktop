# 0.34 素材与依赖复核

[项目首页](../README.md) · [图标构造说明](Brand.md) · [独立源码包](Source-snapshot.md) · [第三方声明](ThirdPartyNotices.txt)

2026-12-22 复核。项目自有代码按 [MIT](../LICENSE) 发布。第三方组件保留各自许可。以下记录说明在本次候选源码包里保留了哪些文件、如何生成和检查。它不构成商标检索或权属法律意见。

## 源码仓库中的九份媒体文件

| 项目 | 生成与复核 |
| --- | --- |
| `web/public/logo.svg`、`desktop/assets/quoteflow.ico` | [图标生成器](../desktop/icon.cjs)以几何坐标绘制蓝底、白色方圆 Q 和浅蓝折带，不导入旧 ICO、外部图片或字体。SVG 和 11 个尺寸的 ICO 共用几何定义。已验证每帧尺寸、透明度和 Windows 解码 |
| [会话核价](Inbox-0.34.png)、[客户改量](Revision-0.34.png)、[收款完成](Order-0.34.png) | 直接重新截取 v0.34.0 的本机程序界面。使用独立演示工作区、虚构客户、模拟微信客服消息和本地报价规则，逐张查看画面。未使用真实邮箱、联系人或桌面截图 |
| [README 商机看板](QuoteFlow-workspace.png) | 2026-12-23 补充。将演示工作区的商机看板实机截图放在 CSS 绘制的背景上，使用虚构客户和金额。导出为 1600 × 814 PNG，未修改原有发行包 |
| [48 秒工作台实录](QuoteFlow-demo-0.34.mp4)、[README 动图](QuoteFlow-agent.gif) | 取自 v0.34.1 网页客户聊天端和会话工作台的本机操作录屏，使用虚构数据和本地核价规则。后期添加缩放、指针、连线、字幕与程序合成的配乐。原片为 H.264 / AAC、1920 × 1080、60 fps，完整解码 2,880 帧。动图截取三条来信合并核价的片段，1024 × 576、95 帧，循环播放。见[分段说明](Demo-0.34.md) |
| [示例报价单](示例报价单.xlsx) | 虚构报价工作簿。核对 10 个 OOXML 部件，仅改动核心属性，移除默认作者和创建、修改日期。Excelize 复读验证 11 行内容无变化 |

报告的 Markdown 和 HTML、两封使用保留示例域名的 EML、评测 JSON 属于文本资料。第三方品牌仅用于说明兼容接口或资料出处。界面通用图标来自 Lucide，对应声明见下文。

## 历史隔离

- 0.33 已排除六张来源不完全的早期概念稿、两份带嵌入字体的 PDF 及首版视频。报告改用 Markdown，报价示例改用上述工作簿。
- 0.34 替换两份旧图标、上一版封面与视频。28 张历史界面截图退出分发，旧操作说明改用文字或本版实测图。旧版截图保留在本地，不再进入新提交。
- 当前公开仓库基于独立源码快照初始化，历史截图、旧版附件、旧标签和开发者的私人邮箱均未随迁。

## 随包的依赖声明

| 层 | 本轮核对依据 |
| --- | --- |
| Go | 对 Windows amd64、CGO 关闭、`nomsgpack` 的依赖树和运行时二进制的模块信息交叉核对，计 27 个外部模块，含 `golang.org/x/sys v0.37.0`。邮件检查工具使用的模块也在其中。声明包含 Go 标准库及所用子目录中单列的许可。 |
| Web | 依据 `web/package-lock.json` 和实际安装版本收录 React、React DOM、scheduler、lucide-react 四个生产依赖。Lucide 的文件同时保留 ISC 和 Feather 的 MIT 文本。另收录可能在构建产物中注入辅助代码的 Vite、Rollup 与 esbuild。 |
| 桌面 | Electron 的原始声明分别保留为 `LICENSE.electron.txt` 和 `LICENSES.chromium.html`。桌面安装目录另有本项目 `LICENSE.txt` 和 `ThirdPartyNotices.txt`。Web 版在根目录保留 `LICENSE`，在 `docs` 下保留声明全文。 |

## 更新与验收

在已按锁文件安装 Web 依赖、已缓存对应 Go SDK 和模块的 Windows 构建机上，从仓库根目录运行以下命令。生成器离线执行，缺少依赖、缺少主许可文件或前端版本不一致时会报错。

```powershell
node scripts/notices.mjs
node scripts/notices.mjs --check
```

[生成器](../scripts/notices.mjs)收集所选模块根目录里的 LICENSE、COPYING、NOTICE、PATENTS、COPYRIGHT 及其常见文本扩展名，规范换行、合并相同文本并保留组件名。它不逐文件判定权属，也不覆盖所有仅供开发的工具。更新依赖时请复核新增的例外条款和内嵌资源。替换截图、样例或视频时请先检查内容和元数据，再更新清单。打包后分别运行 `verify-package.ps1` 与 `verify-desktop.ps1` 复核随包文件和许可内容。
