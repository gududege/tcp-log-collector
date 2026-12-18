# tcp-log-collector 需求说明（Requirements）

> 项目名：`tcp-log-collector`（显示名 **TCP Log Collector**）。
> 仓库：<https://github.com/gududege/tcp-log-collector>。
> 本文档由原 `spec.md` 与 `README.md` 融合而成，并按当前程序实现校准。
> 状态标记：**已实现** = 与本文一致；**部分实现** = 已有主要能力但仍有差异或限制；**规划中** = 尚未实现。
> 架构细节见 [architecture.md](architecture.md)，协议细节见 [protocols/csv_ascii.md](protocols/csv_ascii.md)。

## 1. 项目目标

开发 `tcp-log-collector`（显示名 TCP Log Collector）：一个轻量级 Windows 桌面日志采集程序，用于接收多个远程 TCP Client / Server 发来的日志，按不同协议插件解包解析，批量写入按时间/大小轮转的本地 SQLite 数据库，并提供原生桌面 UI 完成连接管理、原始报文观察与 SQL 查询。

主要面向工业自动化设备、PLC、网关等系统的日志采集与分析。

核心目标：

1. 原生 Windows 桌面 UI，不使用 WebView、Electron 或浏览器界面。
2. 同时管理多个 TCP Server / Client 连接，每个连接独立选择协议插件。
3. 不同协议使用不同解析规则与数据库表结构。
4. 所有连接共用一个中央队列，由唯一的 Writer 串行批量写库并负责文件轮转。
5. 正常情况下不丢日志；所有允许的数据丢弃场景都必须有日志与计数。
6. 架构简单、模块化，新增协议只需增加一个协议包与注册代码。

## 2. 范围与非目标

### 2.1 范围内

- TCP Server 监听与多客户端接入；TCP Client 主动连接与指数退避重连。
- 协议插件的编译期注册、按连接选择、独立 Framer / Parser / Schema / Writer。
- 中央内存队列、按协议分组的批量事务写入、失败重试与丢弃告警。
- SQLite 单文件数据库、WAL、按 cron 与文件大小轮转、历史库自动迁移。
- 桌面 UI：Dashboard、Connections、Log Viewer、SQL Explorer、Protocols、Settings、Variables。
- PLC 变量调试（Variables 页）：S7 与 OPC UA 连接的变量读取/写入、OPC UA 地址空间浏览；独立于采集链路（见 §4.12）。
- 原始 TCP 报文旁路展示与可选的 `logs_*.log` 原始报文日志。
- 配置、连接、常用查询合并为单一 `config.json`，原子写回。
- 界面多语言、主题色、明暗外观、字体与显示偏好。
- 应用内检查、下载并安装签名更新（Windows/Linux 可写便携目录；macOS 纯二进制不支持）。
- 单实例保护、开机自启（Windows 当前用户）、三平台构建。

### 2.2 非目标（当前版本）

- 采集链路不主动向设备发送业务数据；TCP 只接收。Variables 页对 PLC 变量的读写是用户显式触发的独立调试功能（§4.12），不改变采集侧「只接收」的边界。
- 不使用 TLS；不考虑 IPv6 的特殊处理（沿用标准库默认行为）。
- 不支持动态加载协议（不做 WASM）；协议在编译期注册。
- 不提供 SQL 写入口；SQL Explorer 始终只读。
- 不提供跨库文件的联合查询（`ATTACH` 留待后续）。
- 不做按文件的数据保留/自动删除（界面仅展示后续计划）。
- 不追求上亿条记录集中在单个库文件的场景；通过轮转控制单文件规模。
- 不做通用字段映射、StorageProfile 或 ORM；协议插件与表结构绑定。

## 3. 技术栈与约束

| 模块 | 技术 |
|---|---|
| 开发语言 | Go 1.27.3（`go.mod` 锁定） |
| 桌面 UI | `github.com/egoist/mygo v0.11.1`（原生自绘，Direct3D 11，无 WebView） |
| UI 组件与主题 | `github.com/oneo-me/onevra/source v0.2026.19` |
| 数据库 | SQLite（`modernc.org/sqlite v1.61.1`，纯 Go） |
| 数据库访问 | `database/sql` |
| TCP | Go 标准库 `net` |
| PLC S7 | `github.com/robinson/gos7`（ISO-on-TCP；位读 `AGReadMulti`、位写 `AGWriteMulti`、单区读写） |
| PLC OPC UA | `github.com/gopcua/opcua v0.9.1`（SecurityPolicy=None；匿名/用户名认证） |
| 配置 | JSON（单一 `config.json`） |
| 应用日志 | 标准库 `log/slog`，按天写入文件 |
| Cron | 自实现标准 5 段解析（`internal/storage/cron.go`） |
| 并发 | Goroutine + Channel + 原子计数 |
| 系统集成 | `golang.org/x/sys/windows`（单实例锁、开机自启） |

硬性约束：

- **纯 Go、`CGO_ENABLED=0`**：全项目不得引入 cgo；SQLite 使用 `modernc.org/sqlite`。
- 第三方依赖尽量少，版本锁定在 `go.mod`；mygo 为 0.x，必须锁定具体版本。
- 代码保留跨平台能力；Windows 专有实现必须提供其他平台 stub（如开机自启、锁探测）。
- UI 线程不得执行阻塞网络操作或耗时 SQL；后台结果通过 `window.Update` 回到 UI 线程。
- 所有数据库写入（含轮转）只能由 Writer goroutine 执行。
- **只有 UI 文案本地化**：界面文案通过 `internal/i18n` 提供中文 / English（默认 English）；CLI help、日志、错误消息、代码注释、脚本输出统一使用英文。
- **版本号单一来源**：应用版本固定写在 `main.go` 的 `version`（当前 `0.0.7`）；GoReleaser、快照构建与手工构建都不得用 `-X main.version` 覆盖。发布标签 `v<version>` 由 GitHub Actions 从该值派生。

## 4. 功能需求

### 4.1 TCP 连接管理

#### 4.1.1 连接类型

**TCP Server**：在指定本地 IP/端口监听，接受多个远程客户端；每个客户端连接独立运行一个 Receiver goroutine；支持多个 Server 实例同时运行。同一 Server 实例下的所有客户端使用该实例配置的协议。

**TCP Client**：主动连接指定远端 IP/端口，支持多个实例；断开后自动重连，指数退避，倍率固定为 2。

#### 4.1.2 连接配置字段

`config.json → connections.items[]`：

| 字段 | 说明 |
|---|---|
| `id` | 不可变唯一标识，用于配置与日志关联；不参与 `source` |
| `name` | 连接名称，唯一（忽略大小写）；用于 `source` 前缀；禁止 `@`、`:` 与首尾空白；可修改 |
| `type` | `server` / `client` |
| `local_ip` / `local_port` | Server 模式；端口 0 表示系统自动分配 |
| `remote_ip` / `remote_port` | Client 模式 |
| `protocol` | 必选，已注册协议名（当前内置 `Protocol_CSV_ASCII`） |
| `enabled` | 随应用启动时是否自动启动 |
| `reconnect_initial_ms` / `reconnect_max_ms` | Client 重连初始/最大间隔，默认 1000 / 30000 ms |
| `idle_timeout_ms` | 读空闲超时，0 表示关闭；与帧内 5s 超时语义不同 |

补充规则：

- `source` 格式固定为 `connection_name@remote_ip:remote_port`。Server 取对端实际地址，Client 取配置的远端地址；名称为空时回退连接 ID。
- 连接改名只影响之后接收的数据；历史库中的 `source` 保持不变。
- 所有 TCP 连接启用 KeepAlive（30s），用于发现设备断电造成的半开连接。
- 运行中的连接禁止修改/删除；需先停止再编辑并重新启动。
- 首次启动且没有连接配置时，用 `-listen` / `-conn-id` 生成一条默认 Server 连接并写回配置。

#### 4.1.3 连接生命周期

TCP 连接只会因以下原因关闭：

1. I/O 错误或对端关闭；
2. 读空闲超时（`idle_timeout_ms` > 0）；
3. 用户停止；
4. 应用关闭。

