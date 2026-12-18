# tcp-log-collector 架构说明（Architecture）

> 项目名：`tcp-log-collector`（显示名 **TCP Log Collector**），仓库 <https://github.com/gududege/tcp-log-collector>。
> 本文档描述当前代码的实际结构、运行时行为与扩展点。
> 需求与验收口径见 [requirements.md](requirements.md)，协议规范见 [protocols/csv_ascii.md](protocols/csv_ascii.md)。

## 1. 系统概览

程序是一个单进程、多 goroutine 的桌面应用：

```text
┌──────────────────────────────────────────────────────────────────────┐
│                          mygo 原生桌面 UI                            │
│  Dashboard · Connections · Log Viewer · SQL Explorer · Protocols    │
│  Variables · Settings · 底部状态栏 · 侧边栏（Onevra Shell）          │
└───────────────▲───────────────────────────────┬──────────────────────┘
                │ ui.Controller（快照/命令）     │ 后台结果 → window.Update
┌───────────────┴───────────────────────────────▼──────────────────────┐
│                      internal/app（组装与生命周期）                  │
│  配置/目录 · 日志 · 单实例锁 · Stats · Alerts · 优雅关闭             │
└───────┬───────────────────┬───────────────────┬──────────────────────┘
        │                   │                   │
┌───────▼────────┐  ┌───────▼────────┐  ┌───────▼──────────────────────┐
│ internal/tcp   │  │ internal/rawlog│  │ internal/pipeline            │
│ Server/Client  │  │ 原始报文 Hub   │  │ Queue + Batch Writer + Alert │
│ Manager        │  │ 环形缓冲/文件  │  │ 唯一写库 goroutine           │
└───────┬────────┘  └───────┬────────┘  └───────┬──────────────────────┘
        │                   │                   │
┌───────▼────────┐  ┌───────▼────────┐  ┌───────▼──────────────────────┐
│ internal/plugin│  │ data/logs/*.log│  │ internal/storage             │
│ 接口/注册表/   │  │ (Write to log) │  │ SQLite 打开/PRAGMA/轮转/迁移 │
│ 帧基础设施     │  └────────────────┘  └───────┬──────────────────────┘
└───────┬────────┘                              │
┌───────▼────────────────────────┐              │
│ internal/protocols/protocol_a  │──────────────┘
│ Protocol_CSV_ASCII             │  data/logs/logs_*.db
└────────────────────────────────┘
```

核心不变量：

1. **一个 Writer**：所有数据库写入（含建表、迁移、轮转、checkpoint）都发生在唯一 Writer goroutine 或启动期独占阶段。
2. **一个中央队列**：所有 Receiver 共用 `pipeline.Queue`，队列满即阻塞，不在队列层丢弃。
3. **协议错误不关连接**：Framer/Parser 的错误在内部消化或只影响单帧；只有 I/O 错误、EOF、空闲超时、用户停止、应用关闭才会断开连接。
4. **UI 线程不做阻塞工作**：网络、SQL、文件对话框、导出均在后台执行，结果回 UI 线程。
5. **PLC 变量链路独立**：`internal/plc` 的连接/轮询/读写不经过中央队列、不写 SQLite；连接只由 Variables 页显式触发，永不自动连接。

## 2. 代码布局

```text
.
├── main.go                         # 入口：默认启动 UI；-headless 只跑采集器
├── cmd/simclient/                  # 模拟设备端（Protocol_CSV_ASCII、粘包/垃圾/异常帧）
├── internal/
│   ├── app/                        # 组装、Start/Stop、配置写入口、单实例锁
│   ├── autostart/                  # 开机自启（Windows HKCU Run；其他平台 stub）
│   ├── config/                     # config.json 结构、校验、目录布局、常用查询、PLC 变量配置
│   ├── i18n/                       # 语言包注册表、文案查找、键/占位符校验
│   ├── logging/                    # slog 按天文件 + 限速器
│   ├── pipeline/                   # 中央队列、批量 Writer、告警
│   ├── plc/                        # Variables 页 PLC 后端：S7/OPC UA 连接、地址解析、轮询、读写、浏览
│   ├── plugin/                     # ProtocolPlugin/Framer 接口、注册表、帧基础设施、文本转义
│   ├── protocols/
│   │   ├── all/                    # 空白导入内置协议（编译期注册）
│   │   ├── docs/                   # 协议说明 Markdown（Protocols 页，中英）
│   │   └── protocol_a/             # Protocol_CSV_ASCII 帧/解析/schema/写入/迁移
│   ├── rawlog/                     # 原始报文 Hub、格式化、logs_*.log 轮转写入
│   ├── stats/                      # 原子计数与平滑速率
│   ├── storage/                    # SQLite 连接、PRAGMA、文件扫描、轮转、cron、迁移
│   ├── tcp/                        # Manager、Server、Client、通用 Receiver
│   └── ui/                         # mygo UI：外壳、七个页面、Controller/Backend、SQL 组件
├── scripts/
│   ├── winres/                     # icon.png → rsrc_windows_<arch>.syso
│   ├── checkicon/                  # 校验内嵌图标与根目录 icon.png 一致
│   └── updatepack/                 # 生成带签名的更新归档与 update-<os>-<arch>.json
├── tests/                          # 跨包集成测试（端到端、双 Server + Client）
├── docs/                           # 本目录：需求/架构/路线图/协议/agent 指南
├── .github/workflows/              # GitHub Actions 自动发布
├── .goreleaser.yaml                # 三平台构建、归档、校验和、UPX
└── go.mod                          # 纯 Go 依赖锁定
```

## 3. 运行拓扑与数据流

### 3.1 入库链路

```text
TCP socket Read
  → bufio.Reader (4096)
  → plugin.Framer.ReadFrame        # STX 对齐、Length 驱动、重同步
  → plugin.ProtocolPlugin.Parse    # 字段解析 + 文本转义 + HEX
  → pipeline.Queue.Push            # 队列满则阻塞（背压）
  → pipeline.Writer                # 批量/定时 flush，按协议分组
  → plugin.WriteBatch(tx)          # 每协议一个事务
  → storage.Manager.DB()           # 当前 logs_*.db（WAL）
```

