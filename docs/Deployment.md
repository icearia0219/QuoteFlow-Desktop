# QuoteFlow 本机部署与回滚

[项目首页](../README.md) · [Windows 桌面端](Desktop.md) · [渠道配置](Channels.md) · [验收清单](Acceptance.html)

本指南面向单机运行。请先用虚构数据验收，再创建独立的业务工作区。网页、Electron 和 Docker 各自持有账号、业务和运行记录，数据不会自动同步。

| 入口 | 数据位置 | 使用场景 |
| --- | --- | --- |
| Windows 桌面应用 | `%APPDATA%\QuoteFlow\workspace` | 普通安装版与免安装版默认共用本机目录 |
| 独立桌面验收版 | `%LOCALAPPDATA%\QuoteFlow-Acceptance\<版本>` | 按版本隔离，用专门的启动脚本打开 |
| Windows 网页服务 | 启动目录下的 `data` | 演示与正式入口使用不同文件 |
| Docker Compose | 当前 Compose 项目的 `pgdata` 卷 | 在本机使用 PostgreSQL，独立于 Windows 文件存储 |

## 从干净源码构建

用已获授权的 Git 账号检出仓库的目标标签或提交。记录 `git rev-parse HEAD`，升级前保留同版本的程序、源码和数据备份。以下命令从仓库根目录执行。

Windows x64 构建需要 PowerShell 7、[go.mod](../go.mod) 指定的 Go 1.25.0 或更高版本、Node.js 24 与 npm。首次下载依赖、Electron 和打包工具需要网络。浏览器验收需要本机 Chrome。使用没有模型和渠道凭证的新终端，无须复制其他电脑的 `.env`、数据或依赖目录。

### 选项一 · Windows 桌面版

```powershell
.\build-desktop.ps1
.\verify-desktop.ps1
.\prepare-acceptance.ps1
```

1. [桌面构建](../build-desktop.ps1)生成 `release/QuoteFlow-Desktop-<版本>-x64.zip`、未签名的 `QuoteFlow-Setup-<版本>-x64.exe` 和各自的 SHA-256。参数 `-SkipInstaller` 可跳过安装程序。校验摘要只能核对内容是否一致。
2. [验证脚本](../verify-desktop.ps1)在临时目录解压并测试应用。最后一步可选，在新的 `release/验收-<版本>` 目录中生成独立入口。打开 `Acceptance.html`，双击 `启动验收版.cmd`，选择「进入演示工作区」。遇到同名目录时保留旧验收数据，换一个干净的构建目录。
3. 常规使用可完整解压 ZIP，运行其中的 `QuoteFlow.exe`。注册个人账号即可得到独立的空白工作区。需要多人分工时才创建团队。关闭窗口后，配套的本机服务也会停止。重新启动需登录。

### 选项二 · Windows 网页版

```powershell
.\build.ps1
.\package-windows.ps1
.\verify-package.ps1
```

[网页构建](../build.ps1)在根目录生成 Go 服务 `QuoteFlow.exe` 与 `web/dist`。后两步用于制作和验证 `release/QuoteFlow-Windows-x64.zip`，日常开发可跳过。双击根目录或完整解压后的对应脚本，运行期间保留服务窗口。