**协议错误（解包、重同步、字段解析失败）永远不关闭连接。**

#### 4.1.4 重连

- Client 拨号失败或连接断开后按 `reconnect_initial_ms` 开始退避，每次乘 2，封顶 `reconnect_max_ms`；连接成功后重置为初始值。
- 连接状态：`connecting` / `connected` / `backoff` / `stopped`；Connections 页显示状态、最近错误与下次重连时间。
- 正常断开（EOF）不计入连接错误；真正的读错误、accept 失败、拨号失败计入 `ConnErrors`。
- 读空闲超时单独计入 `IdleTimeouts`，不重复计入 `ConnErrors`。

### 4.2 协议插件体系

#### 4.2.1 设计原则

- 编译期注册、运行时按连接选择；每个协议一个独立 Go 包。
- 每个插件绑定固定表结构，只写自己的表；不引入通用字段映射/ORM。
- 插件不管理 TCP 连接，不创建数据库 Writer。
- Framer 与 Parser 分离：Framer 负责拆包、粘包、重同步；Parser 负责字段解析。

#### 4.2.2 插件契约

```go
type ProtocolPlugin interface {
    Name() string
    NewFramer(cfg FramerConfig) Framer
    Parse(frame []byte, meta RecordMeta) (LogRecord, error)
    InitSchema(ctx context.Context, db *sql.DB) error
    WriteBatch(ctx context.Context, tx *sql.Tx, records []LogRecord) (lastID int64, err error)
    Table() string
}

type Framer interface {
    ReadFrame(r *bufio.Reader) ([]byte, error)
}
```

- `RecordMeta` 携带 `ConnID`、`Source`、`ReceiveTime`，由 Receiver 在帧读取完成时填入。
- `LogRecord` 为接口类型，各协议自有实现。
- 可选能力：
  - `plugin.Hexer`：UI 查看详情时按需查询 HEX；
  - `plugin.FrameFlusher`：连接结束时结算未完成的重同步窗口。
- 注册表校验：插件非空、名称非空且不重复、主表名匹配 `[a-z][a-z0-9_]*`。
- 连接配置中的旧协议名 `protocol_a` 在加载时自动迁移为 `Protocol_CSV_ASCII`。

#### 4.2.3 新增协议

1. 新建 `internal/protocols/<name>` 包，实现 `plugin.ProtocolPlugin`（可选 `Hexer` / `FrameFlusher`）。
2. 包内 `init()` 调用 `plugin.Default.MustRegister(New())`。
3. 在 `internal/protocols/all/all.go` 追加空白导入。
4. 在 `internal/protocols/docs` 增加协议说明 Markdown，并在 `docs.go` 的文件表登记。
5. 重启后可在 Connections 页选择该协议，并在 SQL Explorer 中浏览其主表。

### 4.3 内置协议 Protocol_CSV_ASCII

- 帧格式：`STX + 3 位 ASCII Length + Payload + ETX`，`Length` 包含自身 3 字节与全部 Payload，不含 STX/ETX。
- Payload：`,Event Time,Event Level,Object,Event,Event Description`，共 5 个逗号（1 个前导分隔符 + 4 个字段分隔符）。
- 前四个业务字段非空；Description 可为空，可含逗号、中文、0x02/0x03。
- 以 Length 驱动读取，不搜索 ETX；任何候选帧失败只丢弃 1 个 STX 并逐字节重同步，不关闭连接。
- 帧内读取超时默认 5s，按候选帧失败处理。
- 解析失败帧只记录日志并计数，不写库、不关闭连接。
- 文本字段合法 UTF-8 且无控制字符时原样保存，否则控制字符/非法字节转义为 `\xNN`；原始字节由 `hex_string` 保留。
- 主表 `protocol_csv_ascii`，`schema_meta` 记录插件版本（当前 v5）。

完整协议规范、示例与迁移历史见 [protocols/csv_ascii.md](protocols/csv_ascii.md)。

### 4.4 中央队列与批量写入

| 参数 | 默认值 | 配置键 |
|---|---|---|
| 队列容量 | 10000 | `queue_size` |
| 批量大小 | 500 条 | `batch_size` |
| 批量间隔 | 500 ms | `batch_interval_ms` |
| 写库重试 | 共 3 次尝试，间隔 500 ms | 固定 |
| WAL autocheckpoint | 500 页 | `wal_autocheckpoint` |

要求：

1. 所有 Receiver 共用一个 Channel；队列满时阻塞发送方，形成背压，**队列层不丢弃**。
2. 达到批量大小或距上次 flush（写入尝试，含失败批次）达到批量间隔时触发写入。
3. 同一批次按协议分组，每组一个独立事务；一个协议失败不影响其他协议。
4. 某组事务失败：回滚 → 记录日志 → 同一组最多 3 次尝试 → 仍失败则丢弃整组；记录 Error 日志（协议、条数、`receive_time` 范围、最后错误），累加 `DroppedRecords`，并在 Dashboard 产生需人工确认的告警。
5. 不做逐条二分重试。
6. 每次成功提交后发布 `{文件名, 最后 id, 时间}` 提交通知。
7. 关闭阶段 Receiver 已读出的帧必须继续入队（`PushBlocking`）；Writer 退出后 `Queue.Abort` 解除阻塞，避免关闭卡死。

### 4.5 SQLite 存储与轮转

#### 4.5.1 基本设计

- 使用 WAL 模式；每个库文件都是独立、完整的数据库，包含所有已注册协议的表与 `schema_meta`。
- 主键 `id` 在每个文件内自增，跨文件不唯一；跨文件引用必须同时带文件名。
- Writer 使用独立写连接，`SetMaxOpenConns(1)`；UI 查询使用独立只读连接（`mode=ro` + `query_only=ON`）。
- PRAGMA 通过 DSN 的 `_pragma` 传入，确保每个物理连接生效：`journal_mode=WAL`、`synchronous=NORMAL`、`busy_timeout=5000`、`foreign_keys=ON`、可配置 `wal_autocheckpoint`。
- 避免长时间读事务阻止 WAL checkpoint；只读连接按最近使用时间做 LRU 缓存（最多 8 个文件）。

#### 4.5.2 表结构

```sql
CREATE TABLE IF NOT EXISTS schema_meta (
    plugin  TEXT PRIMARY KEY,
    version INTEGER NOT NULL
);

CREATE TABLE protocol_csv_ascii (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    receive_time TEXT NOT NULL,   -- UTC yyyy-MM-ddThh:mm:ss.fff
    source       TEXT NOT NULL,   -- connection_name@remote_ip:port
    event_time   TEXT,
    event_level  TEXT,
    object       TEXT,
    event        TEXT,
    description  TEXT,
    hex_string   TEXT
);

CREATE INDEX idx_protocol_csv_ascii_receive_time ON protocol_csv_ascii(receive_time);
CREATE INDEX idx_protocol_csv_ascii_event_time  ON protocol_csv_ascii(event_time);
CREATE INDEX idx_protocol_csv_ascii_level       ON protocol_csv_ascii(event_level);
CREATE INDEX idx_protocol_csv_ascii_object      ON protocol_csv_ascii(object);
CREATE INDEX idx_protocol_csv_ascii_event       ON protocol_csv_ascii(event);
CREATE INDEX idx_protocol_csv_ascii_source      ON protocol_csv_ascii(source);
```

- `receive_time` 为 UTC 定长格式 `yyyy-MM-ddThh:mm:ss.fff`（无 `Z`，毫秒前小数点）；SQL 结果原样展示该字符串，Log Viewer 的接收时间按本地时区显示。
- `event_time` 原样保存，不做时区转换与格式校验。
- `hex_string` 保存 Payload（不含 Length/STX/ETX，以 `,` 开头）的大写连续 HEX；不建索引，详情按需查询。
- Description 不建索引，不使用 FTS5。

#### 4.5.3 Schema 迁移