- Receiver 在帧读取完成时生成 `RecordMeta{ConnID, Source, ReceiveTime}`；`ReceiveTime` 为 UTC，入库格式 `yyyy-MM-ddThh:mm:ss.fff`。
- 成功后 `Stats.ReceivedTotal` 与每连接 `received` 计数增加，Writer 发布 `Commit{File, LastID, At}`。
- 批量触发条件：`len(batch) >= BatchSize` 或距上次 flush 超过 `BatchInterval`（先到者为准）。
- 每个批次结束后（非空批次）调用 `Storage.MaybeRotate`；轮转按 cron 或大小阈值判断。

### 3.2 原始报文旁路

```text
tcp.rawConn.Read                  # 包装 net.Conn，拦截每次 socket Read
  → rawlog.Hub.Publish            # 拷贝字节，进入 pending
  → （满 10 条或最久 1s）flush
      ├→ 内存环形缓冲（容量 = log_viewer.max_rows）
      └→ fileWriter（Write to log 开启时，logs_*.log，cron/大小轮转）
  → UI LogViewer 每 200ms 调 RawLogSince(lastSeq) 增量拉取
```

连接建立/断开通过 `OnConnEvent` 生成 MSG 条目，与 DAT 共用同一 Hub 与批量链路。该通道不依赖协议解析，也不读数据库。

### 3.3 查询链路

```text
SQL Explorer（UI 线程）
  → 后台 goroutine：Controller.RunSQLPage
  → Backend.resolveDB（文件名或当前文件）
  → Backend.readDB（mode=ro + query_only=ON，LRU 最多 8 个）
  → COUNT(*) 子查询（去掉顶层 ORDER BY）∥ SELECT ... LIMIT/OFFSET
  → 结果字符串矩阵 → UI 线程 Table 渲染
```

- 每次查询带 SQL 超时（默认 30s），COUNT 与数据查询共享同一 Context。
- 总行数按（数据库文件 + 计数语句 + `PRAGMA data_version`）缓存，写入连接提交后自动失效；
  每个库固定一条只读计数连接，`data_version` 与 COUNT 都在它上面执行（SQLite 的 `data_version`
  是连接私有值，只有同一连接先后读取才可比较）；
  COUNT 语句去掉不影响行数的顶层 `ORDER BY`，让 SQLite 走索引扫描而不是整表扫描；
  总数未命中缓存时 COUNT 与分页查询并发执行。
- 只读连接设置 `cache_size(-16384)`、`temp_store(memory)`，避免大库重复扫描回落到 OS 与临时文件。
- 单页行数上限 5000，并受 Settings `sql_explorer.max_rows` 进一步收窄。
- 数据库文件名只允许基名（防止路径穿越）；打开前检查文件存在。
- Advanced 编辑器在 UI 线程按顶层分号/空行拆句并按光标定位当前语句，逐条调用同一 RunSQLPage 执行到各自结果 tab；每个 tab 以稳定 ID + runSeq 丢弃已关闭/过期 tab 的异步结果，结果 tab 只切换结果/分页/视图状态，不改变查询工作区；结果 tab 条支持横向滚动。Basic 使用独立的单结果 `basicResult`（无结果 tab、无拖拽分隔），Basic 查询不会覆盖 Advanced tabs；Advanced 允许零个结果 tab（结果 Card 显示「尚未执行」空状态），不再隐式从 Basic 生成 tab；Advanced 下切换文件/表只刷新表元数据，不改写 Basic 的 WHERE/字段/SQL；结果摘要（状态点/spinner、耗时、列数、行数、页码）位于结果 Card 标题栏，底部状态 Card 与结果 Card 分离，单行依次呈现只读 SQL statement 内嵌框（含复制，Basic 另有编辑按钮）、自动刷新、页面选择器与当前页导出；Advanced 状态 Card 只显示激活 tab 的已执行语句快照并支持点击复制，Basic 状态 Card SQL 点击打开弹窗；保存/加载查询按 kind（basic/advanced）分开列表与命名空间，加载弹层只显示当前模式 kind 的查询，加载时按 kind 分发并在需要时切换模式（Advanced 保存全部草稿、加载仅替换草稿并等待用户点击查询按钮）；弹窗编辑不回写查询条，`Query in new tab` 将草稿追加到 Advanced 编辑器末尾并新建 tab 执行。SQL 工作区快照（模式、Basic 条件、Advanced 草稿，不含结果/tabs）经防抖后台保存并通过单一 FIFO 队列顺序写入 `config.json → sql_session`，切页/退出时 flush 并等待队列写入最新快照。

### 3.4 PLC 变量链路（Variables 页）

```text
Variables 页（UI 线程，500ms 轮询 Statuses 快照）
  → Controller 方法（后台 goroutine）
  → plc.Manager（map[connID]*liveConn）
      ├→ Start/Stop      # 显式拨号/断开；永不自动连接；error 态取消全部轮询器
      ├→ poller          # 每 interval>0 变量 1 个 goroutine，周期读取
      ├→ ReadVar/WriteVar# 手动读写；写成功记日志并回读
      └→ Browse/NodeType # 复用已连接会话，否则临时会话（dial + Close）
  → plc.S7（gos7）/ plc.OPCUA（gopcua，单连接请求串行化）
```

- 该链路与入库链路完全独立：不经中央队列、不写 SQLite，只服务 Variables 页。
- OPC UA 浏览为**一次 Browse 请求**下发三个引用类型（引用描述自带名称/节点类，支持续读分页）；类型解析沿超类型链映射到内建类型，结构体/数组给出拒绝原因。

### 3.5 应用内更新链路（Settings → About）

```text
启动（窗口显示后一次）/ About「检查更新」（UI 线程，当前通道 stable/test）
  → 后台 goroutine：internal/updatefeed.Feed.Latest
      → GitHub Releases API（per_page=100）
      → 过滤 draft；stable 再过滤 prerelease 与版本号含 alpha/beta/nightly
      → 只保留带本平台 update-<os>-<arch>.json 资产的 Release
      → 按 published_at（缺失用 created_at）取最新
  → mygo.Updater.SetSource(该 Release 的签名 manifest)
  → mygo.Updater.Check(ctx)
  → 与 mygo.App.Version()（来自 main.go 的 version）比较
  → 返回最新版本与是否更新 → runUI 回到 UI 线程
      ├→ 启动检查失败：静默，不弹窗、不显示错误
      ├→ 启动检查发现新版本：全局弹窗询问是否更新；确认后跳到 About 并开始安装
      └→ 手动检查：失败或结果都显示在 About

「下载并安装」（确认后，后台 goroutine）
  → mygo.Updater.Install(ctx, progress)
      ├→ 通过 Source 下载 tar.gz（或增量包），校验大小与 Ed25519 签名（SHA-256）
      ├→ 解压到程序目录旁的 .mygo-update-* 暂存目录
      └→ 替换程序目录中的安装文件，写 .mygo-files；保留 data/ 等非安装文件
  → 显示「立即重启」→ mygo.App.Relaunch() 退出后启动新版本
```

