# tcp-log-collector 工程指南（agent.md）

> 项目名：`tcp-log-collector`（显示名 **TCP Log Collector**），仓库 <https://github.com/gududege/tcp-log-collector>。
> 面向在本仓库工作的开发者与 AI 代理。目标是让你在不破坏既有约束的前提下快速定位、修改、验证代码。
> 先读：[requirements.md](requirements.md)（做什么）→ [architecture.md](architecture.md)（怎么组织）→ [protocols/csv_ascii.md](protocols/csv_ascii.md)（协议细节）。

## 1. 仓库速览

- 单模块 Go 项目：`module tcp-log-collector`，Go 1.27.3；二进制名与仓库名均为 `tcp-log-collector`。
- 纯 Go，`CGO_ENABLED=0`；SQLite 使用 `modernc.org/sqlite`。
- UI：mygo 原生自绘 + Onevra 侧边栏外壳，无 WebView。
- 运行时只有一条写库链路：`Receiver → 中央队列 → 唯一 Writer → SQLite`。
- Variables 页提供独立的 PLC 变量调试链路（S7/OPC UA，`internal/plc`）：永不自动连接、不经中央队列、不写库；连接错误后轮询停止，需显式重连。
- 数据目录固定为可执行文件旁的 `data/`，不提供配置入口。
- 只有 UI 文案通过 i18n 提供中文/英文（默认英文）；CLI、日志、错误消息、代码注释与脚本输出统一英文。

```text
main.go                 入口（UI / -headless）
.github/workflows/      GitHub Actions 自动发布
cmd/simclient/          模拟设备端
internal/app/           组装、生命周期、配置写入口、单实例锁
internal/tcp/           Server/Client/Manager/Receiver
internal/plugin/        协议接口、注册表、帧基础设施、文本转义
internal/protocols/     protocol_a（内置协议）、all（注册）、docs（协议页 Markdown）
internal/pipeline/      中央队列、批量 Writer、告警
internal/storage/       SQLite、PRAGMA、轮转、cron、迁移
internal/rawlog/        原始报文 Hub、格式化、logs_*.log
internal/plc/           Variables 页 PLC 后端（S7/OPC UA、地址解析、轮询、浏览）
internal/ui/            UI 外壳、七个页面、Controller/Backend、SQL 组件、更新页
internal/updatefeed/    Stable/Test 通道筛选 GitHub Release、提供签名 manifest 源
internal/config/        config.json、连接、常用查询、PLC 变量、更新通道、目录布局
internal/i18n/          语言包注册表与校验
tests/                  跨包端到端测试
docs/                   需求/架构/路线图/协议/本指南
scripts/                Windows 图标资源生成与校验、更新归档/清单签名（updatepack）
```

## 2. 构建、运行、测试

### 2.1 环境

- Go 1.27.3（`go.mod`）。
- 无需 C 编译器；不要启用 CGO。
- Windows 桌面运行需要可用的 Direct3D 11；UI 不依赖 WebView2。
- GoReleaser 构建额外需要 `goreleaser v2` 与 `upx`。

### 2.2 本机调试（Windows PowerShell）

```powershell
$env:CGO_ENABLED = "0"

# 生成 Windows 图标资源（内容未变时跳过重写）
go run ./scripts/winres

# 构建（GUI 子系统，双击不弹控制台）
go build -trimpath -ldflags "-H windowsgui" -o bin\tcp-log-collector.exe .

# 需要看控制台日志时去掉 -H windowsgui
go build -o bin\tcp-log-collector.exe .

# 模拟设备
go build -o bin\simclient.exe .\cmd\simclient
.\bin\tcp-log-collector.exe
.\bin\simclient.exe -addr 127.0.0.1:9000 -rate 10 -chaos
.\bin\simclient.exe -count 100 -chaos
```

### 2.3 构建与发布

本地快照构建：

```powershell
goreleaser build --snapshot --clean
```

需要在本机验证归档与校验和时运行（不会发布）：

```powershell
goreleaser release --snapshot --clean
```

应用版本只由 `main.go` 的 `version` 决定（当前 `0.0.7`）；GoReleaser 与手工 `go build` 都不覆盖它。GoReleaser 的快照版本只用于其自身构建元数据，不显示在 Settings → About；CI 发布时由工作流从该版本创建 `v<version>` 标签，标签不是版本来源。修改版本只改 `main.go`。