- 插件通过 `schema_meta` 读取版本并升级；迁移在事务内执行，可重复调用。
- 已实现迁移链：v1(v2 列改名) → v2 → v3(HEX 并入主表) → v5(表名 `logs_a` → `protocol_csv_ascii`，毫秒分隔符统一为小数点)。
- 应用启动时、Writer 打开前，批量迁移数据目录下所有 `logs_*.db`；成功后写入 `<data>/.datafmt-7` 标记，避免重复扫描；单个文件失败会记录并在下次启动重试。
- 旧版 Protocol B 已删除；打开旧库时清理 `logs_b` 与对应 `schema_meta` 记录。

#### 4.5.4 文件轮转

触发条件（任一满足）：

| 方式 | 默认 | 说明 |
|---|---|---|
| Cron | `0 0 1 * *`（每月 1 号 0:00，本地时区） | 标准 5 段；支持 `*`、`*/n`、`a-b`、`a-b/n`、逗号列表 |
| 文件大小 | 关闭（0） | 主库 + WAL 总大小达到阈值（MB） |

轮转流程（Writer 在批次边界执行）：

1. 提交当前批次到旧文件；
2. `wal_checkpoint(TRUNCATE)` 并关闭旧文件；
3. 以本地时间创建 `logs_YYYYMMDD_HHMMSS.db`（冲突追加 `_N`）；
4. 应用 PRAGMA，对所有已注册插件执行 `InitSchema`；
5. 后续批次写入新文件。

异常与启动行为：

- 新文件创建/建表失败：重新打开旧文件继续写，记录 Error 日志并产生 Dashboard 告警，下个批次边界重试；checkpoint 与关闭均有短重试。
- 启动时若已有库文件，打开最新的一个继续写；若已跨过 cron 触发时刻或超过大小阈值，则先轮转再写。
- 轮转边界误差不超过一个批量间隔加队列积压量。
- 每次轮转同时更新 `rawlog` 文本日志的轮转调度（与库文件共用 cron/大小阈值）。

#### 4.5.5 读取侧

- SQL Explorer 一次查询一个库文件，默认「跟随当前文件」，轮转后自动切到新文件；可从下拉列表选择历史文件。
- 不提供跨文件 `ATTACH` 查询（后续计划）。
- 数据保留（按文件删除过期库）尚未实现，Settings 中仅有说明占位。

### 4.6 优雅关闭

关闭顺序（`app.Stop`）：

1. 停止接受新连接与 Client 重连；
2. 关闭现有 TCP 连接；
3. 等待所有 Receiver 退出（带 2×30s 看门狗，超时强制 `Queue.Abort` 解除队列阻塞）；
4. 关闭原始报文 Hub（排空 pending 并关闭日志文件）；
5. 关闭中央队列；
6. Writer 排空剩余消息、提交最后一批；
7. 等待 Writer 退出（带 2×30s 超时；超时则跳过最终 checkpoint/关闭，避免 use-after-close）；
8. 对当前库执行 `wal_checkpoint(TRUNCATE)`；
9. 关闭 SQLite；
10. 释放单实例锁与日志文件。

UI 关闭时先在后台执行上述流程，完成后再真正销毁窗口，避免 UI 线程假死。

### 4.7 桌面 UI

UI 基于 mygo + Onevra 侧边栏窗口外壳，侧边栏与标题行同色，设置固定在左下角；最小窗口宽度 1100 DIP。内容宽度按页面区分：Dashboard/Log Viewer/SQL Explorer 随窗口铺满，Connections/Settings/Variables/Protocols 保持 1280 DIP 内容上限（表单与长文可读性）；SQL Explorer 工作区 Card 改为两组与条件框同款的带图标/内联标签复合下拉（可见提示符统一加粗大写：DATABASE / TABLE），右侧加载/保存查询与模式开关；Basic 条件行由 FIELDS / WHERE / ORDER BY 三个带图标与内联标签的复合条件和右侧主查询按钮组成并铺满（ORDER BY 使用较小弹性权重并设宽度上限，最小窗口宽度 1100 DIP 仍保持单行）；顶部两卡输入框、按钮与分段开关统一 36 DIP 高度、垂直居中对齐且左右边缘对齐；Basic 与 Advanced 主「查询」按钮在窗口失焦时保持主题强调色；结果 Card 顶部为标题栏（结果标题、Advanced 结果 tab 与结果摘要：状态点/耗时/列数/行数/页码），底部状态 Card 与结果 Card 分离，单行依次为只读 SQL statement（含复制，Basic 另有编辑按钮）、自动刷新、页面选择器、导出；Advanced 编辑 Card 顶部为工具栏（SQL 编辑器标题、Ctrl+Enter 键帽提示、查询所有/在新页面中查询/主查询按钮），下方为带行号 gutter 的内嵌编辑区；Advanced 与 Basic 弹窗两个 SQL 编辑器均通过 mygo `TextRange` 做主题三色语法高亮（关键字 = 主题强调色加粗、当前表字段 = Success 绿、其余用户输入 = 正文色），不影响光标/选区/补全/换行；仅 Advanced 下编辑 Card 与结果 Card 之间可拖拽调整高度（卡片间保留间距），状态 Card 固定在分隔区下方；Basic 下查询 Card、结果 Card、状态 Card 为固定纵向排布且无结果 tab。其余五个页面沿用同一套工作区视觉语言（`workspace.go`）：扁平面卡、24–40 DIP 主题强调色图标块、加粗弱化小标题、统一控件高度、主题强调色胶囊导航与主按钮、内嵌 well 与状态胶囊。Dashboard 顶部四张指标卡（图标块 + 大号等宽数字），速率卡带基于真实 `ReceivedRate` 在会话内采样的约 2 分钟迷你折线，队列卡带占用进度条（≥80% 转 Warning、≥95% 转 Danger），数据库事实为三列定义栅格，写入统计与协议错误并排两卡，告警卡带行内确认；Connections 左侧为面板头（计数标签 + 强调色「新建连接」）与可选择连接卡（状态胶囊、名称与目标地址、选中强调描边），右侧为按连接 keyed 淡入的编辑区（连接参数卡含内嵌 well、运行时事实卡、远程客户端卡与底部主保存/启动停止/删除/取消操作行）；Log Viewer 工具栏为工作区卡（搜索、暂停/恢复、保存日志、清空、统计胶囊），详情卡顶部为报文头元信息（图标块、来源、时间、DAT/MSG 标签），下方等宽可跨行选择 ASCII/HEX；Variables 标签改为强调色胶囊（保留双击重命名、关闭与新建），连接卡头部为图标块 + 名称/协议标签/目标 + 状态胶囊 + 连接/断开/删除，参数区与变量网格各用内嵌 well，表头与行共用行内边距以保持列对齐；Settings 分类导航改为带图标的强调色胶囊，各分类为带图标小标题的卡片，保存/重新加载为主/次按钮，结果消息为带图标提示条，关于页顶部展示应用图标、名称与版本标签。所有文案由 `internal/i18n` 渲染；所有页面只通过 `ui.Controller` 访问后台。动效只做状态变化的呈现：页面淡入、原位置面板切换淡入、标签与列表选中色过渡、SQL 弹层弹出、实时日志跟随滑行、Dashboard 计数滚动与速率迷你折线/队列占用条、Variables 值变化高亮、交互面颜色渐变；全部使用 mygo 原生 paint-time 动画，无常驻循环、无额外资源，并遵循系统“减少动态效果”设置。

