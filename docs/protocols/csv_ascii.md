# Protocol_CSV_ASCII 协议规范

> 项目：`tcp-log-collector`（TCP Log Collector），仓库 <https://github.com/gududege/tcp-log-collector>。
> 本文档是仓库内的完整协议规范，融合了原 `spec.md` 第 5/6 章、`README.md` 的协议章节与 `internal/protocols/docs` 的中英文说明，并按当前实现校准。
> 程序内 Protocols 页面展示的是 `internal/protocols/docs/protocol_csv_ascii.{zh,en}.md`，内容较精简；排障与联调以本文为准。

## 1. 概述

`Protocol_CSV_ASCII` 是运行在 TCP 上的、带长度前缀的逗号分隔 ASCII 协议。每帧以 `STX`（0x02）开始、以 `ETX`（0x03）结束，3 字节 ASCII `Length` 字段告诉接收方 `Length` 字段与 Payload 的总字节数。

| 属性 | 值 |
|---|---|
| 协议名 | `Protocol_CSV_ASCII` |
| 旧协议名 | `protocol_a`（配置与旧库 `schema_meta` 自动迁移） |
| 主表 | `protocol_csv_ascii`（旧表名 `logs_a` 自动迁移） |
| Schema 版本 | 5 |
| 字节序 | 单字节 ASCII / 原始字节，无多字节整数 |
| 传输 | 明文 TCP，仅接收 |
| 单帧上限 | 999 字节（不含 STX/ETX；含 Length 3 字节与 Payload） |

## 2. 帧格式

```text
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
| STX  | Length | , | Event Time | , | Event Level | , | Object | , | Event | , | Event Description | ETX  |
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
| 0x02 | 3 byte | 1 | 23 bytes   | 1 | 可变        | 1 | 可变   | 1 | 可变  | 1 | 可变              | 0x03 |
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
```

| 字段 | 长度 | 说明 |
|---|---|---|
| STX | 1 byte | 帧起始，固定 0x02 |
| Length | 3 bytes | 3 位 ASCII 十进制数字，取值 `003`–`999` |
| `,` | 1 byte | 分隔符，位于 Length 与 Event Time 之间；**计入 Payload** |
| Event Time | 23 bytes | `yyyy-MM-ddThh:mm:ss.fff`（毫秒前是小数点，24 小时制） |
| `,` | 1 byte | 分隔符 |
| Event Level | 可变 | 不允许为空 |
| `,` | 1 byte | 分隔符 |
| Object | 可变 | 不允许为空 |
| `,` | 1 byte | 分隔符 |
| Event | 可变 | 不允许为空 |
| `,` | 1 byte | 分隔符 |
| Event Description | 可变 | 第 5 个逗号之后的全部字节，可为空 |
| ETX | 1 byte | 帧结束，固定 0x03 |

### 2.1 Length 语义

```text
Length = 3（Length 字段自身） + Payload 字节数
Payload = ,Event Time,Event Level,Object,Event,Event Description
```

- `Length` **不包含** STX 与 ETX，**包含**自身 3 个字符与其后的全部 Payload。
- Payload **不包含** Length，以 Length 与 Event Time 之间的分隔符 `,` 开头。
- 因此线上整帧字节数 = `Length + 2`（STX + Length 字符 + Payload + ETX）。
- `Length` 取值 `003`–`999`，所以 Payload 最大 996 字节；`003` 是帧层合法但解析层必然失败的边界值（Payload 为空）。
- Length 字段与 Event Time 之间必须有一个 `,`，该逗号计入 Length。

### 2.2 示例

`<STX>`、`<ETX>` 分别表示 0x02、0x03：

```text
<STX>056,2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started<ETX>
```

Length 计算：

| 部分 | 字节数 |
|---|---|
| `056` | 3 |
| `,`（Length 后分隔符） | 1 |
| `2026-11-05T21:49:00.123` | 23 |
| `,Info` | 5 |
| `,PLC1` | 5 |
| `,E100` | 5 |
| `,Motor started` | 14 |
| **合计（Length）** | **56** |

Payload 为 53 字节，以 `,` 开头；线上整帧为 58 字节（STX + Length + Payload + ETX）。

## 3. Payload 字段规则

Payload 以分隔符 `,` 开头，其后共 4 个字段逗号，把业务字段分成 5 段：

```text
,Event Time,Event Level,Object,Event,Event Description
```

- 第 1 个逗号是 Length 与 Event Time 之间的分隔符（前导逗号）。
- 第 2–5 个逗号分别分隔 Event Time / Event Level / Object / Event / Event Description。
- 第 5 个逗号之后的**全部字节**（可能为空）都是 Description，内部可含逗号、UTF-8 中文、0x02/0x03 等任意字节。
- 禁止对整个 Payload 使用 `strings.Split`；实现按前 5 个逗号定位。

