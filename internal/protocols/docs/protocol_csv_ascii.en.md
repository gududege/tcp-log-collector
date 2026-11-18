# Protocol_CSV_ASCII

`Protocol_CSV_ASCII` is a length-prefixed, comma-separated ASCII protocol carried over TCP. Each frame starts with `STX` (0x02) and ends with `ETX` (0x03). The 3-byte ASCII `Length` field tells the receiver the total number of bytes in the `Length` field plus the payload.

## Frame format

Fields appear in the following order. A 1-byte separator `,` sits between every two adjacent fields:

| Field | Size | Description |
| --- | --- | --- |
| STX | 1 byte | Start of frame, fixed 0x02 |
| Length | 3 bytes | Three ASCII decimal digits, `003`–`999` |
| , | 1 byte | Separator between `Length` and `Event Time` |
| Event Time | 23 bytes | `yyyy-MM-ddThh:mm:ss.fff` (dot before milliseconds), 24-hour clock |
| , | 1 byte | Separator between `Event Time` and `Event Level` |
| Event Level | Variable | Must not be empty |
| , | 1 byte | Separator between `Event Level` and `Object` |
| Object | Variable | Must not be empty |
| , | 1 byte | Separator between `Object` and `Event` |
| Event | Variable | Must not be empty |
| , | 1 byte | Separator between `Event` and `Event Description` |
| Event Description | Variable | Everything after the fifth comma; may be empty |
| ETX | 1 byte | End of frame, fixed 0x03 |

`Length` counts its own three bytes and every payload byte after them; it excludes `STX` and `ETX`. The payload starts with the separator `,`:

```text
Length = 3 (Length field) + payload bytes
Payload = ,Event Time,Event Level,Object,Event,Event Description
```

The payload itself does not contain `Length`. `Length` ranges from `003` to `999`, so a payload is at most 996 bytes.

```text
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
| STX  | Length | , | Event Time | , | Event Level | , | Object | , | Event | , | Event Description | ETX  |
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
| 0x02 | 3 byte | 1 | 23 bytes   | 1 | Variable    | 1 | Var.   | 1 | Var.  | 1 | Variable          | 0x03 |
+------+--------+---+------------+---+-------------+---+--------+---+-------+---+-------------------+------+
```

## Field rules

The payload starts with the separator `,`, followed by four commas that split the business fields into five parts. Everything after the fifth comma (the fourth field comma) is the description.

| Field | Rules |
| --- | --- |
| Event Time | `yyyy-MM-ddThh:mm:ss.fff` (dot before milliseconds); stored verbatim without timezone conversion |
| Event Level | Usually `Trace`, `Debug`, `Info`, `Warn`, `Error`, `Fatal`; not restricted to a fixed list |
| Object | Event object; must not be empty |
| Event | Event name or code; must not be empty |
| Event Description | Arbitrary bytes; may be empty and may contain commas, UTF-8 text, or 0x02/0x03 bytes |

The first four business fields (Event Time, Event Level, Object, Event) must not be empty.

## Example

`<STX>` and `<ETX>` stand for 0x02 and 0x03:

```text
<STX> + "056" + ",2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started" + <ETX>
```

The actual bytes on the wire:

```text
<STX>056,2026-11-05T21:49:00.123,Info,PLC1,E100,Motor started<ETX>
```

`Length` = 3 (`056`) + 1 (separator `,`) + 23 (Event Time) + 5 (`,Info`) + 5 (`,PLC1`) + 5 (`,E100`) + 14 (`,Motor started`) = 56. The payload is 53 bytes, starts with the separator `,`, and excludes the `Length` field.

## Framing and resynchronization

1. Discard bytes until `STX` is found.
2. Read three bytes; they must all be ASCII digits and form a value from `003` to `999`.
3. Read `Length - 3` payload bytes (the first one is the separator `,`), then require the next byte to be `ETX`. The payload does not contain the `Length` field.
4. If any step fails (non-numeric or out-of-range length, `ETX` mismatch, intra-frame timeout), treat that `STX` as a false start and discard only that single byte, then keep scanning from the next byte. Protocol errors never close the connection.
5. `bufio.Reader` buffers at least 4096 bytes so a maximum frame fits without blocking.

The default intra-frame timeout is 5 seconds. A timeout is treated as a failed candidate frame and triggers resynchronization rather than a connection close.

## Parsing and failed frames

- The parser validates that the payload starts with the separator `,` followed by at least four commas, and that the Event Time / Event Level / Object / Event fields are non-empty.
- Frames that fail to parse are logged and counted, but are never written to the database; parsing failures never close the connection.
- Text fields are stored as UTF-8 when valid; invalid bytes and control characters are escaped as `\xNN`. The exact payload bytes remain available through `hex_string`.

## Storage

The protocol writes to the `protocol_csv_ascii` table (the table name matches the protocol name; the legacy `logs_a` table is migrated automatically):

| Column | Type | Description |
| --- | --- | --- |
| id | INTEGER | Auto-increment primary key |
| receive_time | TEXT | Receive time, `yyyy-MM-ddThh:mm:ss.fff` |
| source | TEXT | `connection_name@remote_ip:remote_port` |
| event_time | TEXT | Event Time field |
| event_level | TEXT | Event Level field |
| object | TEXT | Object field |
| event | TEXT | Event field |
| description | TEXT | Event Description field |
| hex_string | TEXT | Uppercase HEX of the payload (excluding `Length` and `STX`/`ETX`, starting with the separator `,`), queried on demand |

Indexes cover `receive_time`, `event_time`, `event_level`, `object`, `event`, and `source`, so the Log Viewer and SQL Explorer can filter and sort efficiently.
