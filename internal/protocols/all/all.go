// Package all aggregates the built-in protocols, triggering each protocol
// package's init registration via blank imports. To add a protocol, append one
// import line here.
package all

import (
	_ "tcp-log-collector/internal/protocols/protocol_a"
)