| 字段 | 规则 |
|---|---|
| Event Time | 格式 `yyyy-MM-ddThh:mm:ss.fff`（毫秒前小数点，24 小时制）；原样保存，不做时区转换与格式校验 |
| Event Level | 通常为 `Trace` / `Debug` / `Info` / `Warn` / `Error` / `Fatal`；不做枚举校验，后续可变化 |
| Object | 事件对象；不允许为空 |
| Event | 事件名称或代码；不允许为空 |
| Event Description | 任意字节；可为空，可含逗号、UTF-8 中文、任意 HEX、0x02/0x03 |

前四个业务字段（Event Time、Event Level、Object、Event）不允许为空；Description 允许为空。

### 3.1 文本转换与转义

所有文本字段（含 Description）按同一规则转换为字符串：

1. 整体是合法 UTF-8 且不含需转义的控制字符 → 原样转为字符串。
2. 否则逐字符处理：
   - 合法 UTF-8 字符保留；
   - 非法 UTF-8 字节转义为 `\xNN`（大写十六进制）；
   - 控制字符 `0x00`–`0x1F`（`\t`、`\n`、`\r` 除外）与 `0x7F` 转义为 `\xNN`。

说明：

- 字面反斜杠不转义，接受由此产生的极小歧义；以 `hex_string` 的原始字节为准。
- 该转换不丢失信息：真实原始字节由 `hex_string` 列保留。

## 4. 解包与重同步

### 4.1 读取算法

以 Length 驱动读取，**禁止搜索 ETX 确定帧结束位置**。实现使用 `bufio.Reader.Peek` + `Discard`（缓冲区 4096）：

1. 丢弃字节，直到遇到 `STX`。
2. Peek 4 字节（STX + 3 位 Length），要求 3 个 Length 字符全为 ASCII 数字，且组合值 `3 ≤ L ≤ 999`。
3. 计算整帧字节数 `total = L + 2`，Peek `total` 字节，要求最后一个字节为 `ETX`。
4. 校验通过后才 `Discard(total)`，返回 Payload（`frame[4:total-1]`，不含 Length/STX/ETX，以 `,` 开头）。

关键点：

- 先 Peek、验证通过后再 Discard；不得用会提前消费字节的 `io.ReadFull` 读到外部缓冲再丢弃。
- 最大帧（Length 999）线上 1001 字节，小于缓冲区 4096，不会因缓冲不足而阻塞。
- 读取过程中遇到 EOF：返回 EOF，由上层按连接断开处理。

### 4.2 错误恢复（逐字节重同步）

任何候选帧失败都不关闭连接，也不整体丢弃已缓冲数据，而是把刚才的 `STX` 视为伪 STX，**只丢弃这一个字节**，从下一字节继续寻找下一个 `STX`。

候选帧失败包括：

- Length 不是 3 位 ASCII 数字；
- `L < 3` 或 `L > 999`；
- 候选帧未在超时内收齐（默认 5s）；
- 最后一个字节不是 `ETX`（`ETX 不匹配`）。

帧内读取超时：

- 默认 5 秒；超时视为候选帧失败并重同步，而不是关闭连接。
- 若连接配置了读空闲超时（`idle_timeout_ms`），Framer 的 deadline 会被钳制到空闲截止时刻；此时超时作为 I/O 错误上抛，由 Receiver 判定为读空闲超时，不计入重同步。

### 4.3 统计与日志

- **重同步次数**（`Resyncs`）：候选帧真正失败后重新对齐到下一个合法帧，计 1 次。
- **丢弃字节总数**（`DiscardedBytes`）：重同步过程中丢弃的字节（含帧前/帧间垃圾）累计。
- 帧前/帧间的垃圾字节只累计丢弃字节，不计重同步、不逐字节打日志。
- 每次重同步结束（找到下一个合法帧）输出**一条** Warn 汇总：
  - 连接 ID；
  - 本次丢弃字节数；
  - 累计丢弃字节数；
  - 首次失败原因；
  - 被丢弃数据前 32 字节的 HEX 预览；
  - 可选协议特有属性。
- 错误日志默认每秒最多 10 条；超出部分被抑制，并在下一条日志中以 `suppressed_logs` 合并。
- 连接结束时调用 `FrameFlusher.Flush()` 结算最后一个未完成窗口，避免「只收到垃圾就断开」的连接漏计。

### 4.4 已知限制

- 重同步无法区分「真实帧边界」与「垃圾数据中或 Description 里恰好形成的合法帧」，极端情况下可能产生误帧。
- 被丢弃的失败帧不保留原始 HEX，无法事后追溯。
- 若设备在帧间持续夹带字节，丢弃字节数会持续增长（但不会虚增重同步次数或刷日志）。

