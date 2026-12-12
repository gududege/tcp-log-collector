# tcp-log-collector 路线图（Roadmap）

> 项目名：`tcp-log-collector`（显示名 **TCP Log Collector**），仓库 <https://github.com/gududege/tcp-log-collector>。
> 状态：**已完成** / **进行中** / **规划中** / **候选**。
> 本路线图以当前代码实现为准；原 `spec.md` 的阶段划分保留为骨架，已完成的增强项补充在对应阶段。

## 1. 阶段总览

| 阶段 | 主题 | 状态 | 主要交付 |
|---|---|---|---|
| Phase 1 | 核心数据链路 | 已完成 | Protocol_CSV_ASCII 帧/解析、SQLite 表与索引、中央队列、批量 Writer、轮转、模拟客户端、集成测试 |
| Phase 2 | TCP 连接管理 | 已完成 | Server/Client、多连接、重连、KeepAlive、空闲超时、连接配置持久化、运行时启停 |
| Phase 3 | 协议插件化 | 已完成 | `ProtocolPlugin`/`Registry`、按连接选择、协议包拆分、旧协议迁移 |
| Phase 4 | 桌面 UI | 已完成 | mygo + Onevra 六个页面、无窗口验证、后台查询、i18n、主题与显示偏好 |
| Phase 4.5 | UI 与运维增强 | 已完成 | SQL 工作台增强、Log Viewer 重设计、Protocols 页、开机自启、原始报文日志、库文件迁移、About/版本展示 |
| Phase 4.6 | PLC 变量调试页 | 已完成 | S7/OPC UA 连接与变量读写、OPC UA 地址浏览与类型识别、独立 `plc.Manager`、唯一性校验与防抖保存 |
| Phase 4.7 | 应用内签名更新 | 已完成 | About Stable/Test 通道、启动自动检查弹窗、检查/下载/安装、`internal/updatefeed`、`mygo.Updater`、`scripts/updatepack`、CI 密钥 |
| Phase 5 | 稳定性与性能 | 规划中 | 压测、参数调优、长时间运行观测、数据保留、跨文件查询、查询优化 |
| 文档体系 | 文档重构 | 已完成 | `docs/requirements.md`、`architecture.md`、`roadmap.md`、`protocols/csv_ascii.md`、`agent.md` |

## 2. Phase 1：核心数据链路（已完成）

**目标**：从 TCP 字节流到 SQLite 的完整链路可运行、可验证。

已交付：

- Protocol_CSV_ASCII 帧层：STX/Length/ETX、Peek + Discard、逐字节重同步、帧内 5s 超时、999 字节最大帧。
- 解析层：5 段字段、前四字段非空、文本转义、`hex_string`。
- 存储：`protocol_csv_ascii` 主表、6 个索引、`schema_meta`、WAL/PRAGMA。
- 中央队列：容量 10000、满则阻塞、关闭阶段 `PushBlocking`、Writer 退出 `Abort`。
- 批量 Writer：500 条 / 500ms、按协议分组事务、3 次重试、丢弃告警、提交通知。
- 数据库文件轮转：cron 默认 `0 0 1 * *`、可选大小阈值、批次边界轮转、失败回退旧文件。
- 模拟客户端 `cmd/simclient`：正常帧、粘包、垃圾、伪 STX、非法 Length、缺 ETX、空字段。
- 集成测试：端到端发送 → 入库 → HEX 校验 → 优雅关闭；轮转后行数守恒。

验收：`go test -p 1 ./...` 通过；`simclient` 可连续发送并被 SQL Explorer 查询。

## 3. Phase 2：TCP 连接管理（已完成）

已交付：

- 多 Server 实例、每个客户端独立 Receiver、远程客户端快照与每连接统计。
- Client 拨号、KeepAlive 30s、指数退避（初始/最大可配，倍率 2）、状态与最近错误。
- 连接配置：`config.json → connections`，ID 不可变、名称唯一、运行中禁止修改/删除。
- 读空闲超时：与帧内超时分离，单独计数；空闲关闭不计入连接错误。
- 优雅关闭：停止接入 → 停止重连 → 关闭连接 → 等待 Receiver → 关闭队列 → Writer 排空 → checkpoint → 关闭 DB。
- 首次启动种子连接；连接 CRUD 与运行时启停。

验收：双 Server + Client 集成测试通过；`source` 格式与连接配置持久化正确。

## 4. Phase 3：协议插件化（已完成）

已交付：

