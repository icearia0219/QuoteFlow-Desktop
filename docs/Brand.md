# QuoteFlow 标志与应用图标

[项目首页](../README.md) · [素材核对](Assets.md) · [几何源文件](../desktop/icon.cjs) · [图标测试](../desktop/test/icon.cjs)

<img src="../web/public/logo.svg" width="96" height="96" alt="蓝色圆角方形上的白色 Q，右下角是一条浅蓝纸带">

## 造型来源

2026-12-22 在项目内重新绘制。白色圆角外框代表一张报价单，右下角的纸带构成 Q 的尾部。图形由三层圆角正方形和两条斜带组成，所有坐标都在 [生成器](../desktop/icon.cjs) 中。没有使用字形、图库、旧版图标描摹或外部图像文件。

| 部位 | 64 × 64 画布中的参数 |
| --- | --- |
| 底色 | `#1742be`，圆角半径 17 |
| 白色单据 | `#ffffff`，边长 40，左上角 (11, 11)，圆角半径 14 |
| 单据内框 | 底色，边长 24，左上角 (19, 19)，圆角半径 6 |
| 对角纸带 | 从 (26, 30) 向右下方延伸至 (58, 51)，`#9be1ff`。左边露出 4 单位宽的蓝色间隔 |

## 使用位置

- [网页 SVG](../web/public/logo.svg) 作为[浏览器图标](../web/index.html)，并由[登录页](../web/src/Account.tsx)、[侧栏](../web/src/main.tsx)、[桌面标题栏与关于窗口](../web/src/DesktopBar.tsx)复用。
- [桌面 ICO](../desktop/assets/quoteflow.ico) 供[窗口创建](../desktop/src/main.ts)和 [Windows 构建配置](../desktop/electron-builder.yml)使用。它包含 16、20、24、28、32、40、48、64、96、128、256 像素的 11 个透明 PNG 帧。

## 从源码重建

在仓库根目录使用 Node.js 24，无需安装依赖或启动浏览器。改图时修改 `desktop/icon.cjs` 里的几何参数，先运行第一条命令生成两个文件，再运行后两条检查一致性。只验收时跳过第一条。

```sh
node desktop/icon.cjs
node desktop/icon.cjs --check
node --test desktop/test/icon.cjs
```

生成器把同一组坐标分别输出为 SVG 和逐像素采样结果。每个像素取 8 × 8 个采样点，按覆盖率计算透明度。PNG 仅包含文件头、像素数据与结束块。校验时 SVG 统一换行后比较，ICO 按字节比较。图标测试还会拆解每帧，检查尺寸、CRC、透明角和三处色值。

本轮用 Windows 图像解码器逐帧读取了 11 个尺寸，并在浅色和深色背景下核对了两个输出。源文件变更不会更新已经生成的安装包、旧截图或历史标签，分发前请重新构建并复查对应材料。
