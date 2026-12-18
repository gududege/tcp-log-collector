# tcp-log-collector

**TCP Log Collector**：Windows 桌面日志采集程序。同时运行多个 TCP Server / Client，按连接选择协议插件解包解析，经中央队列批量写入可轮转的 SQLite 数据库，并通过 **mygo 原生自绘 UI**（非 WebView）完成连接管理、原始报文观察与 SQL 查询。

- 项目名：`tcp-log-collector`
- 仓库：<https://github.com/gududege/tcp-log-collector>
- 界面语言：English（默认）/ 中文（仅 UI 文案通过 i18n 本地化；CLI、日志、错误消息与代码注释统一英文）

当前已完成核心数据链路、连接管理、协议插件化与桌面 UI；压测、数据保留与跨文件查询见 [路线图](docs/roadmap.md)。

## 界面截图

![TCP Log Collector Dashboard](docs/screenshot.png)

## 功能概览

- **TCP 连接**：多 Server 实例 / 多 Client 实例，每连接独立协议；Client 指数退避重连，KeepAlive 30s，可配读空闲超时；运行中禁止修改，需先停止。
- **协议插件**：编译期注册、按连接选择；内置 `Protocol_CSV_ASCII`（长度前缀 + 逗号分隔，逐字节重同步，协议错误不关闭连接）；新增协议只需增加协议包与注册。
- **可靠写入**：所有连接共用一个中央队列（默认 10000，满即阻塞形成背压）；唯一 Writer 按协议分组、每批 500 条或 500ms 提交；失败最多 3 次后整组丢弃并产生待确认告警。
- **数据库轮转**：每个库文件是独立完整数据库；按 cron（默认每月 1 号 0:00）或主库 + WAL 大小轮转；启动自动打开最新文件并批量迁移历史库。
- **桌面 UI**：Dashboard、Connections、Log Viewer（原始 TCP 报文 + 连接事件）、SQL Explorer（dbx 风格只读查询）、Protocols、Variables、Settings；数据页（Dashboard/Log Viewer/SQL Explorer）内容随窗口铺满，表单与长文页保持 1280 DIP 内容上限；五个页面与 SQL Explorer 共用同一套扁平面卡/图标块/强调色胶囊与主按钮视觉语言；轻量原生动效（页面淡入、原位置面板切换淡入、标签与列表选中色过渡、SQL 弹层弹出、日志跟随滑行、Dashboard 计数滚动与速率迷你折线/队列占用条、Variables 值变化高亮）并遵循系统“减少动态效果”；UI 文案支持 English / 中文（默认 English；CLI、日志、错误消息与代码注释统一英文），主题色、明暗模式、字体/字号/字重/行高与密度均热切换；Settings 的 About 页显示版本与仓库链接，并可检查、下载并安装带签名的更新。
- **PLC 变量调试**：Variables 页通过 S7（gos7）与 OPC UA（gopcua）连接 PLC，读/写内部变量——地址实时校验、按秒轮询或手动读写、写入回读；OPC UA 支持地址空间浏览与类型识别（UDT 展开选成员）。独立于采集链路：永不自动连接、不经队列、不写库。
- **SQL 工作台**：Basic / Advanced 双模式与独立结果区（Basic 单结果，Advanced 多结果 tab 且 tab 条可横向滚动、双击重命名、逐个关闭）；字段多选与拖动排序（列顺序即 SELECT 顺序，拖动与选择即时重写 SELECT；Basic 弹窗编辑不回写条件栏）、WHERE 高级条件、ORDER BY 排序面板、多语句编辑与补全、分页、按 kind 分开保存/加载常用查询（Advanced 加载仅替换草稿）、CSV/XLSX/JSON/Markdown 导出、自动刷新、SQL 工作区恢复（`sql_session`）；结果表是 Excel 风格：`#` 全局行号列（宽度随本页最大行号位数自动）、表头显示主键图标与列类型、点列头选中整列（Shift 连续扩选）、拖动列即重排 SELECT、可冻结前若干列；列宽按整条表头（图标+列名+类型+菜单按钮）测量，默认宽度即最小宽度（不小于 80 DIP），标题永不被裁，拖列边界（表头竖线）即改宽度，全选表格后双击任一数据列分隔线按本页数据整表自适应；表头/单元格/行号右键菜单支持隐藏列、冻结、排序、按单元格值筛选，以及按格式复制/导出单元格、整行、整列、框选区域或整页（均带表头）；始终使用只读连接。
- **原始报文旁路**：每次 socket Read 与连接事件进入内存 Hub，可在 Log Viewer 查看；可选写入与库文件同规则轮转的 `logs_*.log`。