- `plugin.ProtocolPlugin`、`Framer`、`LogRecord`、`RecordMeta`、可选 `Hexer` / `FrameFlusher`。
- `plugin.Registry`：名称/表名校验、重复检测、按名称排序、`InitSchemaAll`。
- `plugin.Framing`：跨协议复用的帧内超时、重同步统计、汇总日志、限速。
- 协议包拆分：`protocol_a` 的 model/framer/parser/schema/writer/plugin。
- `internal/protocols/all` 空白导入注册；Connections 页协议下拉自动列出。
- 历史 Protocol B 已移除；旧库中的 `logs_b`/`schema_meta` 记录自动清理。
- 旧协议名 `protocol_a` 自动迁移为 `Protocol_CSV_ASCII`。

验收：新增协议只需新增包 + 注册 + 空白导入 + 文档；不同协议写各自表。

## 5. Phase 4：桌面 UI（已完成）

已交付：

- mygo 原生 UI + Onevra 侧边栏外壳；窗口最小 1100×640；数据页（Dashboard/日志浏览/SQL 查询）内容随窗口铺满，表单与长文页保持 1280 DIP 上限。
- Dashboard：接收/速率/连接/队列、当前库文件/大小/下次轮转、协议错误、写入统计、告警确认。
- Connections：列表 + 表单、新建/保存/删除/启动/停止、运行态、远程客户端。
- Log Viewer（重设计为原始报文打印器）：DAT/MSG、ASCII/HEX、折叠、过滤、暂停、Clear、多选复制、列表/表格视图、行数上限。
- SQL Explorer：dbx 风格查询条 + 单行编辑器、双向同步、字段多选、WHERE/ORDER BY 弹窗、补全、分页、常用查询、导出、自动刷新。
- Settings：通用/采集与存储/SQL/外观/关于五个分类；即时生效与需重启项明确区分；关于页展示版本与仓库链接。
- Protocols：按协议分 tab 展示内嵌中英文说明。
- 无窗口验证：虚拟列表、剪贴板、多行输入（含输入法）。
- 界面多语言（en 默认 / zh）、主题色、明暗模式、字体/字号/字重/行高、密度、斑马纹、表格视图、等宽数字、状态栏模式；轻量原生动效（页面/标签淡入、弹层弹出、日志跟随滑行、计数滚动、变量值高亮），遵循系统“减少动态效果”。
- 开机自启（Windows HKCU Run）。
- 原始报文 `logs_*.log` 写入与轮转。

验收：`internal/ui` 六页渲染与交互测试通过；中英文热切换、主题热切换、连接操作、SQL 查询与导出可用。

## 6. Phase 4.5：UI 与运维增强（已完成）

这些能力在原 spec 的 Phase 4 之后逐步加入，已进入当前实现：

- SQL Explorer：
  - 文件/表/字段/WHERE/ORDER BY 与 SQL 编辑器双向实时同步；
  - 字段下拉拖动排序（列顺序即 SELECT 顺序，编辑器里手写的列顺序反向回填）；
  - 高级条件面板（AND/OR、字段、操作符、值、增删/清空/重置/应用）；
  - 排序面板（多行字段 + ASC/DESC、增删/清空/重置/应用）；
  - 字段/操作符/值/AND/OR 循环补全；Tab 接受、Ctrl+Enter 执行；
  - COUNT + LIMIT/OFFSET 分页、LIMIT 1–5000、默认 100；
  - 常用查询保存/加载（`config.json → saved_queries`）；
  - CSV（UTF-8 BOM）/XLSX/JSON/Markdown 导出；
  - 自动刷新（2s/5s/10s/30s/60s/300s/自定义）；
  - 只读连接 + `query_only=ON`、查询超时、最大行数限制、只读连接 LRU。
- Log Viewer：
  - 批量 Hub（10 条/1s）、200ms 增量拉取、环形缓冲与行数上限；
  - Clear 只清内存与统计，不影响日志文件；
  - 选中行高亮、多选右键复制、详情区跨行选择；
  - 表格视图可拖动列宽/列顺序。
- 配置与迁移：
  - 设置、连接、常用查询合并为单一 `config.json`，统一原子写入；
  - 配置 v2 显示字段迁移；
  - schema v1→v5 迁移、`.datafmt-7` 标记、启动前批量迁移；
  - 旧 Protocol B 清理。
- 可靠性：
  - 单实例锁（Windows 进程存活探测 + PID 复用排除）；
  - 关闭看门狗（Receiver 卡队列、Writer 卡写库）；
  - 轮转失败重开旧文件、checkpoint/关闭重试；
  - rawlog pending 上限与丢弃告警。