## 5. 解析与失败帧

Parser 输入是帧层返回的 Payload（不含 Length）：

1. Payload 必须以 `,` 开头。
2. 其后必须至少存在 4 个逗号（用于切分 5 段字段）。
3. 前四个业务字段（Event Time、Event Level、Object、Event）非空。

失败处理：

- 解析失败的帧**直接丢弃**，只在应用日志中记录，不写数据库、不建 `parse_errors` 表。
- 日志内容：连接 ID、远端地址、协议名、错误原因、Payload 长度、**完整 Payload 的 HEX**（最长 996 字节）。
- `ParseFailures + 1`；Dashboard 的协议错误区包含重同步次数、丢弃字节与解析失败数。
- 解析失败**不关闭连接**，继续读取下一帧。

## 6. 存储

### 6.1 主表

协议写入 `protocol_csv_ascii` 表，结构化字段与 HEX 同表存储：

```sql
CREATE TABLE protocol_csv_ascii (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    receive_time TEXT NOT NULL,
    source       TEXT NOT NULL,
    event_time   TEXT,
    event_level  TEXT,
    object       TEXT,
    event        TEXT,
    description  TEXT,
    hex_string   TEXT
);
```

| 列 | 说明 |
|---|---|
| `id` | 自增主键；每个库文件内唯一，跨文件不唯一 |
| `receive_time` | 接收时间，UTC 定长 `yyyy-MM-ddThh:mm:ss.fff`（无 `Z`，毫秒前小数点） |
| `source` | `connection_name@remote_ip:remote_port` |
| `event_time` | Event Time 字段，原样保存 |
| `event_level` | Event Level 字段 |
| `object` | Object 字段 |
| `event` | Event 字段 |
| `description` | Event Description 字段 |
| `hex_string` | Payload（不含 Length/STX/ETX，以 `,` 开头）的大写连续 HEX |

只保存解析后的文本与 HEX 文本，不保存 RawData/BLOB。

### 6.2 索引

```sql
CREATE INDEX idx_protocol_csv_ascii_receive_time ON protocol_csv_ascii(receive_time);
CREATE INDEX idx_protocol_csv_ascii_event_time  ON protocol_csv_ascii(event_time);
CREATE INDEX idx_protocol_csv_ascii_level       ON protocol_csv_ascii(event_level);
CREATE INDEX idx_protocol_csv_ascii_object      ON protocol_csv_ascii(object);
CREATE INDEX idx_protocol_csv_ascii_event       ON protocol_csv_ascii(event);
CREATE INDEX idx_protocol_csv_ascii_source      ON protocol_csv_ascii(source);
```

Description 不建索引，也不使用 FTS5；普通浏览不查询 `hex_string`，查看详情时按 `id` 查询单行。

### 6.3 `source` 语义

- 格式固定为 `connection_name@remote_ip:remote_port`。
- Server 模式取对端实际地址；Client 模式取配置的远端地址。
- 连接名称为空时回退连接 ID。
- `source` 是接收时刻的快照：连接改名只影响之后接收的数据，历史库中的 `source` 不迁移、保持不变。
- 连接名称必须唯一（忽略大小写），禁止 `@`、`:` 与首尾空白。

### 6.4 接收时间

- `receive_time` 由 Receiver 在帧读取完成时生成，UTC。
- 格式固定为 `yyyy-MM-ddThh:mm:ss.fff`（例如 `2026-11-05T20:49:00.123`），可直接按字符串比较和排序。
- SQL Explorer 原样展示该字符串；Log Viewer 的接收时间按本地时区显示。
- 启动迁移会把历史库中的 `...Z` 结尾与冒号毫秒格式统一为当前格式。

## 7. Schema 版本与迁移

每个库文件包含：

```sql
CREATE TABLE IF NOT EXISTS schema_meta (
    plugin  TEXT PRIMARY KEY,
    version INTEGER NOT NULL
);
```

当前 `Protocol_CSV_ASCII` 版本为 **5**。迁移在事务内执行，可重复调用：

| 版本 | 变更 |
|---|---|
| v1 | 初始表 `logs_a` + `logs_a_hex`，`received_at` / `source_id` |
| v2 | `received_at` → `receive_time`，`source_id` → `source`，重建索引 |
| v3 | 取消 `logs_a_hex`，HEX 并入主表 `hex_string`；旧库回填后删表 |
| v4 | `receive_time` 去掉末尾 `Z`，毫秒分隔符由点改为冒号（历史过渡版本） |
| v5 | 主表 `logs_a` 原地改名为 `protocol_csv_ascii`；毫秒分隔符统一为小数点 |

应用启动时、Writer 打开前，会扫描数据目录下所有 `logs_*.db` 并执行迁移：