## 环境要求

- Go **1.27.3**（以 `go.mod` 为准）。
- **纯 Go、不使用 CGO**：SQLite 使用 `modernc.org/sqlite`，UI 使用 `github.com/egoist/mygo v0.11.1`（Direct3D 11 原生绘制，无需 WebView2），组件与主题使用 `github.com/oneo-me/onevra/source v0.2026.19`；PLC 变量调试使用 `github.com/robinson/gos7` 与 `github.com/gopcua/opcua v0.9.1`。
- 发布构建额外需要 GoReleaser v2 与 UPX；本机开发不需要，GitHub Actions 会自动安装。

## 构建与运行

```powershell
$env:CGO_ENABLED = "0"

# 本机快速调试（先生成 Windows 图标资源；版本号来自 main.go 的 version）
go run ./scripts/winres
go build -trimpath -ldflags "-H windowsgui" -o bin\tcp-log-collector.exe .
go build -o bin\simclient.exe .\cmd\simclient

# 启动桌面应用（默认监听 127.0.0.1:9000）
.\bin\tcp-log-collector.exe

# 无界面模式
.\bin\tcp-log-collector.exe -headless

# 模拟设备持续发送（10 条/秒，含异常字节/异常帧）
.\bin\simclient.exe -addr 127.0.0.1:9000 -rate 10 -chaos

# 发送固定条数后退出
.\bin\simclient.exe -count 100 -chaos
```

推荐使用 GoReleaser 统一生成图标资源、编译三平台二进制、UPX 压缩并打包发布产物：

```powershell
goreleaser build --snapshot --clean
```

应用版本固定写在 `main.go` 的 `version` 字段（当前 `0.0.7`），是本项目唯一的版本来源；手工 `go build`、GoReleaser 快照与 CI Release 构建都直接使用它。GitHub Actions 会用该值创建 `v<version>` 发布标签，标签只是发布标识，不会反向覆盖应用版本。修改版本只需改 `main.go`；GoReleaser 自身的快照版本只用于其构建元数据，不参与 About 显示。

`goreleaser build --snapshot` 的产物位于 `dist/`：`windows-amd64_windows_amd64_v1/tcp-log-collector.exe`、`linux-amd64_linux_amd64_v1/tcp-log-collector`、`darwin-arm64_darwin_arm64_v8.0/tcp-log-collector`。CI 发布时 `goreleaser release` 还会生成平台归档与校验和并上传到 GitHub Release。

### 自动发布（GitHub Actions）

推送到 `main` 后，[`.github/workflows/release.yml`](.github/workflows/release.yml) 会读取 `main.go` 的 `version`：

- 若 GitHub Releases 中已存在 `v<version>`，工作流直接结束；
- 否则创建 `v<version>` 标签，运行 `goreleaser release --clean`，构建三平台产物并发布 Release。

发布产物：Windows `.zip`、Linux / macOS `.tar.gz`、`checksums.txt`，以及应用内更新使用的 `tcp-log-collector-update-<version>-<os>-<arch>.tar.gz` 与 `update-<os>-<arch>.json`。发布新版本只需修改 `main.go` 的 `version` 并推送。工作流使用最新主版本的官方 Action（Node 24 运行时），并安装最新 Node.js。

### 应用内更新（签名）

Settings → About 的「更新」区可检查 GitHub Releases，并下载安装带签名的更新：