CI 发布由 `.github/workflows/release.yml` 完成：推送到 `main` 后读取 `main.go` 的 `version`；若 GitHub Releases 已有 `v<version>` 则跳过，否则创建标签并运行 `goreleaser release --clean`，上传三平台归档与 `checksums.txt`。工作流使用最新主版本的官方 Action（Node 24 运行时），并安装最新 Node.js。

应用内更新使用 mygo 内建的 `mygo.Updater`。GoReleaser 的 build `ldflags` 通过 `-X github.com/egoist/mygo.production=1`、`packageUpdateFeed`、`packageUpdateKey` 注入生产标记、默认平台清单地址与公钥；清单与签名归档由 `go run ./scripts/updatepack` 从 `dist/` 二进制生成，再由工作流 `gh release upload` 上传。所需 GitHub Actions secrets：`MYGO_UPDATE_PUBLIC_KEY`（公钥，链接进二进制）与 `MYGO_UPDATER_PRIVATE_KEY`（私钥，仅 CI 使用）。用 `go run github.com/egoist/mygo/cmd/mygo@v0.11.1 keygen` 生成，私钥必须备份；丢失后已安装客户端无法自动更新。不要改 `-X main.version`。

`internal/updatefeed` 负责选择要提供的 Release：读取 GitHub Releases API，按 `config.json → update_channel`（`stable` 默认/`test`，旧值 `beta` 归一化为 `test`）过滤，Stable 跳过 prerelease 与版本号含 `alpha`/`beta`/`nightly` 的 Release，Test 接受所有非 draft；只保留带本平台 `update-<os>-<arch>.json` 资产的 Release，按 `published_at`（缺失用 `created_at`）取最新，再通过 `mygo.Updater.SetSource` 把该 Release 的签名 manifest 交给 mygo 校验与安装。默认 feed 只用于满足 `Enabled()` 的构建期配置。

窗口显示后 `main.go` 调用一次 `uiApp.AutoCheckForUpdates()`：失败静默；发现新版本时在任意页面弹窗询问，确认后跳到 Settings → About 并开始安装。About 页的「检查更新」可手动再查，失败会显示错误。不要在这里加后台每日轮询。

本地快照产物在 `dist/`：

| 目标 | 目录 | 文件 |
|---|---|---|
| windows/amd64 | `dist/windows-amd64_windows_amd64_v1/` | `tcp-log-collector.exe` |
| linux/amd64 | `dist/linux-amd64_linux_amd64_v1/` | `tcp-log-collector` |
| darwin/arm64 | `dist/darwin-arm64_darwin_arm64_v8.0/` | `tcp-log-collector` |

### 2.4 测试

```powershell
$env:CGO_ENABLED = "0"
go test -p 1 ./...     # 推荐；与 goreleaser before hook 一致
go vet ./...
```

- **不要使用 `go test -race`**：本项目无 cgo，而 race 模式要求 cgo/gcc。
- 单包调试：`go test ./internal/protocols/protocol_a -run 'TestRead|TestParse' -v`。
- 集成测试在 `tests/`，会启动真实 `app.App` 与临时 TCP 端口，耗时较长但可单独运行：
  `go test ./tests -run 'TestEndToEndProtocolA|TestPhase23MultiServerAndClient' -v`。
- 修改 UI 时至少运行 `go test ./internal/ui`；修改协议/存储时运行对应包与 `tests`。

### 2.5 无界面运行

```powershell
.\bin\tcp-log-collector.exe -headless
```

适合服务器/调试；`Ctrl+C` 触发与 UI 关闭相同的优雅关闭流程。

## 3. 不可破坏的约束

修改代码前先确认不会违反以下不变量：