| 页面 | 需求 |
|---|---|
| **Dashboard** | 接收总数、平滑速率（约 2s 时间常数）、活跃连接、队列积压；当前库文件/大小/下次轮转/数据目录/Writer 状态/最后提交；解包重同步、丢弃字节、解析失败、连接错误、空闲超时；写入统计与运行时长；未确认告警区（逐条/全部确认）；500ms 刷新，失焦持续，最小化随帧暂停，恢复立即补一次；界面：四张指标卡（图标块 + 大号等宽数字），速率卡 2 分钟真实采样迷你折线，队列卡占用进度条（≥80% Warning、≥95% Danger），数据库三列定义栅格，写统计与协议错误并排，告警卡逐条/全部确认 |
| **Connections** | 左侧连接列表，右侧编辑表单；名称/类型/协议/本地或远端地址/随应用自启/重连间隔/空闲超时；新建、保存、删除、启动、停止；运行中禁止编辑与删除；Server 显示远程客户端列表与每连接接收统计；Client 显示状态/最近错误/下次重连；界面：左侧连接卡列表（面板头含计数与「新建连接」主按钮，卡片带状态胶囊、名称与目标地址、选中强调描边），右侧按连接淡入的编辑区（参数卡内嵌 well、运行时事实卡、远程客户端卡、底部主保存/次操作行） |
| **Log Viewer** | 原始 TCP 报文 + 连接事件打印器，不做协议解析、不查库；每次 socket Read 一条 DAT（含半包/粘包/垃圾字节），连接建立/断开各一条 MSG；批量缓冲（满 10 条或最久 1s）后进入内存环形缓冲；列表/表格两种视图（表格可调列宽与列顺序）；来源模糊过滤、暂停/恢复、Clear、Write to log、多选右键复制；上方列表 + 下方换行详情；行数上限 50–5000（默认 500，保存立即生效）；统计自 Clear 起累计；界面：工具栏卡（搜索、暂停/恢复、保存日志、清空、统计胶囊），列表行保留 chevron/右键复制，详情卡带报文头元信息（来源/时间/DAT-MSG 标签）与可跨行选择的 ASCII/HEX |
| **SQL Explorer** | dbx 风格只读工作台；顶部工作区 Card 为左侧两组与条件框同款的带图标/内联标签复合下拉（可见提示符为加粗大写 DATABASE / TABLE，无障碍名称仍按语言本地化）、右侧加载/保存查询按钮与 Basic/Advanced 模式开关（顶部两卡输入框、按钮与分段开关统一 36 DIP 高、垂直居中且左右边缘对齐；加载/保存按模式 kind 分开：Basic 与 Advanced 各自独立列表且允许同名各存一份，加载弹层只显示当前模式的查询，删除按 kind+name 生效；Advanced 保存编辑器全部内容，加载仅替换编辑器草稿、不自动执行，等待用户点击查询按钮）；Basic 查询 Card 为同一行的 FIELDS / WHERE / ORDER BY 三个带图标与内联标签的复合条件框（ORDER BY 权重更低并设最大宽度，WHERE 占据更多空间），右侧为主「查询」按钮（条件变更自动防抖查询，不再有重复的刷新按钮；最小窗口宽度 1100 DIP 仍保持单行、控件不溢出；Basic 与 Advanced 主查询按钮在窗口失焦时保持主题强调色）；自动刷新控件在底部状态 Card。SQL statement 位于与结果 Card 分离的底部状态 Card 中以只读内嵌单行框显示（宽度不足末尾省略、悬停 Tooltip 显示完整语句、带复制按钮，Basic 另有编辑按钮）；Basic 下点击状态 Card 的语句或编辑按钮打开多行编辑弹窗（默认按主关键字子句换行、带字段/关键字/操作符补全，按钮为 Cancel / Query in new tab）；弹窗中的修改只在草稿内生效，不实时也不在确认后回写 WHERE/字段/ORDER BY 或 Basic 结果；Query in new tab 将编辑后的语句追加到 Advanced 编辑器末尾（保留已有内容不覆盖，以空行分隔）、切换到 Advanced 并新建结果 tab 查询，Basic 查询条与 Basic 唯一结果保持不变。Advanced 下查询 Card 顶部为工具栏（图标 + 「SQL 编辑器」标题 + Ctrl+Enter 键帽提示，右侧「查询所有」（每条语句各新建一个结果 tab 并激活最后一个）、「在新页面中查询」（当前语句新建结果 tab）、主「查询」（查询当前光标所在语句到当前激活 tab）），下方为内嵌多行 SQL 编辑器（等宽字体、行号 gutter、同款补全与 Tab/Enter 接受；卡片裁剪内容，编辑器按可用高度滚动，聚焦时内嵌框 accent 描边；支持多语句，顶层分号或空行分隔，忽略引号/注释/括号内内容）；Advanced 编辑器与 Basic 编辑弹窗均支持主题三色语法高亮：SQL 关键字 = 主题强调色并加粗，当前表字段（含双引号/表限定形式）= Success 绿，其余用户输入 = 正文色（复用 `sqlStatementKeywords`/`sqlScanTokens`/`sqlColumnByName`，无表元数据时仅高亮关键字；不改动文本、换行与编辑行为）；仅 Advanced 下查询 Card 与结果 Card 之间可拖拽调整高度（双击重置，且两卡之间保留间距）；Basic 下无拖拽分隔、无结果 tab，只显示 Basic 唯一结果。结果 Card 顶部标题栏含结果标题、Advanced 结果 tabs（可横向滚动的柔和 accent 药丸，默认名「表名 + 数字后缀」、双击内联重命名且空名不生效、每个 tab 均可关闭；允许关闭到零个 tab，无 tab 时结果 Card 显示空状态提示、状态 Card 禁用页面选择器/导出且 SQL 为空，点击「查询」自动新建 tab）与结果摘要（状态点或运行 spinner + 耗时/列数/行数/页码），切换 tab 只切换结果/分页/列宽/选区等，不改变 Advanced 编辑器草稿；Basic 结果独立于 Advanced 结果 tabs，Basic 查询不会创建/覆盖/关闭 Advanced tabs，Advanced 下切换文件/表只刷新元数据，不改写 Basic 的 WHERE/字段/SQL，Advanced 查询也不会覆盖 Basic 结果；底部状态 Card 与结果 Card 分离并单行从左到右依次为：只读 SQL statement 内嵌框（含复制按钮，Basic 另有编辑按钮）、自动刷新控件、页面选择器药丸组（LIMIT/翻页/跳页）、导出当前页面结果；Advanced 下 SQL statement 仅显示当前激活 tab 已执行的查询语句快照（不随编辑器草稿变化），点击语句或复制按钮仅复制到剪贴板、不弹窗；Advanced 生成的 tab 保留复制/导出/列宽/冻结/选区，禁用改写 SQL 的隐藏列/排序/筛选；字段下拉可拖动排序（顺序即 SELECT 列顺序，编辑器里手写的列顺序会反向同步到下拉；`SELECT *` 下首次拖动转为显式列清单；触发框与弹层样式同 WHERE / ORDER BY 复合框及快捷弹层一致）；WHERE/ORDER BY 快捷弹窗（WHERE 条件尝试无损扁平解析冗余括号，无法扁平化保持语义的复杂分组回退为空白规则）；多行编辑弹窗与 Advanced 编辑器字段/关键字/操作符补全（按真实光标替换当前词，Tab/Enter 接受，确认后光标停在词尾；Advanced 编辑区 Ctrl+Enter 执行）；默认 `ORDER BY id DESC`、LIMIT 100（1–5000）；COUNT + LIMIT/OFFSET 分页；刷新/自动刷新保持列顺序；保存/加载常用查询（按 kind=basic/advanced 分开存储与展示、名称在各自 kind 内唯一且允许跨 kind 同名；旧配置无 kind 默认迁移为 basic；加载按 kind 判断并切换到对应模式执行，Advanced 保存全部草稿、加载仅替换草稿并等待用户查询；加载弹层每条查询带删除按钮，删除前二次确认）；导出 CSV/XLSX/JSON/Markdown（状态 Card 的导出按钮导出当前页全部列）；SQL 工作区（当前模式、Basic 条件含文件/表/字段选择与顺序/WHERE/ORDER BY/LIMIT、Advanced 编辑器草稿）持久化到 `config.json → sql_session`，重启恢复但不保存查询结果、分页、选区或结果 tabs，自动刷新间隔不持久化；自动刷新（关闭/2s/5s/10s/30s/60s/300s/自定义，位于底部状态 Card，最小化暂停；Basic 刷新当前 Basic 第一页，Advanced 刷新当前激活 tab 第一页，运行中/深页/无 tab 跳过）；结果原生表格可调列宽/列顺序。结果表为 Excel 风格：数据行紧凑行高以减少竖向 padding、斑马纹为中性浅色（不使用 accent 着色）、最左 `#` 全局行号列（点击选整行、点表头选整页，宽度随本页最大行号位数自动，不可拖）、表头单行显示主键钥匙/普通 `#` 图标、列名、列类型（紧跟列名一个空格）与右端菜单按钮；点列头选中整列（Shift 连续扩选，只高亮该列），拖动列头重排并回写 SELECT 顺序；列宽按整条表头测量（默认宽度 = 最小宽度 = max(80, 整条表头宽度)，标题永不被裁），表头竖线即列边界、可直接拖动改宽；可冻结前若干列，列间有竖直分隔线；全选表格后双击任一数据列分隔线，所有列按本页各列数据最大宽度自适应；表头/单元格/行号右键菜单：隐藏列、冻结/取消冻结、升序/降序排序、按单元格值筛选（无顶层 OR 时直接追加 AND；含顶层 OR 时先括号包裹旧条件再追加 AND），以及按格式复制/导出单元格、整行、整列、框选区域或整页（均带表头，复制支持 TSV） |
| **Protocols** | 按已注册协议分 tab，只读渲染内嵌协议说明 Markdown；文档语言随界面语言切换 |
| **Variables** | PLC 变量调试：浏览器式 tab 条（双击重命名、× 关闭带确认、+ 新建；空配置不自动建 tab）；连接卡片（S7/OPC UA 参数表单、已连接锁定、名称/目标内联查重、连接/断开/删除）；变量网格（名称/地址/类型/周期/当前值/写值/读/写/删除，S7 地址实时校验，OPC UA 浏览弹窗）；详见 §4.12；界面：强调色胶囊标签（双击重命名、关闭、新建），连接卡（图标块、名称/协议标签/目标、状态胶囊、连接/断开/删除、内嵌参数 well），变量网格与表头共用内嵌 well 与行内边距 |
| **Settings** | 五个分类：通用（语言即时生效、开机自启、数据保留说明）；采集与存储（队列/批量/WAL、轮转 cron 与大小阈值、日志级别与保留天数、Log Viewer 行数）；SQL（超时与最大行数）；外观（主题色、明暗模式、字体族/字号/粗细/行高、密度、斑马纹、表格视图、等宽数字、状态栏模式，均即时生效）；关于（只读展示应用版本与仓库链接）；界面：带图标强调色胶囊标签导航、带图标小标题的分类卡、主保存/次重新加载按钮与带图标结果提示条，关于页含应用图标、名称与版本标签 |