- 使用 mygo 内建的 `mygo.Updater`：下载归档 → 校验 Ed25519 签名（对归档 SHA-256）→ 在程序目录旁暂存并替换文件 → 可选立即重启。`data/` 等非安装文件会保留；程序目录不可写时该构建不可自更新。
- `scripts/updatepack` 在 CI 中根据 GoReleaser 产出的二进制生成签名归档与 `update-<os>-<arch>.json` 清单；它不改变 `main.go` 的版本来源，也不替换 GoReleaser/UPX。
- 更新通道（`update_channel`）：About 中可选 **Stable**（默认）或 **Test**。Stable 跳过 GitHub 标记为 prerelease 的 Release，以及版本号（tag）含 `alpha` / `beta` / `nightly` 的 Release；Test 接受所有非 draft 的 Release。检查时先按 `published_at`（缺失时用 `created_at`）取筛选后最新的、带本平台 manifest 的 Release，再用其签名 manifest 的版本与当前版本比较。
- **启动时自动检查一次**：网络等失败静默忽略；当前通道发现新版本时弹窗询问是否更新，确认后跳到 Settings → About 并开始下载安装，取消则保留在 About 中稍后处理。About 的「检查更新」仍可手动再查。
- 仅支持 Windows / Linux 的可写便携目录；macOS 产物是纯二进制（不是 `.app` bundle），About 会提示从仓库手动下载。
- 首次带更新能力的版本发布后，旧版本用户需要手动更新一次；之后的版本可在应用内升级。

一次性密钥配置（发布前必须完成）：

1. 生成密钥：`go run github.com/egoist/mygo/cmd/mygo@v0.11.1 keygen`；私钥 `mygo-update.key`、公钥 `mygo-update.pub`。
2. 在 GitHub 仓库的 Actions secrets 中添加 `MYGO_UPDATER_PRIVATE_KEY`（私钥内容）与 `MYGO_UPDATE_PUBLIC_KEY`（公钥内容）。
3. **备份私钥**。已安装客户端只接受该私钥签名的更新；私钥丢失后无法再自动更新，只能手动分发新版本。

GoReleaser 构建通过 `-X` 链接 feed、公钥与 production 标记（见 `.goreleaser.yaml`）；`MYGO_UPDATE_PUBLIC_KEY` 未设置时（本地快照构建）会跳过公钥注入，更新保持禁用；普通 `go build` 不带这些值，因此开发构建在 About 中显示“不可自更新”。