1. **纯 Go / 无 cgo**。不要引入需要 C 编译器的依赖；SQLite 驱动固定 `modernc.org/sqlite`。
2. **唯一 Writer**。所有数据库写入（建表、迁移、批量写、轮转、checkpoint）只能发生在 Writer goroutine 或启动期独占迁移阶段；UI/Receiver 不得直接写库。
3. **中央队列不丢弃**。队列满时阻塞形成背压；`PushBlocking` 只用于关闭阶段。不要在队列层加“满了就丢”的逻辑。
4. **协议错误不关闭连接**。Framer/Parser 失败只能重同步或丢单帧；只有 I/O 错误、EOF、空闲超时、用户停止、应用关闭才能断开。
5. **允许的丢弃只有三类**：解析失败帧、重同步丢弃字节、写库连续 3 次失败后的整组丢弃。三者都必须有日志与计数；新增丢弃路径必须先设计可观测性。
6. **UI 线程不做阻塞工作**。SQL、文件对话框、导出、连接启停、保存查询都在后台 goroutine；结果经 `a.runUI` / `window.Update` 回到 UI 线程，并在 `a.stopped` 后丢弃。
7. **配置只走 `App.applyConfig` / `UpdateConfig`**。不要直接 `config.Save` 覆盖整个文件，否则会回滚其他入口刚保存的设置。
8. **`config.json` 是单一文档**。设置、连接、常用查询共用它；新增字段必须考虑默认值、规范化、版本迁移与原子写回。
9. **schema 迁移必须幂等**。打开旧库可能重复执行迁移；迁移函数不能依赖“只执行一次”。
10. **数据目录固定 `<exe>/data`**。不要新增可配置根目录或系统 AppData 回退。
11. **i18n 键必须成对存在**。默认 UI 语言为 `en`；新增 UI 文案同时加入 `internal/i18n/locales/en.json` 与 `zh.json`，并保持 `fmt` 占位符一致；UI 不硬编码中文/英文。
12. **状态栏/页面文案使用 `a.t(key)`**。不要直接拼接翻译后的字符串作为配置值；配置只存稳定枚举/原始值。
13. **非 UI 文本统一英文**。CLI help、日志、错误消息、panic、测试失败消息、代码注释与脚本输出都写英文；不要把这些内容送进 i18n。
14. **版本号只从 `main.go` 的 `version` 来**。About 页通过 `ui.Options.Version` 读取；不要在任何构建配置里用 linker `-X` 覆盖它，也不要在 UI 配置或 `config.json` 中另存版本。发布标签 `v<version>` 由 GitHub Actions 从该值派生，不是版本来源。
15. **PLC 连接永不自动建立**。连接只由 Variables 页的连接按钮触发（`ConnectPLC`）；重启后全部处于未连接状态。PLC 连接进入 error 态后轮询器立即取消，恢复靠显式重连——不要给它加自动重连/退避。
16. **gos7 Multi 读写必须检查 `item.Error`**。`AGReadMulti`/`AGWriteMulti` 对被 PLC 拒绝的单个 item 只写 `item.Error`，返回 err 为 nil；忽略它会把 PLC 拒绝当成静默 FALSE 读或静默写成功。
17. **UI build 期间不得收缩正在遍历的 slice**。mygo 是 immediate-mode UI：删行/删连接/删 tab 等结构变更必须延迟到帧构建结束后应用（参考 `variables.go` 的 `pendingDel` / `purgeConnScratch` 模式），否则 `for range` 遍历会索引越界崩溃。
18. **UI 动效只用 paint-time 机制**。时长与预设集中在 `internal/ui/motion.go`；只使用 `ElementTransition`、`ContentTransition`、`ListState.FollowAnimation`、`Draw`+`Painter.AnimationFrame`，不要用 `Loop`/`OnFrame`/常驻 ticker 逐帧重建 view；单个动画 ≤400ms 且必然停止；手写绘制必须检查 `c.Preferences().ReduceMotion`。页面切换保持纯淡入淡出，不做位移动画（Enter 位姿会让点击目标在最初几帧偏离布局）。

## 4. 代码约定

- 注释用英文，解释“为什么”而非“是什么”；与周围代码保持同样密度。
- 包内文件按职责平铺（如 `internal/ui/sqlexport.go`），不建无必要的子目录。
- 错误信息用英文描述具体失败项；对外错误用 `%w` 包装。
- 用户可见文案只能出现在 `internal/i18n/locales/*.json` 与内嵌协议文档中；Go 代码里通过 `a.t(key)` 取用。
- 私有实现优先；只有跨包契约导出。
- 时间格式：
  - `receive_time`：UTC `2006-01-02T15:04:05.000`（无 `Z`，点号毫秒）；
  - Log Viewer / `logs_*.log`：本地时间同布局；
  - 文件名：`logs_YYYYMMDD_HHMMSS.db/.log`。
- SQL 标识符：内部常量可直接拼接；来自用户/配置的表名/列名必须校验（`[a-z][a-z0-9_]*`）或 `quoteIdent`。
- 日志：使用注入的 `*slog.Logger`；错误/警告必须带上下文（`conn_id`、`file`、`protocol` 等）；重复错误用 `logging.RateLimiter`。
- 测试：表驱动优先；使用 `t.TempDir()`；不要依赖固定端口（用 `127.0.0.1:0`）。

## 5. 常见修改食谱

### 5.1 新增协议

