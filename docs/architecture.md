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
│  Settings · 底部状态栏 · 侧边栏（Onevra Shell）                      │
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

## 2. 代码布局

```text
.
├── main.go                         # 入口：默认启动 UI；-headless 只跑采集器
├── cmd/simclient/                  # 模拟设备端（Protocol_CSV_ASCII、粘包/垃圾/异常帧）
├── internal/
│   ├── app/                        # 组装、Start/Stop、配置写入口、单实例锁
│   ├── autostart/                  # 开机自启（Windows HKCU Run；其他平台 stub）
│   ├── config/                     # config.json 结构、校验、目录布局、常用查询
│   ├── i18n/                       # 语言包注册表、文案查找、键/占位符校验
│   ├── logging/                    # slog 按天文件 + 限速器
│   ├── pipeline/                   # 中央队列、批量 Writer、告警
│   ├── plugin/                     # ProtocolPlugin/Framer 接口、注册表、帧基础设施、文本转义
│   ├── protocols/
│   │   ├── all/                    # 空白导入内置协议（编译期注册）
│   │   ├── docs/                   # 协议说明 Markdown（Protocols 页，中英）
│   │   └── protocol_a/             # Protocol_CSV_ASCII 帧/解析/schema/写入/迁移
│   ├── rawlog/                     # 原始报文 Hub、格式化、logs_*.log 轮转写入
│   ├── stats/                      # 原子计数与平滑速率
│   ├── storage/                    # SQLite 连接、PRAGMA、文件扫描、轮转、cron、迁移
│   ├── tcp/                        # Manager、Server、Client、通用 Receiver
│   └── ui/                         # mygo UI：外壳、六个页面、Controller/Backend、SQL 组件
├── scripts/
│   ├── winres/                     # icon.png → rsrc_windows_<arch>.syso
│   └── checkicon/                  # 校验内嵌图标与根目录 icon.png 一致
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
  → COUNT(*) 子查询 → SELECT ... LIMIT/OFFSET
  → 结果字符串矩阵 → UI 线程 Table 渲染
```

- 每次查询带 SQL 超时（默认 30s），COUNT 与数据查询共享同一 Context。
- 单页行数上限 5000，并受 Settings `sql_explorer.max_rows` 进一步收窄。
- 数据库文件名只允许基名（防止路径穿越）；打开前检查文件存在。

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
    SaveQuery(...) error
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
- `connections.go` 负责连接校验、默认值、种子连接、ID 生成；`queries.go` 负责常用查询校验/排序/去重。

### 5.9 `internal/i18n`

- `locales/*.json` 通过 `go:embed` 嵌入；`catalog.go` 以英文包为基准校验键集合与 `fmt` 占位符。
- 语言码规范化（小写、`-` 分隔、剥离子标签）；默认/基准 `en`，内置 `zh` 翻译。
- `T(code, key)` 按「当前语言 → en → key」回退。

### 5.10 `internal/ui`

- `app.go`：页面枚举、侧边栏/标题/状态栏、Dashboard 刷新节拍、Toast、窗口图标、语言热切换。
- `backend.go`：`Controller` 实现、只读 SQL 连接 LRU、配置读写、开机自启。
- `controller.go`：UI 与后台的接口与 DTO。
- `appearance.go`：主题色调色板推导、明暗模式、字体/字重/行高/密度。
- 页面文件：`dashboard.go`、`connections.go`、`logviewer.go`、`sqlexplorer.go`、`settings.go`、`protocols.go`；`settings.go` 内含通用 / 采集与存储 / SQL / 外观 / 关于五个分类，关于页展示版本与仓库链接。
- SQL 子组件：`sqlfields.go`（字段多选）、`sqlstatement.go`（语句构建/解析）、`sqlcomplete.go`（补全）、`sqlfilter.go`（高级条件）、`sqlpicker.go`（排序面板）、`sqlqueries.go`（保存/加载）、`sqlexport.go`（CSV/XLSX/JSON/Markdown）。
- 通用控件与格式化：`widgets.go`、`dataview.go`。
- 无窗口测试：`mygo_verify_test.go` 验证虚拟列表、剪贴板、多行输入（含输入法）；`view_test.go` 渲染六个页面与 Settings 的 About 版本/仓库链接。

UI 状态只在 UI 线程读写；后台回调通过 `runUI`（`window.Update`）回到 UI 线程，并在停止后丢弃迟到结果。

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

- 外壳：`sidebar.NewShell`，左侧导航 + 顶部标题 + 主内容 + 底部状态栏；窗口最小 1100×640，主内容最大宽度 1280。
- 页面状态集中在 `ui.App` 的 `dash/conn/logs/sql/proto/set` 结构体，所有字段只在 UI 线程访问。
- 数据刷新：
  - Dashboard/状态栏：500ms 节流，`c.After` 续约；
  - Log Viewer：200ms 轮询增量；
  - SQL：250ms 心跳驱动自动刷新与去抖查询；
  - 最小化时 mygo 持帧，轮询暂停；恢复后首帧立即补一次。
- 外观：`Theme` 回调每帧执行，主题色/字体/密度叠加在 Onevra 基础主题上；明暗模式通过 `mygo.Theme.SetSource` 影响原生 chrome。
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

Dashboard 与状态栏是主要观测面；应用日志是事实来源。

## 11. 测试架构

- 每个包内 `_test.go` 测试私有函数与边界；`tests/` 放跨包端到端测试。
- 关键测试辅助：
  - `internal/protocols/protocol_a/testhelpers_test.go`：构造帧；
  - `internal/app/lock_test.go`：单实例锁；
  - `internal/ui/mygo_verify_test.go`：无窗口 UI 能力验证；
  - `internal/ui/view_test.go`：六页渲染与交互；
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
| 新增数据库迁移 | 协议 `schema.go` + `storage.DataFormatVersion` 递增（如需改写既有文件） |

## 14. 已知约束与风险

- **mygo 仍为 0.x**：API 可能变化；升级需跑 `internal/ui` 全量测试并重新验证无窗口能力。
- **Windows 文件锁**：旧库文件在 UI 只读连接持有时可能阻塞 checkpoint/删除；`checkpointRetry` 与 `closeWithRetry` 只能缓解，不能完全消除。
- **重同步误帧**：垃圾数据或 Description 中恰好形成合法帧时可能产生误帧；被丢弃的失败帧无法追溯（原始 HEX 不入库）。
- **背压传导**：队列满会阻塞 Receiver，进而收缩 TCP 接收窗口；设备端需具备缓冲/重发能力。
- **断电/崩溃边界**：`synchronous=NORMAL` 与内存队列决定最近数据可能丢失；数据库文件不会损坏。
- **单实例限制**：同一数据目录只允许一个进程；调试多实例需 `-no-lock`（不推荐写同一目录）。

## 15. 相关文档

- [requirements.md](requirements.md)：完整需求、默认值与验收口径。
- [protocols/csv_ascii.md](protocols/csv_ascii.md)：Protocol_CSV_ASCII 规范、存储与迁移。
- [roadmap.md](roadmap.md)：阶段状态与后续计划。
- [agent.md](agent.md)：面向开发者/AI 代理的工程指南与改动食谱。