- 更新通道保存在 `config.json → update_channel`（默认 `stable`，可选 `test`；旧值 `beta` 归一化为 `test`）；切换后清除上次检查结果，下一次检查使用新通道。
- 构建时通过 `-X github.com/egoist/mygo.production=1`、`packageUpdateFeed`、`packageUpdateKey` 注入生产标记、默认清单地址与公钥；普通 `go build` 不带这些值，开发构建显示不可自更新。`SetSource` 会用所选 Release 的 manifest 覆盖默认 feed，签名校验仍使用内置公钥。
- CI 的 `scripts/updatepack` 从 GoReleaser 产物生成签名归档与清单，GoReleaser 本身仍负责三平台构建、UPX、归档与校验和。
- 不启用 mygo 插件的后台每日检查/更新窗口；只有启动时一次静默检查与 About 页手动检查，不经过 Controller、采集链路或 SQLite。
- 仅 Windows/Linux 的可写便携目录可自更新；macOS 纯二进制不是 `.app` bundle，`Enabled()` 为假，About 提示手动下载。

## 4. 核心抽象

### 4.1 协议插件

```go
type LogRecord interface {
    Protocol() string
    Meta() RecordMeta
}

type ProtocolPlugin interface {
    Name() string
    NewFramer(cfg FramerConfig) Framer
    Parse(frame []byte, meta RecordMeta) (LogRecord, error)
    InitSchema(ctx context.Context, db *sql.DB) error
    WriteBatch(ctx context.Context, tx *sql.Tx, records []LogRecord) (int64, error)
    Table() string
}

type Framer interface {
    ReadFrame(r *bufio.Reader) ([]byte, error)
}

type Hexer interface {          // 可选：详情按需查 HEX
    Hex(ctx context.Context, db *sql.DB, id int64) (string, error)
}

type FrameFlusher interface {   // 可选：连接结束时结算重同步窗口
    Flush()
}
```

`FramerConfig` 把连接、超时、`SetReadDeadline`、日志、计数器、限速与 `TimeoutFatal` 注入 Framer。`plugin.Framing` 提供跨协议复用的：

- 候选帧读取超时（`PeekTimed` / `ClearDeadline`）；
- 重同步窗口跟踪（`Fail` / `Drop` / `FinishResync` / `Flush`）；
- 丢弃字节、重同步次数统计；
- 汇总 Warn 日志（连接 ID、丢弃字节、首次原因、前 32 字节 HEX、限速合并）。

**重同步统计口径**：帧前/帧间的垃圾字节只累计 `DiscardedBytes`，不增加 `Resyncs`、不打 Warn；只有候选帧真正失败（非法 Length、ETX 不符、帧内超时）后重新对齐，才计一次 `Resyncs` 并输出一条汇总日志。

### 4.2 中央队列

```go
type Message struct {
    Protocol string
    Record   plugin.LogRecord
}

type Queue struct {
    ch     chan Message
    closed bool
    done   chan struct{} // Writer 退出后关闭
}
```

- `Push(ctx, m)`：队列满时阻塞；ctx 取消返回错误；Writer 已退出返回 `ErrQueueAborted`。
- `PushBlocking(m)`：关闭阶段使用，忽略 ctx 取消；Writer 退出时解除阻塞。
- `Close()`：表示不再有生产者；`Abort()`：Writer 退出后解除所有阻塞发送方。
- 队列容量来自 `queue_size`（默认 10000，<=0 回退默认）。

### 4.3 UI 控制器

```go
type Controller interface {
    Status() Status
    Files() []DBFile
    AckAlert(id int64) bool
    AckAllAlerts() int
    RawLogSince(seq uint64) []RawEntry
    ClearRawLog() uint64
    WriteToLogOn() bool
    SetWriteToLog(on bool) error
    RunSQL(...) (QueryResult, error)
    RunSQLPage(...) (QueryResult, error)
    Tables(...) ([]string, error)
    TableColumns(...) ([]TableColumn, error)
    SaveQuery(kind, name, stmt) error
    DeleteSavedQuery(kind, name) error
    SavedQueries(...) ([]SavedQuery, error)
    Settings() Settings
    SaveSettings(Settings) error
    SetLanguage(string) error
    SetUIPreferences(UIPreferences) error
    AutostartSupported() bool
    AutostartEnabled() (bool, error)
    SetAutostart(bool) error
    Protocols() []string
    Connections() []Connection
    NextConnectionID() string
    SaveConnection(Connection) error
    DeleteConnection(string) error
    StartConnection(string) error
    StopConnection(string) error
    // Variables page (PLC S7 / OPC UA variable read/write)
    VariableTabs() config.Variables
    SaveVariableTabs(v config.Variables) error
    ConnectPLC(id string) error
    DisconnectPLC(id string) error
    PLCStatuses() []plc.Status
    ReadPLCVar(connID, varID string) error
    WritePLCVar(connID, varID, value string) error
    PausePLCVar(connID, varID string, paused bool) error
    BrowseOPCUA(connID, parent string) ([]plc.BrowseNode, error)
    OPCUANodeType(connID, nodeID string) (typ string, selectable bool, reason string, err error)
    Stop()
}
```

`ui.Backend` 是真实实现，持有 `*app.App` 与只读 SQL 连接缓存；`ui.App` 只依赖该接口，便于无窗口测试注入假实现。

## 5. 组件详解

### 5.1 `internal/app`

职责：加载配置、初始化日志/锁、迁移历史库、打开存储、创建队列/Writer/Manager/RawLog，管理 Start/Stop。

- `New(opts)` 完成组装但不监听网络；`Start()` 启动所有 `Enabled` 连接与 Writer；`Stop()` 幂等优雅关闭。
- 配置写入的唯一入口：

```go
func (a *App) applyConfig(mutate func(*config.App) error) error
func (a *App) UpdateConfig(mutate func(*config.App))
```