1. 新建 `internal/protocols/<name>/`：
   - `model.go`：协议名、表名（匹配 `[a-z][a-z0-9_]*`）、常量、`Record`；
   - `framer.go`：实现 `plugin.Framer`，可组合 `plugin.NewFraming`；
   - `parser.go`：实现字段解析与文本转义；
   - `schema.go`：`InitSchema` + `schema_meta` 版本；
   - `writer.go`：`WriteBatch`；
   - `plugin.go`：实现 `plugin.ProtocolPlugin`，可选 `Hexer` / `FrameFlusher`；
   - `init()` 中 `plugin.Default.MustRegister(New())`。
2. 在 `internal/protocols/all/all.go` 增加空白导入。
3. 在 `internal/protocols/docs/` 增加 `<name>.zh.md` / `<name>.en.md`，并在 `docs.go` 的 `files` 表登记。
4. 增加单元测试：帧边界、粘包/拆包、垃圾重同步、字段边界、schema/写入。
5. 更新 `docs/protocols/`、`docs/requirements.md` 的协议列表。
6. 验证：`go test ./internal/protocols/... ./internal/plugin/... ./tests`。

### 5.2 新增配置项

1. `internal/config/config.go`：
   - 在 `App` 增加 JSON 字段；
   - 在 `Default()` 给默认值；
   - 在 `Normalize()` 校验/回退；
   - 如结构变化，递增 `ConfigVersion` 并实现旧版本补齐（参考 `applyUIv2Defaults`）。
2. `internal/ui/controller.go` 的 `Settings` 增加字段；`Backend.Settings()` 映射配置；`Backend.SaveSettings()` 持久化。
3. `internal/ui/settings.go` 增加控件与保存逻辑；区分“即时生效”与“重启生效”。
4. 如需要运行时生效，在 `app.App` 增加对应方法并接入 `Backend`。
5. 更新 `docs/requirements.md` 的默认值表与 README 的配置说明。
6. 验证：`go test ./internal/config ./internal/ui`。

### 5.3 新增界面文案 / 语言

1. 在 `internal/ui/i18n.go` 增加 key 常量（`Label_` / `Msg_` / `Fmt_` / `Hint_` / `Suffix_` 前缀）。
2. 在 `internal/i18n/locales/en.json` 与 `zh.json` 的 `texts` 中同时增加译文；`fmt` 占位符必须一致。
3. 调用处用 `a.t(常量)`。
4. 新增语言：复制 `en.json` 为 `<code>.json`，改 `code` / `label` 并翻译 `texts`；无需改 Go 代码。
5. 验证：`go test ./internal/i18n ./internal/ui`。

### 5.4 修改数据库 schema

1. 修改协议 `schema.go` 的建表/索引，递增 `SchemaVersion`。
2. 在 `migrate()` 中按 `from` 版本增加幂等迁移；旧列/旧表用 `ColumnExists` / `TableExists` / `RenameColumnIfExists` / `AddColumnIfExists` / `DropTableIfExists` 判断。
3. 如迁移需要改写**既有库文件**（而不只是新建库），递增 `storage.DataFormatVersion`，更新标记文件名（当前 `.datafmt-7`）。
4. 增加迁移测试（参考 `internal/protocols/protocol_a/migration_test.go`）。
5. 更新 `docs/protocols/csv_ascii.md` 的 Schema 版本与迁移表。
6. 验证：`go test ./internal/protocols/... ./internal/storage ./tests`。

### 5.5 新增 UI 页面

1. `internal/ui/app.go`：在 `Page` 枚举、`pageIDs`、`pageTitleKeys`、侧边栏 `items` 中加入页面。
2. 新建 `internal/ui/<page>.go`，实现 `a.<page>View(c *myui.Context)`。
3. 页面状态放在 `ui.App` 的结构体中，仅在 UI 线程读写；后台操作经 `Controller` + `runUI`。
4. 如需要新后台能力，扩展 `Controller` 接口与 `Backend` 实现；无窗口测试的假实现也要同步。
5. 增加渲染/交互测试；更新 `docs/architecture.md` 与 README 的页面列表。
6. 验证：`go test ./internal/ui`。

### 5.6 修改 SQL Explorer