- 构建：
  - GoReleaser 三平台（windows/amd64、linux/amd64、darwin/arm64）；
  - `icon.png` → Windows 图标资源；UI 内嵌图标一致性校验；
  - `-trimpath`、`-s -w`、UPX；
  - GitHub Actions 自动发布（按 `main.go` 版本门控，三平台归档 + 校验和）。
- 应用内签名更新：
  - Settings → About 提供 Stable（默认）/ Test 通道；`internal/updatefeed` 按通道过滤 Release（Stable 跳过 prerelease 与版本号含 alpha/beta/nightly），按发布时间取最新的、带本平台 manifest 的 Release，再交由 `mygo.Updater` 比较版本；
  - 启动后自动检查一次，失败静默；当前通道发现新版本时弹窗询问，确认后跳到 About 并开始安装；
  - 手动检查后显示最新版本；发现新版本时下载并验证 Ed25519 签名后替换程序文件（`Install`），可立即重启（`Relaunch`）；
  - 保留 `data/` 与便携部署，写 `.mygo-files`；Windows/Linux 需可写程序目录，macOS 纯二进制不支持；
  - CI 用 `scripts/updatepack` 生成 `update-<os>-<arch>.json` 与签名归档并上传；公钥链接进二进制，私钥仅存 CI Secret。

## 7. Phase 4.6：PLC 变量调试页（已完成）

这些能力作为独立于采集链路的调试功能加入（Variables 页 + `internal/plc`），已进入当前实现：

- `internal/plc`：
  - S7（gos7）：ISO-on-TCP 连接、I/Q/M/DB 四区域地址解析（位/字节/字/双字与类型匹配）、大端编解码、位读 `AGReadMulti` / 位写 `AGWriteMulti`（检查 `item.Error`）；
  - OPC UA（gopcua）：SecurityPolicy=None（字段保留扩展）、匿名/用户名认证、值读写（MaxAge 0）、地址空间浏览与超类型链类型解析；
  - `Manager`：连接注册表、每变量轮询器、暂停/恢复、值快照、连接错误取消轮询（显式重连恢复）、应用日志（连接/写入值/读写失败）。
- Variables 页 UI：
  - 浏览器式 tab 条（双击重命名、× 确认关闭、+ 新建；空配置不自动建 tab）；
  - 连接卡片（PLC 类型预设、endpoint 前缀下拉 + IP:port、已连接参数锁定、名称/目标内联查重）；
  - 变量网格（名称/地址/类型/周期秒/当前值/写值/读写/删除，删除防抖，写值实时格式校验）；
  - OPC UA 浏览弹窗（懒加载树、单请求多引用类型、UDT 展开选成员、数组提示、选择回填）；
  - 800ms 防抖保存 + 切页/退出 flush；非法名称/重复目标阻止保存。
- 持久化：`config.json → variables` 段；启动只加载定义、永不自动连接。
- 测试：plc/config/ui 三层单元测试；OPC UA e2e（`PLC_E2E=1` + gopcua node_server）；已在真实西门子服务器上验证浏览、类型识别与读写回读。

验收：`go test -p 1 ./...` 通过；`go vet ./...` 通过；真实 OPC UA 服务器实测浏览/类型识别/写回读正常。

## 8. Phase 5：稳定性与性能（规划中）

**目标**：在真实设备规模与长时间运行下验证稳定性，完成数据生命周期管理。

### 8.1 并发压测与参数调优

- 基准：10 条/秒持续 + 突发（如 10k 条瞬时注入），多 Server + 多 Client 并发。
- 观察：队列积压、接收速率、Writer 提交延迟、SQLite 文件增长、CPU/内存。
- 调优：`queue_size`、`batch_size`、`batch_interval_ms`、`wal_autocheckpoint`、`synchronous` 取舍。
- 产出：压测脚本/报告，默认参数是否调整的结论。

验收：

- 10 条/秒连续 24h 无丢失、无内存增长失控；
- 突发后队列能在可接受时间内回落；
- 轮转期间无数据丢失，Dashboard 计数一致。

### 8.2 长时间运行与观测

- 7×24 运行：goroutine 数、句柄数、只读连接 LRU、Hub 内存、日志文件大小。
- 增加必要的运行指标/日志（不引入重型监控依赖）。
- 验证窗口最小化/恢复、系统休眠/唤醒、网络闪断后的恢复。

### 8.3 数据保留（按文件删除）

- Settings 增加保留策略：按天数或文件数删除过期 `logs_*.db`（含 `-wal`/`-shm`）。
- 删除前确认文件未被只读连接占用；失败重试与告警。
- 不删除当前写入文件；与轮转、迁移、SQL 文件下拉协同。
- 同步清理过期 `logs_*.log`（可选，与库文件策略一致或独立）。