全程持有 `saveMu`，读当前内存配置 → 修改副本 → 原子写盘 → 成功后替换内存。设置、连接、常用查询、语言、外观都走该路径，避免互相覆盖。

- 关闭顺序见 [requirements.md §4.6](requirements.md#46-优雅关闭)；两个 `2×30s` 看门狗分别防止 Receiver 卡在满队列、Writer 卡在写库。

### 5.2 `internal/tcp`

| 文件 | 职责 |
|---|---|
| `manager.go` | 连接配置的增删改查、启停、按 `Enabled` 全部启动、运行态快照；运行中拒绝修改 |
| `server.go` | `net.Listen`、accept 循环、每个客户端一个 Receiver、远程客户端快照、accept 失败指数退避 |
| `client.go` | 拨号、KeepAlive、断线重连（倍率 2、封顶）、状态/最近错误/下次重连 |
| `connection.go` | 通用 `runReceiver`、`rawConn` 旁路、`idleDeadline` 合成帧内超时与读空闲超时、解析失败日志 |

`runReceiver` 的关键行为：

- `bufio.NewReaderSize(conn, 4096)`；
- 把 `deadline.set` 注入 Framer，把 `deadline.expired` 作为 `TimeoutFatal`；
- 每帧成功后 `deadline.touch()`，更新空闲基准；
- Parse 失败：`ParseFailures++`，按限速写日志（含完整 Payload HEX），继续下一帧；
- 入队失败且队列已关闭：退出；否则用 `PushBlocking` 完成关闭阶段的最后一帧；
- 退出时调用 `FrameFlusher.Flush()` 结算未完成的重同步窗口。

### 5.3 `internal/plugin` 与 `internal/protocols`

- `plugin.Default` 是全局注册表，由协议包 `init()` 填充；测试可创建独立 `Registry`。
- `plugin.EncodeText` / `HexUpper` 是所有协议共用的文本转换与 HEX 工具。
- `protocol_a` 拆分：
  - `model.go`：协议名、表名、常量、`Record`；
  - `framer.go`：Length 驱动读取、Peek/Discard、重同步；
  - `parser.go`：5 段字段切分、非空校验、转义、HEX；
  - `schema.go`：建表/索引、`schema_meta`、v1→v5 迁移、清理 Protocol B；
  - `writer.go`：单事务批量 INSERT；
  - `plugin.go`：插件适配器、可选 `Hexer`（新库 `hex_string`，旧库回退 `logs_a` / `logs_a_hex`）。

### 5.4 `internal/pipeline`

- `Writer.Run` 只消费队列；`flush` 按协议名排序分组，逐组 `writeGroup`。
- `writeGroup` 最多尝试 `MaxAttempts`（默认 3）次；失败累加 `WriteFailures`，最终 `discard`：
  - `DroppedRecords++`；
  - Error 日志含协议、条数、`receive_time` 范围、最后错误；
  - `AlertStore.Add(AlertWriteDiscard, "Msg_Alert_WriteDiscarded", ...)`。
- `AlertStore` 对同 `kind` 的未确认告警只保留一条并累加 `Count`，避免持续故障导致内存/界面无界增长；告警只存 i18n key + 参数，文案由 UI 按当前语言渲染。
- `Commit` 通知通过 `Notify()` 通道发布，`LastCommit()` 提供快照。

### 5.5 `internal/storage`

| 文件 | 职责 |
|---|---|
| `sqlite.go` | DSN/PRAGMA、写连接、只读连接、文件扫描、checkpoint、schema 辅助（表/列存在性、加列、删表、列改名、时间格式归一） |
| `rotation.go` | `Manager`：打开最新文件、启动轮转判断、`MaybeRotate`、`SetRotation`、快照、关闭；失败重开旧文件与重试 |
| `cron.go` | 5 段 cron 解析、月份/星期名称、`Next`（最多找 5 年）、日/周并集语义 |
| `migrate.go` | 启动前批量迁移 `logs_*.db`，写 `.datafmt-N` 标记 |

写连接 DSN 关键参数：

```text
file:<path>?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)
           &_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)
           &_pragma=wal_autocheckpoint(N)
```

只读连接：`mode=ro` + `busy_timeout(5000)` + `query_only(ON)`。

### 5.6 `internal/rawlog`

- `Hub` 是所有原始报文的汇聚点：`Publish`（DAT）、`PublishMessage` / `PublishConnection`（MSG）。
- 批量刷新协程：`pending` 达到 `BatchSize`（10）或最久一条等待 `BatchInterval`（1s）时整批 flush；`pending` 上限 8192。
- flush 时分配单调递增 `Seq`，写入环形缓冲并按容量裁剪，同时写日志文件。
- `Clear()` 先 flush（确保文件已写），再清空环形缓冲并返回当前最大 `Seq`；序号不回退。
- `SetCapacity` 缩小容量时分配新切片，避免旧底层数组继续引用被淘汰条目的 `Data`。
- `fileWriter` 与库文件共用 cron/大小阈值，文件名 `logs_YYYYMMDD_HHMMSS.log`，冲突追加 `_N`；按批写入并 flush。

### 5.7 `internal/stats`

原子计数器集合：接收总数、重同步、丢弃字节、解析失败、连接错误、空闲超时、活跃/累计连接、写入/失败/丢弃记录。`Snapshot` 用时间常数 2s 的指数平滑计算接收速率，避免 500ms 采样在低速下抖动。

### 5.8 `internal/config`

- `App` 是 `config.json` 的完整结构；`Connections`、`SavedQueries` 内嵌。
- `Default()`、`Normalize()`、`NormalizeAll()` 负责默认值、回退与版本升级；`Save` 原子写（`.tmp` + rename）。
- `Paths` 固定 `<exe>/data`、`app-logs`、`logs`；`Ensure` 创建目录。
- `connections.go` 负责连接校验、默认值、种子连接、ID 生成；`queries.go` 负责常用查询校验/排序/去重、按 `kind`（basic/advanced）分命名空间与旧配置空 kind 迁移为 basic。
- `variables.go` 定义 Variables 段（tabs/connections/variables）、Normalize 修复（tab/连接/变量默认与重名、类型白名单、周期非负）与严格 Validate；`FindDuplicateTarget/FindDuplicateConnName` 支撑 UI 内联查重（目标 = 协议 + 主机/rack/slot 或 endpoint，主机大小写不敏感）。

### 5.9 `internal/i18n`

- `locales/*.json` 通过 `go:embed` 嵌入；`catalog.go` 以英文包为基准校验键集合与 `fmt` 占位符。
- 语言码规范化（小写、`-` 分隔、剥离子标签）；默认/基准 `en`，内置 `zh` 翻译。
- `T(code, key)` 按「当前语言 → en → key」回退。

### 5.10 `internal/ui`

- `app.go`：页面枚举、侧边栏/标题/状态栏、Dashboard 刷新节拍、Toast、窗口图标、语言热切换。
- `backend.go`：`Controller` 实现、只读 SQL 连接 LRU、配置读写、开机自启。
- `controller.go`：UI 与后台的接口与 DTO。
- `appearance.go`：主题色调色板推导、明暗模式、字体/字重/行高/密度。
- `motion.go`：动效时长与预设（`ElementTransition`/`ContentTransition`/`FollowAnimation`/绘制高亮），仅 paint-time，见 §9。
- 页面文件：`dashboard.go`、`connections.go`、`logviewer.go`、`sqlexplorer.go`、`settings.go`、`protocols.go`、`variables.go`（PLC 变量页：浏览器式 tab 条、连接卡片、变量网格、防抖保存与切页 flush）、`variables_browse.go`（OPC UA 浏览弹窗：懒加载树、类型解析回填）；`settings.go` 内含通用 / 采集与存储 / SQL / 外观 / 关于五个分类，关于页展示版本与仓库链接。
- `workspace.go`：跨页面共用视觉构件（`captionText`、`iconTile`、`sectionHead`/`sectionHeadTrailing`、`statusChip`、`tagChip`、`accentButton`/`secondaryButton`/`dangerButton`/`ghostButton`/`compactButton`、`progressTrack`、`sparkline`、`definition`、`metric`、`noticeStrip`；页面卡片由 `widgets.go` 的 `card` 提供）；Dashboard/Connections/Log Viewer/Variables/Settings 五个页面统一为「页头/工具栏卡 + 内容卡」层级、图标块、加粗弱化小标题、36 DIP 工具控件、强调色胶囊导航与主按钮。Dashboard 维持会话内 `ReceivedRate` 采样（`dashRateSamples=240`，约 2 分钟）供迷你折线绘制，队列占用进度条按 80%/95% 切换 Warning/Danger；Connections 左侧连接卡（状态胶囊 + 目标地址），右侧编辑体按连接 ID keyed 切换；Log Viewer 工具栏收进卡片，详情卡顶部显示来源/时间/种类标签且保留 ASCII/HEX 同容器可选择；Variables 与 Settings 使用与 SQL 结果 tab 一致的强调色胶囊导航；Settings 分类面板为带图标小标题的卡片，保存为主按钮、消息为提示条。
- SQL 子组件：`sqlstyle.go`（SQL Explorer 视觉构件：图标块与小标题委托 `workspace.go`，主查询按钮使用独立强调色样式并在窗口失焦时保持强调色，另有内联提示条、键帽、空状态）、`sqlhighlight.go`（两个 SQL 编辑器的主题三色语法高亮：复用 `sqlScanTokens` 扫描、byte→rune 偏移转换、关键字集合与 `sqlColumnByName` 字段识别、支持双引号与 `t.col` 限定列，生成 `myui.TextRange`，不改变文本布局）、`sqlfields.go`（字段多选 + 拖动排序：`fieldOrder` 是下拉与 SELECT 列表共用的列顺序，拖动经 `ListState.Reorder` 落地并即时重写语句；编辑器里手写的列顺序经 `parseSQLSelectState` 反填回下拉；触发框复用 `sqlpicker.go` 的复合框）、`sqlstatement.go`（语句构建/解析、子句换行格式化与单行折叠、顶层分号/空行拆句与当前光标语句定位、From 表名提取、按光标提取当前词并生成字段/关键字/操作符候选）、`sqlcomplete.go`（补全：多行弹窗与 Advanced 编辑器共用，按真实光标替换当前词并通过 `SetTextSelection` 将光标落在词尾，Tab/Enter 接受）、`sqlresulttabs.go`（Basic 单结果 `basicResult` 与 Advanced 结果 tabs 分离；tabs 状态与可横向滚动的药丸式 tab 条：默认「表名 + 数字后缀」命名、双击内联重命名、所有 tab 可关闭且允许零个（无 tab 时隐藏 tab 条/结果 Card 显示空状态提示）、按 tab 的异步运行序号与表格视图状态；Advanced 查询在无激活 tab 时自动新建一个；模式感知的当前结果与按 ID 解析同时覆盖两者）、`sqlsession.go`（SQL 工作区快照与 `sql_session` 持久化：Basic 条件/字段顺序/limit、Advanced 草稿、当前模式；防抖后台保存经单一 FIFO 队列串行写入、切页与 `App.Stop` flush 等待队列；不序列化结果/页/tab）、`sqlfilter.go`（高级条件：按 SQL 优先级解析 AND/OR 树，仅接受可无损扁平化的冗余括号，复杂分组解析失败回退）、`sqlpicker.go`（查询条复合框与排序面板）、`sqlqueries.go`（按 Basic/Advanced kind 保存、过滤加载、按 kind+name 删除与二次确认；旧记录空 kind 视为 basic；Advanced 加载仅替换草稿不自动执行）、`sqlexport.go`（CSV/XLSX/JSON/Markdown）。
- 通用控件与格式化：`widgets.go`、`dataview.go`。
- 无窗口测试：`mygo_verify_test.go` 验证虚拟列表、剪贴板、多行输入（含输入法）；`view_test.go` 渲染七个页面与 Settings 的 About 版本/仓库链接；`dashboard_refresh_test.go` 覆盖刷新续约与速率历史采样上限；`sqlsession_test.go` 覆盖工作区恢复、快照排除结果/tab、防抖保存与切页/Stop flush、Query in new tab 追加、零 tab 空状态与自动刷新；`sqladvanced_test.go`、`sqladvanced_tabs_test.go` 覆盖多语句拆分/光标语句/表名提取、补全、Advanced 查询与 tab、模式切换保留 Basic、Advanced 切表/文件仅刷新元数据；`sqlstatus_test.go` 覆盖状态 Card、结果 tab、保存/加载 kind 隔离与 Advanced 加载不自动执行；`sqlhighlight_test.go`、`sqlstyle_test.go` 覆盖语法高亮与样式；`variables_test.go` 覆盖 tab/连接/变量增删改、目标查重、保存阻塞、删除防抖与浏览弹窗；`motion_test.go` 覆盖页面/弹层/计数/日志跟随/变量高亮动效；`layout_width_test.go`、`table_layout_test.go`、`sqlfieldorder_test.go` 覆盖宽屏内容上限、表格布局与字段拖动排序。

UI 状态只在 UI 线程读写；后台回调通过 `runUI`（`window.Update`）回到 UI 线程，并在停止后丢弃迟到结果。

### 5.11 `internal/plc`

| 文件 | 职责 |
|---|---|
| `manager.go` | 连接注册表（`map[connID]*liveConn`）、Start/Stop/StopAll、SetVars/SetPause、ReadVar/WriteVar、Statuses 快照、Browse/NodeType（复用已连接会话或临时会话）、`isConnErr` 分类 |
| `s7.go` | gos7 封装：位读 `AGReadMulti`（检查 `item.Error`）、位写 `AGWriteMulti`（start=byte*8+bit）、单区 1/2/4 字节大端读写 |
| `opcua.go` | gopcua 封装：读（MaxAge 0）/写、单请求多引用类型浏览（续读分页、聚合错误）、NodeType（超类型链解析、结构体/数组拒绝原因） |
| `address.go` | S7 地址解析（区域 I/Q/M/DB、位/字节/字/双字与类型匹配校验），不依赖 PLC 可独立测试 |
| `types.go` | 连接状态、`VarValue`/`Status` 快照、`ParseValue`/`FormatValue`（bool/十六进制回绕/数字分隔符） |

行为要点：

- 每个协议连接内部串行化（`sync.Mutex`）；Manager 的 liveConn 状态由 `mu` 保护，值表/轮询器/暂停表只在锁内修改。
- 连接级错误（网络断开、会话失效、超时等关键字）→ `StateError` 并**取消该连接全部轮询器**；显式重连（Start 重拨）或进行中的读取成功时恢复轮询。数据级错误只写入值表并按消息去重记 Warn 日志。
- 应用日志事件：`PLC connected` / `PLC connection failed` / `PLC disconnected` / `PLC connect aborted` / `PLC variable written`（含写入值）/ `PLC read failed` / `PLC write failed`。

## 6. 并发模型与所有权

| Goroutine | 数量 | 职责 | 关键同步 |
|---|---|---|---|
| UI 主线程 | 1 | 构建视图、处理输入、读取状态快照；命令交给后台执行 | 状态字段只在 UI 线程；后台结果经 `window.Update` 回写 |
| accept 循环 | 每个 Server 1 | 接受连接、启动 Receiver | `Server.mu` 保护 listener/conns/peers |
| Receiver | 每个 TCP 连接 1 | 读帧、解析、入队 | `Queue` channel；原子统计 |
| Client run | 每个 Client 1 | 拨号、重连、Receiver | `Client.mu` 保护 conn/cancel/done |
| Writer | 1 | 批量写库、重试、轮转 | 仅 Writer 触碰写连接 |
| Rawlog Hub run | 1 | 批量刷新 pending | `Hub.mu` |
| 后台 UI 任务 | 按需 | SQL、导出、连接操作、保存查询 | 结果回 UI 线程 |
| PLC poller | 每 interval>0 变量 1 | 周期读取变量并更新值表 | `Manager.mu` 保护 liveConn；连接错误即全部取消 |
| PLC 后台动作 | 按需 | 连接/断开、手动读写、浏览、类型解析 | 结果经 runUI 回 UI；浏览临时会话用完即关 |

锁与并发要点：

- `Queue` 用 `RWMutex` 保护 `closed`，`done` 单独用于 Abort。
- `storage.Manager` 内部互斥；写连接只由 Writer 使用，其他 goroutine 只读快照。
- `Backend` 的只读连接缓存有独立互斥与 LRU（最多 8 个文件）。
- `ui.App` 的页面状态不做跨线程共享；`pendingToasts` 单独加锁。
- `Stats` 全部使用 `atomic`；速率平滑用独立互斥。

## 7. 存储与迁移

### 7.1 文件生命周期

```text
启动
  → 获取单实例锁
  → 加载/规范化 config.json
  → MigrateDir（所有 logs_*.db；写 .datafmt-7 标记）
  → OpenManager（打开最新文件；必要时先轮转）
  → 创建 Queue/Writer/Manager/RawLog
  → Start（监听 + Writer）
运行
  → Writer flush → 按协议分组写事务 → MaybeRotate
关闭
  → 停止连接 → 关闭队列 → Writer 排空 → checkpoint → 关闭 DB
```

### 7.2 Schema 版本

- `schema_meta(plugin, version)` 是每个库文件的插件版本表。
- 当前 `Protocol_CSV_ASCII` 版本 5；打开旧库时按版本执行迁移，迁移在事务内完成。
- `DataFormatVersion = 7` 是目录级迁移标记；任何需要改写既有库文件的新迁移都必须递增，并同步修改标记文件名。
- 迁移函数必须幂等：重复打开同一文件不应重复改列/改表。

### 7.3 轮转

- `Manager.shouldRotateLocked`：`now >= nextCron` 或 `文件大小(主库+WAL) >= MaxSizeMB`。
- `rotateLocked`：checkpoint 旧库（3 次重试）→ 关闭旧库（3 次重试）→ 创建新文件 → `InitSchema`；新文件失败则重开旧文件并告警。
- 启动时若最新文件已跨过 cron 或超过阈值，先轮转再写。
- 空批次不触发轮转（`Writer.flush` 在没有数据时直接返回），避免空闲/关闭阶段产生空库文件。

## 8. 配置一致性

单一 `config.json` 的并发写是主要风险。设计上：

- 只有 `App.applyConfig` 写文件；它持有 `saveMu`，每次从当前内存配置克隆，应用变更后原子写盘，成功才替换内存。
- `SetRotation` 同时更新存储与 rawlog 的运行时配置；任一步失败回滚已更新部分。
- `SaveSettings` 先热更新轮转（失败可回滚），再写其余设置；Log Viewer 行数同时裁剪 Hub 容量。
- 连接保存/删除先更新 `tcp.Manager`，再写 `connections` 段；编辑运行中的连接会被 Manager 拒绝。
- 语言与外观通过 `UpdateConfig` 持久化；界面即时应用，写盘失败不替换视觉状态。

## 9. UI 架构

- 外壳：`sidebar.NewShell`，左侧导航 + 顶部标题 + 主内容 + 底部状态栏；窗口最小 1100×640。内容宽度按页面区分（`contentCap`）：Dashboard/Log Viewer/SQL Explorer 随窗口铺满（列表与表格每多一 DIP 都有用），Connections/Settings/Variables/Protocols 保持 1280 DIP 上限（表单与长文可读性），上限列左对齐以对齐标题栏；主内容与页面容器设置 `MinWidth(0)`，宽结果表在最小窗口宽度下由表格自身横向滚动而不是撑宽整页。SQL Explorer 顶部工作区 Card 为与条件框同款的带图标/内联标签复合下拉（可见提示符加粗大写 DATABASE / TABLE，无障碍名称本地化）+ 右侧加载/保存查询 + Basic/Advanced 模式开关；Basic 查询 Card 为一行 FIELDS / WHERE / ORDER BY 复合框（内联图标与标签；ORDER BY 权重更低并设最大宽度）+ 主「查询」按钮；两卡输入框、按钮与分段开关统一 36 DIP 高、垂直居中、左右边缘对齐；Basic/Advanced 主「查询」按钮使用独立绘制的主按钮样式，窗口失焦时保持主题强调色；结果 Card 顶部标题栏含结果标题、Advanced 药丸式结果 tabs 与结果摘要（状态点/spinner + 耗时/列数/行数/页码），底部状态 Card 分离并单行依次为只读 SQL statement 内嵌框（复制 + Basic 编辑按钮）→ 自动刷新 → 页面选择器药丸组（LIMIT/翻页/跳页）→ 导出。Basic 使用固定纵向布局（无分隔器、无结果 tab）：查询 Card → 结果 Card → 底部状态 Card；Advanced 查询 Card 顶部为工具栏（SQL 编辑器标题、Ctrl+Enter 键帽提示、查询所有/在新页面中查询/主查询按钮），下方为带行号 gutter 的内嵌编辑区；Advanced 内嵌编辑器与 Basic 编辑弹窗复用 `sqlHighlightRanges` 为 TextArea 提供 `TextRanges` 主题三色语法高亮；Advanced 的查询 Card 与结果 Card 之间使用分隔器间距并裁剪编辑卡内容，底部状态 Card 固定在分隔区下方。
- 页面状态集中在 `ui.App` 的 `dash/conn/logs/sql/proto/set` 结构体，所有字段只在 UI 线程访问。
- 数据刷新：
  - Dashboard/状态栏：500ms 节流，`c.After` 续约；
  - Log Viewer：200ms 轮询增量；
  - SQL：250ms 心跳驱动 Basic 去抖查询、自动刷新（Basic 刷新 Basic，Advanced 刷新激活 tab）与工作区会话防抖保存；
  - 最小化时 mygo 持帧，轮询暂停；恢复后首帧立即补一次。
- 外观：`Theme` 回调每帧执行，主题色/字体/密度叠加在 Onevra 基础主题上；明暗模式通过 `mygo.Theme.SetSource` 影响原生 chrome。
- 动效：集中在 `internal/ui/motion.go` 的命名时长与预设。只使用 MyGo 的 paint-time 机制——`ElementTransition`（颜色与 Enter/Exit）、`ContentTransition`（数字/文本/图标）、`ListState.FollowAnimation`、`Draw`+`Painter.AnimationFrame`——动画帧不重建 view、不做布局动画；无常驻 `Loop`/ticker，所有动画 ≤400ms 且必然停止。系统“减少动态效果”由 MyGo 自动尊重，手写的值高亮在 view 中检查 `c.Preferences().ReduceMotion`。页面切换为纯淡入淡出（不位移：Enter 的位姿会让点击目标在最初几帧偏离布局，靠近窗口边缘时可能点错）；原位置替换的内容面板（Variables/Settings tab 内容、Connections 编辑体、Log Viewer 详情、空状态）使用仅 Enter 的 `motionSwap`：mygo 0.11 中带 Exit 的旧元素在淡出结束前仍留在指针树里，会吞掉新出现控件的点击，因此这些面板不保留退出副本；按钮悬停/按下、列表项选中、状态胶囊使用颜色过渡，指标数字使用 `motionRoll`，日志跟随使用 `FollowAnimation`。侧边栏/分段控件/连接列表等“背景与文字色同时翻转”的选中态保持瞬时，避免半透明背景上的对比度空窗。
- i18n：页面文案全部通过 `a.t(key)`；语言切换即时重建本地化下拉选项与窗口标签。i18n 只覆盖 UI 文案，CLI、日志、错误与代码注释统一英文。
- About：`ui.Options.Version` 由 `main.go` 的 `version` 传入；`settingsAboutView` 只读展示版本与 `RepositoryURL`（`myui.Link` 打开系统浏览器）。构建配置不得覆盖该值。

## 10. 错误处理与可观测性

| 场景 | 行为 |
|---|---|
| Framer 候选帧失败 | 只丢弃该 STX，逐字节重同步；累计 `Resyncs`/`DiscardedBytes`；一条汇总 Warn |
| Parser 失败 | 不入库、不关连接；`ParseFailures++`；限速 Warn（含 Payload HEX） |
| 队列满 | Receiver 阻塞；关闭阶段用 `PushBlocking` |
| 写库失败 | 3 次尝试；仍失败整组丢弃、Error 日志、`DroppedRecords++`、待确认告警 |
| 轮转失败 | 继续写旧文件；Error 日志 + 待确认告警；下个批次边界重试 |
| 读取空闲超时 | 关闭连接，`IdleTimeouts++`，不计入 `ConnErrors` |
| Rawlog pending 溢出 | 丢弃新原始记录，恢复后限速汇总告警；不影响入库 |
| 配置非法 | 回退默认并记录告警；启动时统一回写 |
| 历史库迁移失败 | 记录日志、不写标记，下次启动重试 |
| PLC 读写失败 | 数据错误只记去重 Warn 与行状态；连接级错误转 error 态并取消轮询器，重连恢复 |
| PLC 浏览引用类型失败 | 部分失败仍返回可用树；全部失败返回错误（不显示为「空」） |
| UI 保存被阻止 | 非法名称/重复目标/校验失败时显示原因、不落盘、不自动重试；下次编辑重新触发 |

Dashboard 与状态栏是主要观测面；应用日志是事实来源。

## 11. 测试架构

- 每个包内 `_test.go` 测试私有函数与边界；`tests/` 放跨包端到端测试。
- 关键测试辅助：
  - `internal/protocols/protocol_a/testhelpers_test.go`：构造帧；
  - `internal/app/lock_test.go`：单实例锁；
  - `internal/ui/mygo_verify_test.go`：无窗口 UI 能力验证；
  - `internal/ui/view_test.go`：七页渲染与交互（含 `variables_test.go` 的 Variables 页交互）；
  - `internal/ui/motion_test.go`：动效触发与收敛（冻结时钟下 `Advance` 到稳定）；`layout_width_test.go`/`table_layout_test.go`/`sqlfieldorder_test.go`：宽屏布局与字段排序；
  - `internal/plc/`：地址/值解析、Manager 状态与日志、`isConnErr`；`opcua_e2e_test.go` 需 `PLC_E2E=1` + gopcua node_server；
  - `tests/integration_test.go`、`tests/phase23_test.go`：真实 TCP → SQLite 端到端。
- 测试命令：`go test -p 1 ./...`（GoReleaser 的 before hook 也使用 `-p 1`，规避 Windows 链接器并发启动子进程的偶发冲突）。

## 12. 构建与发布

`.goreleaser.yaml`（v2）负责本地快照与 CI 发布：

1. `before.hooks`：`go test -p 1 ./...` → `go run ./scripts/winres -arch amd64` → `go build ./...` → `go run ./scripts/checkicon` → `upx --version`；
2. `builds`：windows/amd64、linux/amd64、darwin/arm64，统一 `CGO_ENABLED=0`、`-trimpath`、`-s -w`；Windows 加 `-H windowsgui`；不设置任何 `-X main.version` 覆盖，应用版本始终来自 `main.go`；
3. `builds.hooks.post`：`upx --best`（macOS 加 `--force-macos`）；
4. `archives`：Windows `zip`，Linux/macOS `tar.gz`；`checksum` 生成 `<project>_<version>_checksums.txt`；
5. `release`：发布到 GitHub Releases（`draft: false`、`prerelease: auto`；changelog 关闭）。

GitHub Actions `.github/workflows/release.yml`：push `main` 后读取 `main.go` 的 `version`；已有 `v<version>` Release 则跳过，否则创建标签并运行 `goreleaser release --clean`。标签由版本派生，不是版本来源。

产物目录：`dist/windows-amd64_windows_amd64_v1/`、`dist/linux-amd64_linux_amd64_v1/`、`dist/darwin-arm64_darwin_arm64_v8.0/`（`build` 模式为二进制；`release` 模式额外在 `dist/` 生成归档与校验和）。

## 13. 扩展点

| 需求 | 改动位置 |
|---|---|
| 新增协议 | 新建协议包 + `init()` 注册 + `protocols/all` 空白导入 + `protocols/docs` 文档 |
| 新增语言 | `internal/i18n/locales/<code>.json`（复制 `en.json` 并翻译） |
| 新增主题色 | `internal/ui/appearance.go` 的 `themeColors` + 语言包文案 |
| 新增配置项 | `internal/config/config.go`（结构/默认/规范化/版本迁移）+ `ui` Settings + `Backend.Settings/SaveSettings` |
| 新增 UI 页面 | `internal/ui/app.go` 页面枚举/导航 + 新 `*View` 文件 + `Controller` 方法（如需） |
| 新增 SQL 能力 | `internal/ui/sqlexplorer.go` / `sql*.go` + `Backend` 查询方法 |
| 新增 PLC 协议支持 | `internal/plc` 实现 `Connection`（并发安全 Read/Write/Close；浏览另实现 `Browse/NodeType`）+ `dial()` 分支 + `config.VarTypes(protocol)` 类型集合 |
| 新增数据库迁移 | 协议 `schema.go` + `storage.DataFormatVersion` 递增（如需改写既有文件） |

## 14. 已知约束与风险

- **mygo / Onevra 版本升级**：当前锁定 `mygo v0.11.1` + `onevra/source v0.2026.19`。两者仍在快速迭代（mygo 1.0 仅有 beta），升级必须跑 `internal/ui` 全量测试并复验无窗口能力、Shell 内置控件的本地化与表格/列表行为；1.0 待 Onevra 适配后再评估。Onevra 内置控件文案由 `Context.Locale()` 驱动，应用语言经 `App.SyncLocale`（`mygo.App.SetLocale`）同步。
- **MyGo 0.11.1 表格 Frozen 与弹性列不可共存**：`TableColumn.Frozen` 与 `Width: 0`（共享剩余宽度）的列同时出现时，`tableGeometry` 返回空的列起点却仍给前导 Frozen 列定位，布局阶段越界 panic。Log Viewer 的 Message 列依赖 `Width: 0` 铺满宽度，因此该表不使用 Frozen；SQL 结果表全部列都有宽度，可正常冻结首列。升级 MyGo 后先确认此缺陷是否修复，再决定是否给日志表恢复冻结时间列。
- **Windows 文件锁**：旧库文件在 UI 只读连接持有时可能阻塞 checkpoint/删除；`checkpointRetry` 与 `closeWithRetry` 只能缓解，不能完全消除。
- **重同步误帧**：垃圾数据或 Description 中恰好形成合法帧时可能产生误帧；被丢弃的失败帧无法追溯（原始 HEX 不入库）。
- **背压传导**：队列满会阻塞 Receiver，进而收缩 TCP 接收窗口；设备端需具备缓冲/重发能力。
- **断电/崩溃边界**：`synchronous=NORMAL` 与内存队列决定最近数据可能丢失；数据库文件不会损坏。
- **单实例限制**：同一数据目录只允许一个进程；调试多实例需 `-no-lock`（不推荐写同一目录）。
- **PLC 连接不自动重连**：与 TCP Client 的自动退避不同，PLC 连接进入 error 态后轮询停止，需在 Variables 页显式重连——避免向死连接持续重试。

## 15. 相关文档

- [requirements.md](requirements.md)：完整需求、默认值与验收口径。
- [protocols/csv_ascii.md](protocols/csv_ascii.md)：Protocol_CSV_ASCII 规范、存储与迁移。
- [roadmap.md](roadmap.md)：阶段状态与后续计划。
- [agent.md](agent.md)：面向开发者/AI 代理的工程指南与改动食谱。