- 查询条与编辑器同步：`sqlstatement.go`（构建/解析）、`sqlexplorer.go`（`regenerateSQL` / `sqlEditorChanged` / `rewritePagedTail`）。
- 补全：`sqlcomplete.go`（阶段状态机、候选、Tab/Enter 行为）。
- 高级条件：`sqlfilter.go`（规则 ↔ WHERE 序列化，`IN`/`BETWEEN`/`IS NULL`）。
- 排序：`sqlpicker.go`（规则 ↔ ORDER BY）。
- 字段多选：`sqlfields.go`（主键优先、字母序、`SELECT *` 规则；下拉拖动排序经 `fieldOrder` 同时驱动 SELECT 列顺序，编辑器语句里的列顺序经 `parseSQLSelectState` 反填）。
- 保存查询：`sqlqueries.go` + `config/queries.go`。
- 导出：`sqlexport.go`（CSV BOM/CRLF、XLSX 最小 OOXML、JSON 唯一 key、Markdown 转义）。
- 分页与只读：`backend.go` 的 `RunSQLPage`；不要绕过只读连接或 `query_only`。
- 任何查询都必须在后台执行；结果回 UI 线程后再更新表格。

### 5.7 修改 Log Viewer

- 采集侧：`internal/tcp/connection.go` 的 `rawConn`、`internal/rawlog/hub.go` 的批量/环形缓冲。
- 展示侧：`internal/ui/logviewer.go`（列表/表格、行宽、详情、复制、Clear）。
- 行数上限：`config.LogViewer.MaxRows` + `Hub.SetCapacity` + UI `trimRawRows`，三处必须一致。
- 不要从 Log Viewer 查数据库；它只消费内存 Hub。

### 5.8 修改 Variables 页 / PLC 后端

- 页面状态与交互：`internal/ui/variables.go`（浏览器式 tab 条、连接卡片、变量网格、防抖保存 `touchVars/saveVariables/flushVarsSave`、删除防抖 `requestVarDelete`）；浏览弹窗：`variables_browse.go`（懒加载树、`browseSeq` 会话 token、类型解析回填）。
- PLC 后端：`internal/plc/manager.go`（连接注册表、轮询器、值快照、`isConnErr`）；`s7.go`/`opcua.go`（协议实现，连接内串行化）；`address.go`（S7 地址解析）；`types.go`（`ParseValue`/`FormatValue`）。
- 配置与校验：`internal/config/variables.go`（Normalize/Validate/目标唯一性）；保存路径 `app.SaveVariableTabs`（Normalize → Validate → 原子写盘 → `syncPLCManager` 对账）。UI 侧保存前用 `varsSaveBlocked` 预检（先 Normalize 再 Validate），非法名称/重复目标阻止保存并停用自动重试。
- 新增 PLC 协议支持：实现 `plc.Connection`（并发安全的 Read/Write/Close；浏览能力另实现 `Browse`/`NodeType`，即 `browser` 接口），在 `dial()` 加分支，类型集合加入 `config.VarTypes(protocol)`，UI 数据类型/地址校验随之适配。
- 验证：`go test ./internal/plc ./internal/config ./internal/ui`；OPC UA 真实链路用 `PLC_E2E=1` + gopcua node_server。

## 6. 测试要求

| 改动类型 | 最低测试 |
|---|---|
| 协议帧/解析 | 对应包单测 + `tests` 集成 |
| 队列/Writer/轮转 | `internal/pipeline`、`internal/storage` |
| TCP/重连/空闲 | `internal/tcp` |
| 配置/迁移 | `internal/config`、对应 `migration_test.go` |
| UI 页面/控件 | `internal/ui`（无窗口 Tester） |
| i18n | `internal/i18n`（键/占位符校验） |
| 端到端 | `tests` |
| PLC 连接/轮询/读写/浏览 | `internal/plc`（e2e 需 `PLC_E2E=1`）+ `internal/config`（variables 校验）+ `internal/ui`（Variables 交互） |

新增并发逻辑时，优先用确定性测试（注入 `Now` / `DialFunc` / `SleepFunc` / `OpenWriterFunc`）而不是长时间 sleep。

## 7. 调试与排障