| 启动脚本 | 本机地址 | 首次初始化 |
| --- | --- | --- |
| `启动演示版.cmd` | [127.0.0.1:8787](http://127.0.0.1:8787/) | `data/workspace.json`，带示例 |
| `启动空白工作区.cmd` | [127.0.0.1:8788](http://127.0.0.1:8788/) | `data/business.json`，仅首个注册账号选择创建团队时可认领旧版初始空间 |

个人账号自行确认，不能邀请成员。团队管理员可邀请另一名审核员验证制单人与审核人分离。演示账号可自行确认。切勿让多个进程同时写同一份 JSON。重建前先关闭正在占用根目录可执行文件的网页服务。

### 选项三 · 本机 Docker 与 PostgreSQL

需要 Docker 的 Linux 容器模式和 Compose v2。使用[现有配置](../compose.yaml)时，应用只映射本机回环端口，数据库没有主机端口。首次构建会拉取基础镜像和依赖。若需要同时保留演示与正式团队，使用两个项目名、两个环境文件和两个端口。

从 [.env.example](../.env.example) 复制出 `.env.demo` 与 `.env.business`，不要覆盖已有文件。各自填写独立的随机长密码 `QUOTEFLOW_DB_PASSWORD`。首次试用将模型配置留空。确认终端中没有同名环境变量覆盖文件值。不要把配置文件或解析后的 Compose 配置发给他人。

| 文件 | 项目名 | `QUOTEFLOW_PORT` | `QUOTEFLOW_EMPTY` |
| --- | --- | --- | --- |
| `.env.demo` | `qf-demo` | `8877` | `0` |
| `.env.business` | `qf-business` | `8878` | `1` |

按需选择一组启动。首次打开业务入口后由指定管理员注册。

```powershell
docker compose --env-file .env.demo -p qf-demo up -d --build
docker compose --env-file .env.demo -p qf-demo ps
Invoke-RestMethod http://127.0.0.1:8877/api/health

docker compose --env-file .env.business -p qf-business up -d --build
docker compose --env-file .env.business -p qf-business ps
Invoke-RestMethod http://127.0.0.1:8878/api/health
```

等待 `db` 和 `app` 健康后再访问。核对 `ready` 和版本，登录后检查工作区。`QUOTEFLOW_EMPTY` 仅在新数据初始化时生效，修改它不会清空现有卷。数据库初始密码同理。日常停止可执行 `docker compose --env-file .env.demo -p qf-demo down`，业务环境换成对应文件和项目名。不要加 `-v`，以免删除卷。

## 网络和客户聊天

- 在「消息中心 → 网页会话」邀请客户。网页版生成 `/chat#<token>` 链接，可在**同一台机器**的隐私窗口打开客户页。链接持有人能访问该会话，请勿公开或放进截图。结束会话后链接失效。桌面端使用窗口内的「模拟客户」。
- 这些步骤没有部署公网聊天站点。请勿把工作台、`/api`、会话入口、数据库或桌面端临时服务通过端口转发、隧道或代理开放给互联网。其他设备访问自己的 `127.0.0.1` 无法连到这台主机。
- 邮箱、微信客服的授权与可用入口见[渠道配置](Channels.md)。上述构建和测试无须真实渠道账号。不要将密钥放在前端、源码、构建上下文或提交记录里，避免共享包含客户原文的业务文件。

## 备份与回滚

**文件存储**　关闭应用或网页服务后，完整备份对应数据目录。保留账号文件、团队目录、询价和 Trace，桌面日志可另存 `%APPDATA%\QuoteFlow\logs`。恢复时先保留当前副本，再将旧程序和同一次备份放回对应位置。网页版的可执行文件与前端资源要一起回退。未保存的编辑和未完成请求无法依靠备份恢复。

**PostgreSQL**　升级前暂停业务写入。以下示例使用 PowerShell，把归档保存在仓库外，避免二进制经过控制台重定向。每一步确认成功再继续。

```powershell
$backup = Join-Path $HOME ("quoteflow-" + (Get-Date -Format yyyyMMdd-HHmmss) + ".dump")
docker compose --env-file .env.business -p qf-business stop app
docker compose --env-file .env.business -p qf-business exec -T db pg_dump -U quoteflow -d quoteflow -Fc -f /tmp/qf.dump
docker compose --env-file .env.business -p qf-business exec -T db pg_restore --list /tmp/qf.dump
docker compose --env-file .env.business -p qf-business cp db:/tmp/qf.dump "$backup"
Get-FileHash -LiteralPath $backup -Algorithm SHA256
```

只做备份时用同一项目的 `start app` 恢复服务。演练还原时，从配套源码创建新的 `.env.restore`，指定不同端口和独立数据库密码。使用从未创建过的项目名，先只启动数据库，确认健康后再导入。`$backup` 应指向已核对的归档。

```powershell
docker compose --env-file .env.restore -p qf-restore up -d db
docker compose --env-file .env.restore -p qf-restore ps
docker compose --env-file .env.restore -p qf-restore cp "$backup" db:/tmp/restore.dump
docker compose --env-file .env.restore -p qf-restore exec -T db pg_restore --exit-on-error --no-owner --no-privileges -U quoteflow -d quoteflow /tmp/restore.dump
docker compose --env-file .env.restore -p qf-restore up -d --build app
```

在新实例核对账号、报价版本、库存、收款和运行记录，确认前保留原卷与备份。若中断发生在收款、发货或对客发送期间，先核对外部记录，避免重复操作。

## 本机负载复测

在源码目录完成 Windows 网页构建后运行以下命令。工具仅启动新建的临时本机进程，使用虚构数据和本机规则，结束后删除自己的临时目录。桌面构建完成后也可运行第二条命令，指定同一份 Go 运行时。

```powershell
go run ./cmd/qfbench -n 20
go run ./cmd/qfbench -root desktop/runtime -exe quoteflow-runtime.exe -n 20
```

对并发 1 和 4 各准备一份新演示数据，每个操作分别完成 20 个计时请求。询价另有一次不计时预热。状态读取会检查响应，询价会核对 100 个小号白色礼品盒合计 520 元并保存轨迹 ID。每组完成后重启服务，验证已记录的询价轨迹。P95 取包含失败样本的最近秩百分位数，计时含本机 HTTP 往返、反序列化和断言，启动及复核轨迹的时间另计。

| v0.17.0 本机一次测量 | 并发 | 请求数 | 每秒请求 | P50 毫秒 | P95 毫秒 | 错误 |
| --- | --- | --- | --- | --- | --- | --- |
| 读取状态 | 1 | 20 | 1645.66 | 0.55 | 0.87 | 0 |
| 本地核价 | 1 | 20 | 46.54 | 21.66 | 25.55 | 0 |
| 读取状态 | 4 | 20 | 3027.00 | 1.09 | 2.23 | 0 |
| 本地核价 | 4 | 20 | 46.05 | 77.60 | 128.90 | 0 |

并发提高时，单机文件模式下的核价吞吐接近不变，延迟上升。数据量很小，后台构建和磁盘负载也会影响结果。这个样本没有测试多机部署、真实邮箱、模型延迟或持续高负载。

## 排障和发布边界

| 现象 | 核对方式 |
| --- | --- |
| 网页打不开 | 核对服务窗口、端口和 `/api/health`。换 Compose 主机端口时保留回环绑定 |
| 工作区看起来像新建 | 核对桌面或网页入口、数据目录、Compose 项目名、登录团队 |
| 数据库连接失败 | 核对项目对应的环境文件与初始密码，检查 `db` 健康状态，不要删除已有卷 |
| 安装包验证失败 | 对照同版本摘要，确认完整解压、已安装 Chrome，源码与构建产物版本一致 |

[检查工作流](../.github/workflows/ci.yml)在向 main 提交 PR 时运行，也可手动触发。它以只读仓库权限检查源码目录和版本，执行 Go 测试与静态检查、网页 TypeScript 检查与构建、桌面 TypeScript 编译与策略测试，不上传产物。实际 Windows 启动、安装卸载、外部账号联调、Docker 还原演练和可选 PostgreSQL 实例测试需要单独验证。

当前流程不改变仓库可见性，不创建公开版本，不部署外网服务。自有代码采用 [MIT](../LICENSE)。公开前仍需核对[素材来源、第三方声明](Assets.md)及拟公开的历史记录。
