# Protocol_CSV_ASCII

`Protocol_CSV_ASCII` 是运行在 TCP 上的、带长度前缀的逗号分隔 ASCII 协议。每帧以 `STX`（0x02）开始、以 `ETX`（0x03）结束，3 字节 ASCII `Length` 字段告诉接收方整帧中 `Length` 字段与 Payload 的总字节数。

## 帧格式

帧内字段按以下顺序排列，每两个相邻字段之间都有一个 1 字节的分隔符 `,`：

| 字段 | 长度 | 说明 |
| --- | --- | --- |
| STX | 1 byte | 帧起始，固定 0x02 |
| Length | 3 bytes | 3 位 ASCII 十进制数字，`003`–`999` |
| , | 1 byte | 分隔符逗号，位于 `Length` 与 `Event Time` 之间 |
| Event Time | 23 bytes | `yyyy-MM-ddThh:mm:ss.fff`（毫秒前是小数点），24 小时制 |
| , | 1 byte | 分隔符逗号，位于 `Event Time` 与 `Event Level` 之间 |
| Event Level | 可变 | 不允许为空 |
| , | 1 byte | 分隔符逗号，位于 `Event Level` 与 `Object` 之间 |
| Object | 可变 | 不允许为空 |
| , | 1 byte | 分隔符逗号，位于 `Object` 与 `Event` 之间 |
| Event | 可变 | 不允许为空 |
| , | 1 byte | 分隔符逗号，位于 `Event` 与 `Event Description` 之间 |
| Event Description | 可变 | 第 5 个逗号之后的全部字节，可为空 |
| ETX | 1 byte | 帧结束，固定 0x03 |

`Length` 包含自身的 3 个字节和其后的全部 Payload 字节，不包含 `STX` 与 `ETX`；Payload 以分隔符 `,` 开头：

```text
Length = 3（Length 字段） + Payload 字节数
Payload = ,Event Time,Event Level,Object,Event,Event Description
```

Payload 本身不包含 `Length`。`Length` 的取值范围是 `003`–`999`，因此单帧 Payload 最大为 996 字节。

```text
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
| STX  | Length | , | Event Time | , | Event Level | , | Object | , | Event | , | Event Description | ETX  |
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
| 0x02 | 3 byte | 1 | 23 bytes   | 1 | 可变        | 1 | 可变   | 1 | 可变  | 1 | 可变              | 0x03 |
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
```

## 字段规则

Payload 以分隔符 `,` 开头，其后 4 个逗号把业务字段分成 5 段；第 5 个逗号（即第 4 个字段逗号）之后的全部字节都属于 Description。

| 字段 | 规则 |
| --- | --- |
| Event Time | 格式 `yyyy-MM-ddThh:mm:ss.fff`（毫秒前是小数点）；原样保存，不做时区转换 |
| Event Level | 通常为 `Trace`、`Debug`、`Info`、`Warn`、`Error`、`Fatal`；不做枚举校验 |
| Object | 事件对象；不允许为空 |
| Event | 事件名称或代码；不允许为空 |
| Event Description | 任意字节；可为空，也可包含逗号、UTF-8 中文或 0x02/0x03 字节 |

前四个业务字段（Event Time、Event Level、Object、Event）不允许为空。

## 示例

`<STX>`、`<ETX>` 分别表示 0x02、0x03：

```text
<STX> + "056" + ",2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started" + <ETX>
```

连接后的实际字节：

```text
<STX>056,2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started<ETX>
```

`Length` = 3（`056`）+ 1（分隔符 `,`）+ 23（Event Time）+ 5（`,Info`）+ 5（`,PLC1`）+ 5（`,E100`）+ 14（`,Motor started`）= 56。Payload 为 53 字节，以分隔符 `,` 开头，不含 `Length` 字段。

## 解包与重同步

1. 丢弃字节，直到遇到 `STX`。
2. 读取 3 个字节，必须全部是 ASCII 数字，且组合值在 `003`–`999` 之间。
3. 读取 `Length - 3` 个 Payload 字节（首个字节是分隔符 `,`），再要求下一字节为 `ETX`。Payload 中不包含 `Length` 字段。
4. 任一步失败（Length 非数字/超范围、ETX 不匹配、帧内读取超时）时，把刚才的 `STX` 当作伪起始字节，只丢弃这 1 个字节，然后从下一字节继续寻找 `STX`。协议错误绝不关闭连接。
5. `bufio.Reader` 缓冲区至少 4096 字节，保证最大帧不会因缓冲不足而阻塞。

帧内读取超时默认 5 秒；超时按候选帧失败处理并触发重同步，而不是关闭连接。

## 解析与失败帧

- 解析器校验 Payload 以分隔符 `,` 开头、其后至少 4 个逗号，以及 Event Time / Event Level / Object / Event 四个业务字段非空。
- 解析失败的帧只记录日志并计数，不写入数据库；解析失败不会关闭连接。
- 文本字段是合法 UTF-8 时原样保存；非法字节与控制字符转义为 `\xNN`。原始 Payload 字节始终可以通过 `hex_string` 查询。

## 存储

协议写入 `protocol_csv_ascii` 表（表名与协议名一致，旧版表名 `logs_a` 会自动迁移）：

| 列 | 类型 | 说明 |
| --- | --- | --- |
| id | INTEGER | 自增主键 |
| receive_time | TEXT | 接收时间，`yyyy-MM-ddThh:mm:ss.fff` |
| source | TEXT | `connection_name@remote_ip:remote_port` |
| event_time | TEXT | Event Time 字段 |
| event_level | TEXT | Event Level 字段 |
| object | TEXT | Object 字段 |
| event | TEXT | Event 字段 |
| description | TEXT | Event Description 字段 |
| hex_string | TEXT | Payload（不含 Length、STX/ETX，以分隔符 ',' 开头）的大写 HEX，查看详情时按需读取 |

`receive_time`、`event_time`、`event_level`、`object`、`event`、`source` 均有索引，供日志浏览与 SQL 查询高效筛选/排序。