| 现象 | 排查 |
|---|---|
| 启动提示数据目录被占用 | `data/.lock` 中的 PID；确认无进程后删除锁文件 |
| 收不到数据 | Dashboard 队列/连接错误；Connections 页状态；应用日志的 accept/read 错误 |
| 协议错误计数增长 | 应用日志的 `discarded_bytes` / `reason` / `preview_hex`；用 Log Viewer 看原始报文 |
| 解析失败 | 日志中的 `payload_hex`；对照 [protocols/csv_ascii.md](protocols/csv_ascii.md) |
| 写库丢弃 | Dashboard 告警；日志中协议、条数、`receive_time` 范围；检查磁盘空间/权限 |
| 轮转失败 | 应用日志 `数据库轮转失败`；检查目标目录写权限与文件占用 |
| SQL 查询慢/超时 | Settings 超时与最大行数；为 `WHERE` 列建索引；避免无 `LIMIT` 的大结果 |
| UI 卡顿 | 确认没有在 UI 线程做 IO/SQL；检查 Log Viewer 行数上限与 Hub 容量 |
| 图标不显示 | 重新 `go run ./scripts/winres`；确认 UI 内嵌图标与根目录 `icon.png` 一致（`go run ./scripts/checkicon`） |
| PLC 连不上 | Variables 页卡片错误行；应用日志 `PLC connection failed`；核对 S7 IP/rack/slot 或 OPC UA endpoint/认证 |
| PLC 读写出错 | 行状态列红色失败（悬停看错误）+ 应用日志 `PLC read/write failed`；连接级错误会停轮询，需重新点「连接」 |
| OPC UA 浏览不到/选不了 | 浏览弹窗错误行与类型提示：结构体/UDT 需展开选成员，数组不可绑定；临时会话要求服务器可达 |

数据位置：

```text
<exe>/data/config.json
<exe>/data/app-logs/app_YYYYMMDD.log
<exe>/data/logs/logs_YYYYMMDD_HHMMSS.db
<exe>/data/logs/logs_YYYYMMDD_HHMMSS.log   # Write to log
<exe>/data/.lock
<exe>/data/.datafmt-7
```

## 8. 文档同步

改动以下内容时，必须同步对应文档：

| 改动 | 文档 |
|---|---|
| 协议格式/解析/表结构/迁移 | `docs/protocols/csv_ascii.md` + 内嵌 `internal/protocols/docs/*.md` |
| 需求/默认值/UI 行为 | `docs/requirements.md` |
| 包结构/并发/数据流/扩展点 | `docs/architecture.md` |
| 阶段状态/后续计划 | `docs/roadmap.md` |
| Variables/PLC 行为 | `docs/requirements.md` §4.12 + `docs/architecture.md` §3.4/§5.11 |
| 构建/测试/工程约定 | 本文件 + `README.md` |
| 版本来源/About 页 | `docs/requirements.md` + `docs/architecture.md` + 本文件 |
| 更新检查/签名密钥/更新资产 | `README.md` + `docs/requirements.md` §4.7.3 + `docs/architecture.md` §3.5 + 本文件 |
| 发布流程/Release 资产 | `README.md` + `docs/architecture.md` + `docs/roadmap.md` + 本文件 |

README 只保留概览、快速开始、数据目录与文档入口；详细内容放 `docs/`。

## 9. 提交前检查清单

- [ ] `CGO_ENABLED=0` 下 `go test -p 1 ./...` 通过。
- [ ] `go vet ./...` 通过。
- [ ] 新增/修改行为有对应测试；没有依赖固定端口或长时间 sleep。
- [ ] 没有破坏“唯一 Writer / 队列不丢弃 / 协议错误不关连接 / UI 线程不阻塞”。
- [ ] 新增丢弃路径有日志与计数；新增错误有上下文。
- [ ] 配置改动有默认值、规范化与（如需要）版本迁移。
- [ ] schema 改动幂等，并考虑既有库文件迁移标记。
- [ ] 新增 UI 文案同时存在于 `en.json` 与 `zh.json`，占位符一致。
- [ ] 非 UI 代码（注释、错误、日志、CLI）没有新增中文；可用 `rg -n '[\\p{Han}]' -g '*.go' -g '!internal/ui/**' -g '!internal/i18n/**' -g '!internal/protocols/docs/**'` 检查。
- [ ] 改版本号只改 `main.go` 的 `version`；`.goreleaser.yaml` 没有 `-X main.version` 覆盖（`go test .` 会检查）。
- [ ] 发布新版本时已递增 `main.go` 的 `version`；同名 `v<version>` Release 已存在时工作流会跳过。
- [ ] 发布前已配置 `MYGO_UPDATE_PUBLIC_KEY` 与 `MYGO_UPDATER_PRIVATE_KEY`，且私钥已备份；`scripts/updatepack` 产出的清单签名可验证。
- [ ] 文档已同步（协议/需求/架构/路线图/README）。
- [ ] 如改动图标：根目录 `icon.png` 与 `internal/ui/assets/app-icon.png` 一致，并重新生成 `.syso`。