### 命令行参数

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-listen` | `127.0.0.1:9000` | 首次启动生成默认 Server 连接时的监听地址 |
| `-conn-id` | `server-1` | 首次启动默认连接 ID |
| `-no-lock` | `false` | 跳过单实例锁（仅调试） |
| `-console` | `true` | 同时输出日志到控制台 |
| `-headless` | `false` | 不启动 UI，仅运行采集器 |

关闭窗口（UI）或按 `Ctrl+C`（headless）会优雅关闭：停止接入 → 断开连接 → 等待 Receiver → 关闭队列 → Writer 排空并提交最后一批 → checkpoint → 关闭 SQLite。

## 数据目录

所有文件固定位于**可执行文件所在目录下的 `data`**，不提供修改入口：

| 路径 | 说明 |
|---|---|
| `<程序目录>\data\config.json` | 唯一配置文件：设置 + 连接 + 常用查询 + PLC 变量 + SQL 工作区 |
| `<程序目录>\data\app-logs\app_YYYYMMDD.log` | 应用日志，按天轮转，默认保留 14 天 |
| `<程序目录>\data\logs\logs_YYYYMMDD_HHMMSS.db` | SQLite 库文件 |
| `<程序目录>\data\logs\logs_YYYYMMDD_HHMMSS.log` | Log Viewer「Write to log」原始报文日志 |
| `<程序目录>\data\.lock` | 单实例锁 |
| `<程序目录>\data\.datafmt-7` | 历史库格式迁移标记 |

安装到 `Program Files` 等不可写位置时请改用便携部署。旧版本 `%AppData%\tcp-log-collector` 下的数据不会被读取或删除，需要时请手工搬运。

应用内更新还会在程序目录（不在 `data` 下）写入 `<程序目录>\.mygo-files`（当前版本安装的文件清单），并在更新期间使用临时目录 `.mygo-update-*`。`data\` 不会被更新替换；程序目录必须可写，否则 About 会显示该构建不可自更新。

## 配置

`data\config.json` 同时保存设置、外观/显示偏好、连接列表、常用查询、PLC 变量配置与 SQL Explorer 当前工作区（Basic 条件、Advanced 草稿与当前模式，不保存查询结果或结果 tabs），任何界面修改都会原子写回。主要默认值：

| 键 | 默认值 | 说明 |
|---|---|---|
| `queue_size` | 10000 | 中央队列容量 |
| `batch_size` / `batch_interval_ms` | 500 / 500 | 批量大小与间隔 |
| `rotation.cron` | `0 0 1 * *` | 轮转 cron（本地时区，5 段） |
| `rotation.max_size_mb` | 0 | 按大小轮转，0 为关闭 |
| `log.level` / `log.keep_days` | `info` / 14 | 应用日志级别与保留天数 |
| `wal_autocheckpoint` | 500 | WAL 自动 checkpoint 页数 |
| `sql_explorer.timeout_seconds` / `max_rows` | 30 / 10000 | SQL 超时与最大返回行数 |
| `sql_session` | 未保存时省略 | SQL 工作区：`mode`、`basic`（文件/表/字段/WHERE/ORDER BY/LIMIT）与 `advance.draft`，不含结果、分页或 tabs |
| `log_viewer.max_rows` | 500 | Log Viewer 列表与内存保留行数（50–5000） |
| `language` | `en` | 界面语言（内置 `en` / `zh`；已保存的值优先） |
| `update_channel` | `stable` | 更新通道：`stable`（跳过 alpha/beta/nightly 与 prerelease）/ `test`（全部包含） |

界面语言默认英文；已有 `config.json` 中显式保存的 `language` 会保留，可在 Settings 中切换。连接配置位于 `connections.items[]`，`source` 格式为 `connection_name@remote_ip:remote_port`；PLC 变量配置位于 `variables` 段（tabs → connections → variables，含 S7/OPC UA 连接参数与密码），详见 [需求说明 §4.12](docs/requirements.md#412-variablesplc-变量调试)。完整字段、约束与配置说明见 [需求说明](docs/requirements.md#48-配置与数据目录)。

## 测试

```powershell
$env:CGO_ENABLED = "0"
go test -p 1 ./...
go vet ./...
```

本项目不使用 cgo，因此不采用 `go test -race`；并发正确性由队列/Writer/轮转/TCP 单元测试与 `tests/` 端到端测试覆盖。

## 可靠性边界（必读）

1. **断电**：`synchronous=NORMAL` 可能丢失最近几次已提交事务，数据库文件本身不会损坏。
2. **进程崩溃**：内存队列中尚未写入的数据会丢失，最多一个队列容量（默认 10000 条）。
3. **背压**：队列满时 Receiver 阻塞，TCP 接收窗口收缩，压力会传导到设备端；设备侧需具备缓冲/重发能力。
4. **明确允许的数据丢弃**只有三种：解析失败帧、重同步丢弃的字节/伪帧、写库连续 3 次失败后的整组丢弃；三者都有日志与计数。
5. **原始报文溢出**：Log Viewer 的 pending 缓存超过 8192 条时丢弃新记录（不影响入库链路），恢复后汇总告警。

## 文档

| 文档 | 内容 |
|---|---|
| [需求说明](docs/requirements.md) | 功能/非功能需求、默认值、实现状态、测试与验收口径 |
| [架构说明](docs/architecture.md) | 包结构、数据流、并发模型、存储与迁移、扩展点 |
| [路线图](docs/roadmap.md) | 阶段状态、Phase 5 计划、后续候选 |
| [Protocol_CSV_ASCII](docs/protocols/csv_ascii.md) | 帧格式、解包/重同步、字段规则、表结构与迁移 |
| [工程指南](docs/agent.md) | 构建/测试命令、不可破坏的约束、常见修改食谱 |

## 目录结构（简）

```text
main.go                 入口（UI / -headless）
.github/workflows/      GitHub Actions 自动发布
cmd/simclient/          模拟设备端
internal/app/           组装、生命周期、配置写入口、单实例锁
internal/tcp/           Server/Client/Manager/Receiver
internal/plugin/        协议接口、注册表、帧基础设施
internal/protocols/     Protocol_CSV_ASCII、协议注册与文档
internal/pipeline/      中央队列、批量 Writer、告警
internal/plc/           Variables 页 PLC 后端（S7/OPC UA 连接、轮询、读写、浏览）
internal/storage/       SQLite、PRAGMA、轮转、cron、迁移
internal/rawlog/        原始报文 Hub 与 logs_*.log
internal/ui/            mygo UI：七个页面、Controller/Backend、SQL 组件
internal/config/        config.json、连接、常用查询、PLC 变量、目录布局
internal/i18n/          语言包与校验
tests/                  跨包端到端测试
docs/                   详细文档（见上表）
```