- 成功后写入 `<data>/.datafmt-7` 标记，避免重复扫描。
- 单个文件失败：记录日志并继续其他文件，不写标记，下次启动重试。
- 旧版内置 Protocol B 已删除；打开旧库时删除 `logs_b` 表与 `schema_meta` 中的 `protocol_b` 记录。
- 只读打开未迁移的旧库时，HEX 查询依次回退到 `logs_a.hex_string` 与 `logs_a_hex`。

## 8. 查询示例

最近 100 条：

```sql
SELECT * FROM protocol_csv_ascii ORDER BY id DESC LIMIT 100;
```

按级别与接收时间筛选：

```sql
SELECT receive_time, source, event_level, object, event, description
FROM protocol_csv_ascii
WHERE event_level = 'Error'
  AND receive_time >= '2026-11-01T00:00:00.000'
ORDER BY receive_time DESC
LIMIT 1000;
```

按事件时间筛选：

```sql
SELECT * FROM protocol_csv_ascii
WHERE event_time BETWEEN '2026-11-05T00:00:00.000' AND '2026-11-05T23:59:59.999'
ORDER BY event_time;
```

按来源筛选（注意 `source` 是快照）：

```sql
SELECT COUNT(*) FROM protocol_csv_ascii WHERE source = '产线 PLC 汇总@10.0.0.9:5000';
```

按 id 查看 HEX：

```sql
SELECT id, receive_time, source, hex_string
FROM protocol_csv_ascii
WHERE id = 100;
```

## 9. 边界与兼容性

| 场景 | 行为 |
|---|---|
| Length = 003 | 帧层合法，Payload 为空，解析失败并计数 |
| Length = 999 | 帧层最大帧；Payload 996 字节；线上 1001 字节 |
| Description 含 `,` | 第 5 个逗号之后全部保留，不参与切分 |
| Description 含 0x02/0x03 | 作为普通字节保留在 Description 与 `hex_string` 中 |
| 前四字段为空 | 解析失败，不入库，不关连接 |
| 逗号不足 | 解析失败，不入库，不关连接 |
| 伪 STX / 垃圾前缀 | 丢弃直到下一个 STX；累计丢弃字节；必要时计一次重同步 |
| ETX 不匹配 | 只丢弃该 STX，继续重同步 |
| 候选帧超时 | 默认 5s；按候选帧失败重同步（空闲超时另计） |
| 连接 EOF | Receiver 退出并按正常断开处理；结算未完成的重同步窗口 |

## 10. 测试向量（实现参考）

以下用例来自 `internal/protocols/protocol_a` 与 `tests/`，联调时可复用：

| 输入 | 期望 |
|---|---|
| `<STX>056,2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started<ETX>` | 解析出 5 个字段；`hex_string` 以 `2C` 开头 |
| 两帧连续发送 | 逐帧返回，无粘包 |
| 逐字节喂入单帧 | 最终返回 1 帧 |
| 帧前 `\x00\x01garbage` | 丢弃字节累计；找到后续合法帧 |
| `<STX>ABC...` | Length 非数字；只丢 STX；继续重同步 |
| Length 与实际不符 / 缺 ETX | ETX 不匹配；只丢 STX；继续重同步 |
| Description 含 `,`、中文、0x02/0x03 | 字段切分正确；Description 完整；HEX 保留原字节 |
| 前四字段为空 | `ErrEmptyField`；不入队 |
| Payload 少于 5 个逗号 | `ErrNotEnoughCommas` / `ErrMalformedLayout`；不入队 |

## 11. 相关实现文件

| 文件 | 内容 |
|---|---|
| `internal/protocols/protocol_a/model.go` | 协议名、表名、STX/ETX、Length 范围、`Record` |
| `internal/protocols/protocol_a/framer.go` | Length 驱动读取、Peek/Discard、重同步 |
| `internal/protocols/protocol_a/parser.go` | 5 段字段切分、非空校验、文本转义、HEX |
| `internal/protocols/protocol_a/schema.go` | 建表/索引、`schema_meta`、v1→v5 迁移 |
| `internal/protocols/protocol_a/writer.go` | 单事务批量 INSERT |
| `internal/protocols/protocol_a/plugin.go` | 插件适配器、HEX 查询与旧库回退 |
| `internal/plugin/framing.go` | 帧内超时、重同步跟踪、汇总日志、限速 |
| `internal/plugin/text.go` | `EncodeText` / `HexUpper` |
| `internal/storage/migrate.go` | 启动前批量迁移与 `.datafmt-7` 标记 |

## 12. 相关文档

- [../requirements.md](../requirements.md)：需求与默认值。
- [../architecture.md](../architecture.md)：数据流、并发与存储架构。
- [../agent.md](../agent.md)：新增协议、修改 schema 的工程指南。