验收：

- 过期文件按策略删除，当前文件与最近文件不受影响；
- 删除失败有日志与告警，不阻塞采集；
- SQL Explorer 文件下拉不再列出已删除文件。

### 8.4 跨文件查询（ATTACH）

- SQL Explorer 支持选择多个库文件或「全部文件」，通过 `ATTACH` 联合查询。
- 结果需带来源文件名；分页/COUNT/导出适配。
- 只读 ATTACH；限制同时附加文件数与总超时。

验收：

- 可跨文件按时间/来源查询，结果标注文件；
- 单文件查询行为不变；只读约束不被绕过。

### 8.5 查询与 UI 优化

- 大数据量下的 COUNT 优化（可选近似/缓存）、分页稳定性、列宽/排序记忆。
- Log Viewer 高频数据下的渲染与内存优化（虚拟列表、行宽缓存）。
- 导出大结果集时的内存占用与进度反馈。

## 9. 后续候选（Backlog）

按优先级排序，未承诺版本：

| 优先级 | 项目 | 说明 |
|---|---|---|
| P1 | 多协议示例 | 增加第二个真实/模拟协议，验证插件隔离与不同表结构 |
| P1 | 失败帧死信文件 | 可选保存解析失败/重同步丢弃的原始字节，便于追溯 |
| P1 | 数据保留与跨文件查询 | Phase 5 的核心运维能力 |
| P2 | TLS | 可选的 TLS Server/Client（当前明确不支持） |
| P2 | 连接导入/导出 | 连接配置的批量导入导出，便于部署 |
| P2 | SQL 查询历史 | 最近执行语句历史（非保存查询） |
| P2 | 日志文件浏览 | 直接查看 `logs_*.log` 原始报文文件（当前只写不读） |
| P3 | 更多语言 | 依赖 `locales/*.json`，新增翻译即可 |
| P3 | 插件动态加载 | WASM/插件机制；当前明确不做 |
| P3 | 指标导出 | Prometheus/OpenTelemetry 等；当前仅 Dashboard 与日志 |

## 10. 发布与版本

- 推送 `main` 后，GitHub Actions `.github/workflows/release.yml` 读取 `main.go` 的 `version`；若已有 `v<version>` Release 则跳过，否则创建标签并运行 `goreleaser release --clean`，发布三平台归档与 `checksums.txt`；随后用 `scripts/updatepack` 生成 `update-<os>-<arch>.json` 与签名更新归档并上传。缺少 `MYGO_UPDATE_PUBLIC_KEY` / `MYGO_UPDATER_PRIVATE_KEY` 时工作流失败。
- 应用版本固定来自 `main.go` 的 `version`（当前 `0.0.5`），与是否使用 GoReleaser、是否快照构建无关；Settings → About 显示该值。
- 发布标签 `v<version>` 由工作流从 `main.go` 派生，不是版本来源；不要用 `-X main.version` 覆盖。GoReleaser 的快照版本（无标签时为 `0.0.0-SNAPSHOT-*`）只用于其自身构建元数据，不写入应用版本。
- 发布新版本只需修改 `main.go` 的 `version` 并推送到 `main`；同名 Release 已存在时工作流不会重复发布。
- 发布前必须通过：
  1. `go test -p 1 ./...`；
  2. `go vet ./...`；
  3. `go run ./scripts/winres -arch amd64`；
  4. `go run ./scripts/checkicon`；
  5. 手动冒烟：启动 UI、连接模拟客户端、Log Viewer、SQL 查询、轮转、关闭。
- 数据格式变更必须递增 `storage.DataFormatVersion` 并验证旧库迁移；配置结构变更必须递增 `config.ConfigVersion` 并实现规范化迁移。

## 11. 维护清单

每个迭代结束前确认：

- [ ] 新增/修改的协议行为已同步 `docs/protocols/`。
- [ ] 新增配置项已同步 `docs/requirements.md` 与 README。
- [ ] 新增界面文案已同时加入 `en.json` 与 `zh.json`。
- [ ] 新增 schema 迁移幂等，并有迁移测试。
- [ ] 新增丢弃/错误路径有日志与计数。
- [ ] Variables/PLC 行为变更已同步 `docs/requirements.md` §4.12 与 `docs/architecture.md` §3.4/§5.11。
- [ ] 新增 UI 后台任务在关闭后丢弃迟到结果。
- [ ] `go test -p 1 ./...`、`go vet ./...` 通过。