生效时机：轮转参数、Log Viewer 行数、外观与语言保存后立即生效；队列/批量/SQL 参数在下一次查询或重启后生效；日志级别与保留天数需重启进程。

全局状态栏显示采集器状态、TCP 连接统计（或紧凑模式下的活跃数）、队列积压与当前库文件。

#### 4.7.1 界面多语言

- `internal/i18n/locales/*.json` 是语言清单与文案的单一数据源，`go:embed` 编译进二进制。
- 当前内置 `en`（默认、基准）与 `zh`；新增语言只需增加译文文件，语言选项、配置校验与查找自动适配。
- 语言值非法/未知时回退 `en`；文案缺失按「当前语言 → en → key」回退。
- 各语言包键集合与 `fmt` 占位符必须与英文基准一致，启动时校验并记录告警。
- i18n 只覆盖 UI 文案；CLI、应用日志、内部错误与代码注释不参与本地化。

#### 4.7.2 外观

- 内置主题色：默认（Onevra 橙）、蓝、青、绿、紫、玫红、橙、石板灰；每个主题色带完整亮/暗调色板。
- 外观模式：跟随系统 / 浅色（默认）/ 深色，热切换并影响原生窗口 chrome。
- 字体族、字号、字重（默认/400/500/600/700）、行高倍数（1.0–2.0）热切换。
- 密度、斑马纹、表格视图、等宽数字、状态栏模式为纯显示偏好，即时生效。

#### 4.7.3 版本、About 与应用内更新

- `main.go` 定义包级变量 `version`（当前 `0.0.7`），是所有构建方式的唯一版本来源；本地 `go build`、GoReleaser 快照与 CI 标签构建都直接使用该值，构建配置不得覆盖。启动 UI 前调用 `mygo.App.SetVersion(version)`，供更新器比较版本。
- Settings → About 展示 `TCP Log Collector`、当前版本与仓库链接 <https://github.com/gududege/tcp-log-collector>；点击链接用系统默认浏览器打开。
- About 的「更新」区提供 **Stable**（默认）/ **Test** 更新通道，选择持久化到 `config.json → update_channel`（旧值 `beta` 归一化为 `test`）：
  - Stable：跳过 draft、GitHub 标记为 prerelease 的 Release，以及版本号（tag）含 `alpha` / `beta` / `nightly` 的 Release；
  - Test：接受所有非 draft Release（含 alpha/beta/nightly/prerelease）；筛选后按 `published_at`（缺失时用 `created_at`）取最新的、带本平台 `update-<os>-<arch>.json` 资产的 Release，再与其签名 manifest 的版本和当前版本比较。
- **启动时自动检查一次**：失败（网络、GitHub 限流等）静默忽略，不显示错误也不弹窗；当前通道发现新版本时弹窗询问是否更新，确认后跳到 Settings → About 并开始下载安装，取消则保留更新信息供 About 稍后处理。
- About 的「更新」区可手动检查应用内更新：
  - 点击「检查更新」按当前通道筛选 Release、取按时间最新的、带本平台 manifest 的 Release，再与其签名 manifest 的版本和当前版本比较；「最新版本」显示该 Release 的版本（即使当前已是最新）；手动检查失败显示可读错误；
  - 发现新版本后点击「下载并安装」，由 `mygo.Updater.Install` 下载归档、校验 Ed25519 签名（对归档 SHA-256）、在程序目录旁暂存并替换文件；`data/` 等非安装文件保留；
  - 安装后显示「立即重启」，由 `mygo.App.Relaunch` 在退出后启动新版本；不重启则下次启动生效；
  - 安装失败、检查失败、断网均显示可读错误；不可自更新时（开发构建、程序目录不可写、macOS 纯二进制）显示说明并保留仓库链接。
- 更新由 mygo 内建更新器负责，签名清单与归档由 CI 的 `scripts/updatepack` 生成；公钥通过 `-X` 链接进二进制，私钥只存在于 CI Secret。私钥丢失后已安装客户端无法再自动更新，必须备份。
- 仅支持可写便携目录下的 Windows/Linux 构建；macOS 产物是纯二进制而非 `.app` bundle，不能自更新。首个带更新能力的版本之前的用户需手动更新一次。
- 不启用 mygo 插件的后台每日检查与更新窗口，不新增 `updater.json`；启动时只做一次静默自动检查，之后由 About 页按钮手动检查。
- GitHub Actions `.github/workflows/release.yml` 在 push `main` 后检查 `v<version>` Release；不存在则创建标签、运行 `goreleaser release --clean`，再生成并上传签名更新归档/清单；已存在则跳过。缺少更新签名密钥时工作流明确失败。
- 版本号不参与配置持久化，也不改变任何采集/存储行为；更新链路不经过 Controller、中央队列或 SQLite。

#### 4.7.4 UI 线程约束

- 日志查询、SQL 查询、连接启停、保存查询、导出等均在后台 goroutine 执行，结果通过 `window.Update` 回到 UI 线程。
- 关闭后到达的后台结果必须丢弃，避免访问已销毁窗口。
- 最小化时随帧暂停轮询；恢复窗口后立即补拉/补查一次。

### 4.8 配置与数据目录

#### 4.8.1 固定目录

数据根目录固定为**可执行文件所在目录下的 `data`**，不提供修改入口；从任意工作目录或快捷方式启动都指向同一处。

| 路径 | 说明 |
|---|---|
| `<程序目录>/data/config.json` | 唯一配置文件：设置 + 连接 + 常用查询 + PLC 变量 + SQL 工作区 |
| `<程序目录>/data/app-logs/app_YYYYMMDD.log` | 应用日志，按本地日期每天一个文件，默认保留 14 天 |
| `<程序目录>/data/logs/logs_YYYYMMDD_HHMMSS.db` | SQLite 库文件 |
| `<程序目录>/data/logs/logs_YYYYMMDD_HHMMSS.log` | Log Viewer 原始报文日志（Write to log） |
| `<程序目录>/data/.lock` | 单实例锁 |
| `<程序目录>/data/.datafmt-7` | 历史库格式迁移标记 |

> 程序安装在 `Program Files` 等不可写位置时，请使用便携部署；`data` 目录随可执行文件。

应用内更新还会在程序目录（不在 `data` 下）写入 `.mygo-files`（当前版本安装的文件清单）与更新期间的 `.mygo-update-*` 临时目录；`data` 不参与更新替换。程序目录必须可写，否则 `mygo.Updater.Enabled()` 为假，About 显示不可自更新。

旧版本位于 `%AppData%\tcp-log-collector` 的 `app.json` / `connections.json` / `queries.db` 与旧 `data` 目录不会被读取，也不会被删除。

#### 4.8.2 config.json

- 单一文档同时保存设置、外观/显示偏好、连接列表与常用查询；任何界面修改都立即原子写回（临时文件 + rename）。
- 所有写入共用一个加锁入口（`saveMu`），避免设置、连接、查询互相覆盖。
- `version` 当前为 4；低于 2 时启动补齐 v2 新增显示字段，低于 4 时启动回写升级并记录升级告警；`sql_session` 缺省时不写入配置（omitempty，读取时默认未保存）；启动规范化时 `saved_queries` 的空/非法 `kind` 迁移为 `basic` 并回写，后续每次规范化也会修正非法 `kind`。
- 非法/零值配置回退默认值并记录告警；启动时统一回写一次修正结果。
- `update_channel` 保存更新通道：`stable`（默认）或 `test`；大小写/空白归一化，旧值 `beta` 归一化为 `test`，非法值回退 `stable`。
- `saved_queries` 每项含 `name`、`sql`、`kind`（`basic`/`advanced`）；名称去首尾空白、≤100 字符、在同一 `kind` 内大小写不敏感唯一（允许跨 kind 同名）；空/非法 `kind` 规范化回退为 `basic` 并告警；SQL 不能为空；重复保存返回错误且不覆盖；列表按 kind（basic 在前）再按名称排序。
- 配置加载后先校验再落盘，非法配置（含首次种子）不持久化，避免每次启动重复失败。
- `variables` 段保存 Variables 页的 PLC 变量配置（`tabs → connections → variables`，含 OPC UA 认证信息，密码为明文存储的既定决策）；结构、校验与唯一性规则见 §4.12。启动只加载定义、不自动连接。
- `sql_session` 段保存 SQL Explorer 当前工作区：`mode`（`basic`/`advanced`）、`basic`（`file` 为空表示跟随当前文件，另有 `table`、`select_all`、`fields`、`field_order`、`where`、`order_by`、`limit`）与 `advance.draft`。不保存查询结果、分页、选区、列宽或结果 tabs，也不保存自动刷新间隔；条件/草稿变更经短防抖后台写回，所有保存经单一 FIFO 队列串行化，离开 SQL 页面或退出前 flush 并等待最新快照写入完成；模式/limit/字段列表做规范化回退。

配置示例见 [README](../README.md#配置) 与代码 `internal/config/config.go`。

#### 4.8.3 命令行参数

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-listen` | `127.0.0.1:9000` | 首次启动生成默认 Server 连接时的监听地址 |
| `-conn-id` | `server-1` | 首次启动默认连接 ID |
| `-no-lock` | `false` | 跳过单实例锁（仅调试） |
| `-console` | `true` | 同时输出日志到控制台 |
| `-headless` | `false` | 不启动 UI，仅运行采集器 |

### 4.9 应用日志

- 使用标准库 `slog`，按本地日期写入 `data/app-logs/app_YYYYMMDD.log`，只按天轮转、不按大小。
- 保留天数可配置（默认 14），启动时清理过期文件。
- 解包重同步、解析失败、写库失败、轮转事件、配置修正等必须写入应用日志。
- PLC 链路事件必须写入应用日志：连接成功/失败/断开、变量写入（含写入值）、读/写失败（按错误消息去重限流）。
- 错误日志限速：协议错误默认每秒最多 10 条，超过部分合并为汇总（计数不受限速影响）。

### 4.10 原始报文日志（Write to log）

- Log Viewer 勾选后，DAT/MSG 记录以与页面相同的格式写入 `data/logs/logs_*.log`：
  - DAT 两行：`{时间} {source} DAT ---> <{字节数}> {ASCII}` + `[{HEX}]`；
  - MSG 单行：`{时间} {source} MSG TCP connection to {source} opened!/closed!`。
- 时间格式为本地时间 `yyyy-MM-ddThh:mm:ss.fff`，ASCII 中非打印字符显示为 `.`，HEX 为大写、空格分隔。
- 与数据库文件共用 cron/大小轮转规则；文件名冲突追加 `_N`；勾选状态持久化到 `config.json`。
- Hub 的 pending 缓存上限 8192 条，下游持续阻塞时丢弃新记录并在恢复后汇总告警；文件写入失败按限速记录日志。

### 4.11 单实例与开机自启

- 单实例锁：`data/.lock` 以 `O_CREATE|O_EXCL` 创建并写入 PID 与加锁时间；已存在时探测持有进程是否存活（Windows 使用 `OpenProcess` + 进程创建时间排除 PID 复用），过期锁自动清理。
- 开机自启：Windows 写当前用户 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`；其他平台返回不支持。设置页切换即时生效。

### 4.12 Variables（PLC 变量调试）

独立于采集链路的调试页面：通过 S7 或 OPC UA 连接 PLC，读取/写入内部变量。不经中央队列、不写 SQLite；连接永不自动建立，只有显式点击「连接」才拨号，重启后全部处于未连接状态。

#### 4.12.1 数据模型与持久化

- 配置位于 `config.json → variables`（`version: 1`）：`tabs[] → connections[] → variables[]`。
- 连接字段：`id`、`name`（跨所有 tab 唯一，忽略大小写）、`protocol`（`s7`/`opcua`）、`s7{ip,plc_type,rack,slot}`、`opcua{endpoint,security_policy,security_mode,auth,username,password}`、`variables[]`。
- 变量字段：`id`、`name`（连接内唯一）、`address`、`type`、`interval_ms`。
- OPC UA 用户名/密码**明文**存储于 config.json（本地工具的既定决策）；`security_policy`/`security_mode` 仅支持 `None`，字段保留以便后续扩展。
- 保存路径：UI 编辑 → 800ms 防抖（结构性变更立即保存）→ `SaveVariableTabs`（Normalize → 严格 Validate → 原子写盘 → 同步 PLC Manager：被删除的连接停止、存活连接刷新变量与轮询器）。切换页面/退出应用时同步 flush，避免防抖窗口内的编辑丢失。
- 屏幕上仍有非法名称（空/重名）或文档校验失败（如目标重复）时**阻止保存**并显示原因，不做自动重试；下次编辑重新触发。
- 空配置不自动创建默认 tab：首个 tab 由用户点击「+ 新建 Tab」创建；加载 Normalize 会修复手工编辑造成的空/重名（tab 名、连接名、变量名、类型白名单、负周期）。

#### 4.12.2 数据类型与取值

| 协议 | 数据类型 |
|---|---|
| S7 | bool、byte、usint、word、uint、int、dword、udint、dint、real |
| OPC UA | bool、sbyte、byte、int16、uint16、int32、uint32、int64、uint64、real、double、string |

- bool 显示为 TRUE/FALSE；写入接受 TRUE/FALSE/YES/NO/1/0（大小写不敏感）。
- 整数默认十进制；`16#` 前缀为十六进制（超出有符号范围时按位宽回绕，如 16#FFFF 对 int 即 -1）；`_` 可作数字分隔符；无符号类型不接受负号。
- Real/Double 为十进制小数。
- 读取值按配置类型格式化；服务器放宽的类型（如 Int32 交付 Int）在目标范围内收敛，超出范围报错并计入行状态。

#### 4.12.3 连接与地址

- **S7**：IP + PLC 类型预设（200 Smart→rack 0/slot 1、300→0/2、1200/1500→0/0、custom 手输）+ rack/slot。
- **OPC UA**：endpoint 由协议前缀下拉（`opc.tcp://`、`http://`、`https://`）+ `IP:port`（允许主机名）组成；认证为匿名或用户名/密码。
- 唯一性：协议 + 目标（S7 IP/rack/slot 或 endpoint，主机大小写不敏感）跨所有 tab 全局唯一；创建与编辑均有内联查重，重复目标阻止保存。
- 已连接（connected）时参数只读（连接名除外）；connecting/error 保持可编辑，下次连接按新参数重拨。
- S7 地址（实时校验）：`I/Q/M<byte>.<bit>` 与 `DB<n>.DBX<byte>.<bit>`（bool，位号 0..7）；`IB/QB/MB/DBn.DBB`（1 字节）；`IW/QW/MW/DBn.DBW`（2 字节）；`ID/QD/MD/DBn.DBD`（4 字节，real 同宽）。地址宽度必须与类型匹配；DB 号 1..65535。
- S7 读写编解码：大端；位读走 `AGReadMulti`（字节偏移与位号分开编码），位写走 `AGWriteMulti`（start = byte*8 + bit）；其余按 1/2/4 字节单区读写。gos7 的 Multi 请求对被 PLC 拒绝的单个 item 只写 `item.Error`（返回 err 为 nil），实现必须检查，否则拒绝会被当成静默 FALSE/静默成功。

#### 4.12.4 读取与写入

- 每变量「周期（秒）」支持小数（如 0.5），范围 0–86400；0 = 仅手动读。>0 且已连接时由独立 poller goroutine 周期读取，读取按钮变为 暂停/恢复 切换。
- 手动读取与写入均在后台执行；写入先本地解析（非法草稿禁用写入按钮），成功后记应用日志（含写入值）并回读；行尾状态列显示最近一次读/写结果（失败悬停显示错误），值列保留最近一次成功读取的值。
- 连接级错误（网络断开、会话/安全通道失效、超时等，按关键字分类）使连接进入 error 态并**取消该连接全部轮询器**（避免按周期持续敲死连接）；恢复路径为显式重连，或进行中的读取成功时自动重启轮询。数据级错误（地址非法、类型不符）不影响连接状态，仅记录行错误。
- 应用日志事件：`PLC connected` / `PLC connection failed` / `PLC disconnected` / `PLC connect aborted` / `PLC variable written`（含地址、类型、写入值）/ `PLC read failed` / `PLC write failed`（按错误消息去重，不刷屏）。

#### 4.12.5 OPC UA 地址空间浏览

- 变量行的「浏览」打开模态：懒加载地址空间树（根为 Objects，i=85），展开时浏览一层；双击/单击行可展开并选中。
- 浏览实现：一次 Browse 请求同时下发 `HasComponent`/`Organizes`/`HasProperty` 三个引用类型，引用描述自带显示名与节点类（无逐节点属性读取）；按 NodeID 去重；支持续读分页；部分引用类型失败仍返回可用树，全部失败返回错误。
- 选中变量节点时解析 DataType/ValueRank：自定义类型沿超类型链（逆向 `HasSubtype`，最多 10 层）解析到内建类型（枚举 → Int32）；标量基础类型可「选择」回填地址与类型；结构体/UDT 实例提示「展开后选择成员变量」并可展开成员；数组提示「暂不支持」。ValueRank 检查先于取值回退，不会为拒绝数组而拉取整组值。
- 会话复用：该连接已按相同参数连接时复用会话；否则临时拨号、浏览后关闭。节点值读取使用 MaxAge 0（始终取实时值）。

#### 4.12.6 后端结构（internal/plc）

- `manager.go`：连接注册表（`map[connID]*liveConn`）、Start/Stop/StopAll、SetVars（增删改轮询器）、SetPause、ReadVar/WriteVar、Statuses/StatusOf 快照、Browse/NodeType（复用或临时会话）。
- `s7.go` / `opcua.go`：协议实现（单连接请求串行化）；`address.go`：S7 地址解析（不依赖 PLC，可独立测试）；`types.go`：状态/值快照、`ParseValue`/`FormatValue`。
- 并发：每 interval>0 变量一个 poller goroutine；连接操作、手动读写、浏览、类型解析全部在后台 goroutine，结果经 `window.Update` 回 UI 线程；应用关闭时 `StopAll` 回收。

## 5. 非功能需求

### 5.1 性能与容量

- 平均约 10 条/秒（约 86.4 万条/天）；峰值未知。
- 队列 10000、批量 500、间隔 500ms 为起步参数，后续按压测调整。
- TCP 接收不直接依赖数据库写入速度，由中央队列缓冲突发；队列满时通过 TCP 窗口向设备端施加背压。
- UI 查询分页并在后台执行，不阻塞接收与 Writer。
- 通过轮转控制单文件规模，避免超大单库文件。

### 5.2 可靠性边界

1. **断电**：`synchronous=NORMAL` 可能丢失最近几次已提交事务，数据库文件本身不会损坏。
2. **进程崩溃**：内存队列中尚未写入的数据会丢失，最多一个队列容量（默认 10000 条）。
3. **背压**：队列满时 Receiver 阻塞，压力传导到设备端；设备侧需具备缓冲/重发能力。
4. **明确允许的数据丢弃**只有三种，且都必须有日志与计数：
   - 解析失败帧；
   - 重同步丢弃的字节/伪帧；
   - 写库连续 3 次失败后的整组丢弃。
5. **Rawlog 内存溢出**：pending 超过 8192 条时丢弃新原始报文（仅影响 Log Viewer 与 `logs_*.log`，不影响入库链路），恢复后汇总告警。

### 5.3 安全与权限

- 仅使用明文 TCP，不使用 TLS。
- SQL Explorer 使用只读连接与 `query_only=ON`，不解析 SQL 字符串来判断读写；不提供写 SQL 开关。
- 表名/列名进入 SQL 前必须校验或加引号；只读页不接受任意表名拼接。
- 开机自启只写当前用户注册表，不要求管理员权限。

### 5.4 可维护性

- 模块职责清晰：TCP、协议、队列、存储、UI 不互相越界。
- 新增协议只增加协议包与注册代码。
- 新增语言只增加翻译文件。
- 新增显示偏好需同步配置结构、规范化、Settings 页与持久化。
- 代码注释、日志、错误消息与 CLI 文案统一英文；只有 UI 文案进入 `internal/i18n`。
- 版本号只来自 `main.go` 的 `version`，About 页只读展示，不写入配置；构建工具不得覆盖，发布标签由工作流从该值派生。
- 关键并发逻辑必须有单元测试；跨包链路有集成测试。

## 6. 实现状态总览

| 能力 | 状态 | 说明 |
|---|---|---|
| TCP Server / Client / 多连接 / 重连 / KeepAlive / 空闲超时 | 已实现 | `internal/tcp` |
| 连接配置持久化与运行时启停 | 已实现 | `config.json` + `tcp.Manager` |
| 协议插件注册与按连接选择 | 已实现 | 当前仅 `Protocol_CSV_ASCII` |
| Protocol_CSV_ASCII 解包/解析/重同步/HEX | 已实现 | schema v5 |
| 中央队列、批量写库、分组事务、3 次重试与丢弃告警 | 已实现 | `internal/pipeline` |
| SQLite WAL、轮转、启动轮转、失败回退 | 已实现 | `internal/storage` |
| 历史库 v1→v5 迁移与 `.datafmt-7` 标记 | 已实现 | 启动前批量迁移 |
| 优雅关闭与看门狗 | 已实现 | `app.shutdownOnce` |
| Dashboard / Connections / Log Viewer / SQL Explorer / Settings | 已实现 | mygo 原生 UI |
| Protocols 协议说明页 | 已实现 | 内嵌中英文 Markdown |
| Settings → About（版本 + 仓库链接 + 签名更新） | 已实现 | 版本来自 `main.go` 的 `version`；`mygo.Updater` + `internal/ui/update.go` |
| 应用内检查/下载/安装更新 | 已实现 | Stable/Test 通道、启动一次自动检查、按发布时间筛选最新 Release；`internal/updatefeed` + 签名清单；Windows/Linux 可写便携目录 |
| GitHub Actions 自动发布 | 已实现 | `.github/workflows/release.yml`，按 `main.go` 版本门控 |
| 界面中英文（默认 English）、主题色、明暗、字体/字号/字重/行高、密度等 | 已实现 | 热切换 |
| 开机自启（Windows） | 已实现 | 其他平台不支持 |
| 原始报文 `logs_*.log` | 已实现 | 与库文件共用轮转 |
| Variables 页：S7/OPC UA 变量读写、类型/地址校验、OPC UA 浏览 | 已实现 | `internal/plc` + `internal/ui/variables*.go`，见 §4.12 |
| PLC 连接注册表与按变量轮询、连接错误停轮询 | 已实现 | `plc.Manager` |
| 数据保留（按文件删除） | 规划中 | Settings 仅有说明占位 |
| 跨文件查询（ATTACH） | 规划中 | 当前一次查询一个文件 |
| 并发压测与参数调优 | 规划中 | Phase 5 |

## 7. 测试与验收要求

### 7.1 单元测试

- **Framer**：单帧、粘包、逐字节拆包、Description 含 STX/ETX、非法 Length、ETX 不符、缺 ETX、垃圾前缀、伪 STX、候选帧超时、重同步汇总日志、999 字节最大帧。
- **Parser**：正常字段、空 Description、含逗号/中文/特殊字符、非法 UTF-8 与控制字符转义、字段为空、逗号不足、HEX 大写且含前导逗号。
- **Writer / Pipeline**：队列满阻塞、批量大小/间隔触发、分组隔离、3 次重试后丢弃、告警、失败后继续、关闭排空、提交通知、跨轮转不丢数据。
- **Storage**：PRAGMA 生效、只读连接拒写、文件扫描、checkpoint、cron 解析与边界、cron/大小轮转、启动轮转、轮转失败继续写旧文件、迁移幂等。
- **TCP**：完整帧入队、`source`/`receive_time` 格式、解析失败不入队、协议错误后连接存活、逐字节写入、Stop 关闭连接、Client 退避序列、空闲超时、多 Server、运行中拒绝改配置、远程客户端快照。
- **Config**：单文件默认值/回退/往返、固定目录、连接与查询唯一性校验、种子连接、ID 生成。
- **Rawlog**：批量刷新、时间格式、DAT/MSG 格式、环形裁剪、ASCII/HEX、日志文件命名与轮转。
- **PLC**：S7 地址解析矩阵（区域/宽度/位号/DB 号与类型匹配）、值解析与格式化往返（bool/十六进制回绕/数字分隔符）、连接状态翻转与恢复（错误停轮询、重连恢复）、生命周期与读写失败日志、`isConnErr` 分类；OPC UA 浏览与类型解析 e2e（需 `PLC_E2E=1` 并启动 gopcua node_server 演示）。
- **UI**：无窗口 Tester 渲染七个页面、告警确认、HEX 折叠、来源过滤、暂停冻结滚动、Write to log、SQL 结果、设置保存、About 版本与仓库链接、连接操作、中英文热切换、导航、Stop 幂等；SQL 状态 Card 单行顺序与复制/Basic 编辑按钮、结果 Card 标题栏与摘要、表格/状态 Card 分离间距、Basic 单行条件与主查询按钮/弹窗无回写/Query in new tab 追加不覆盖、Basic 无 tab/无拖拽分隔且结果独立、Advanced 工具栏/语法高亮三色/多语句拆分/光标语句查询/结果 tab 新建切换重命名关闭至零个与空状态/编辑器与结果区间拖拽与间距无重叠、Advanced 保存完整草稿与加载仅替换草稿不自动执行、Advanced 切表/文件仅刷新元数据不改 Basic 条件、Basic/Advanced 保存查询分类与同名隔离/加载按 kind 分发/删除按 kind 限定、顶部两卡 36 DIP 控件对齐与 ORDER 宽度分配、大写提示符 DATABASE/TABLE/FIELDS、窗口失焦时主查询按钮保持强调色与文字图标可见、Advanced 状态 Card 复制当前 tab 语句且不弹窗、自动刷新在状态 Card 且 Advanced 刷新激活 tab、SQL 会话恢复/防抖保存/切页与 Stop flush 且不保存结果或 tabs；Variables 页交互（tab 增删改名、连接创建/查重/改名/删除、变量增删改、删除防抖、保存阻塞与切页 flush、浏览弹窗选择回填）；About 更新流程（不可自更新、已是最新、发现新版本、进度、安装失败、重启、Stable/Test 通道切换与持久化失败、启动自动检查的弹窗/静默失败）。
- **Updatepack**：签名归档与 manifest 生成（Ed25519 验签、URL/大小、tar 内容与权限、错误路径）。
- **I18n**：语言包键集合与格式占位符校验。

### 7.2 集成测试

- 模拟 TCP 设备端到端：粘包、垃圾字节、伪 STX、解析失败帧 → 中央队列 → 批量写入 → SQLite → HEX 关联校验；优雅关闭后数据完整。
- 轮转后所有文件行数之和等于发送数；按天应用日志生成。
- 双 Server + Client：`source`、`schema_meta`、主表写入、连接配置持久化。

### 7.3 测试命令

```powershell
$env:CGO_ENABLED = "0"
go test ./...     # 单元 + 集成测试
go vet ./...
```

本项目不使用 cgo，因此不采用 `go test -race`（该模式要求 cgo 与 gcc）；并发正确性由队列/Writer/轮转/TCP 的单元测试与端到端测试覆盖。

## 8. 关键决策记录

| 决策 | 结论 |
|---|---|
| Length 语义 | 包含自身 3 字节与全部 Payload，不含 STX/ETX；Payload 以 `,` 开头 |
| 协议错误处理 | 绝不关闭连接；逐字节重同步；帧内 5s 超时按失败处理 |
| 解析失败帧 | 只写日志与计数，不入库、不关闭连接 |
| 写库失败 | 回滚 → 3 次尝试 → 整组丢弃 + 日志 + 计数 + 待确认告警 |
| 数据库轮转 | 按 cron（默认每月 1 号 0:00）或文件大小；Writer 在批次边界执行 |
| `source` | `connection_name@remote_ip:remote_port`；改名只影响之后的数据 |
| 插件抽象 | 编译期注册、按连接选择；Phase 1 允许具体类型，Phase 3 抽取接口 |
| 配置 | 设置 + 连接 + 常用查询合并为单一 `config.json`，原子写回 |
| Log Viewer | 从「查库浏览」改为「原始 TCP 报文 + 连接事件打印器」；查库能力由 SQL Explorer 承接 |
| UI 技术 | mygo 原生自绘 + Onevra 外壳，不使用 WebView |
| 数据目录 | 固定 `<程序目录>/data`，不提供配置入口 |
| 可靠性边界 | 接受断电/崩溃/背压导致的数据边界；所有丢弃必须可观测 |
| PLC 变量页 | 独立于采集链路：独立 `plc.Manager`，永不自动连接，不经中央队列、不写 SQLite |
| PLC 密码存储 | OPC UA 用户名/密码明文存于 `config.json`（本地工具，接受该边界） |
| PLC 连接错误 | 进入 error 态即取消该连接全部轮询器（不持续敲死连接）；显式重连恢复 |
| gos7 Multi 读写 | 位读 `AGReadMulti`（字节偏移+位号分编）、位写 `AGWriteMulti`（start=byte*8+bit）；单项错误只在 `item.Error`，必须检查 |

## 9. 相关文档

- [architecture.md](architecture.md)：运行时架构、并发模型与扩展点。
- [protocols/csv_ascii.md](protocols/csv_ascii.md)：Protocol_CSV_ASCII 完整规范。
- [roadmap.md](roadmap.md)：阶段状态与后续计划。
- [agent.md](agent.md)：面向开发者/AI 代理的工程指南。
