// Command simclient simulates an industrial device that continuously sends logs to the collector using Protocol A.
// It is used to validate the core data path of Phase 1: normal frames, coalesced packets, garbage bytes, fake STX,
// invalid Length, missing ETX, empty fields, and so on.
package main

import (
	"flag"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

func main() {
	var (
		addr     = flag.String("addr", "127.0.0.1:9000", "collector address")
		rate     = flag.Int("rate", 10, "messages sent per second")
		count    = flag.Int("count", 0, "total messages to send; 0 means keep sending")
		chaos    = flag.Bool("chaos", false, "periodically inject abnormal bytes/frames")
		interval = flag.Duration("flush-interval", time.Second, "stats output interval")
	)
	flag.Parse()
	if *rate <= 0 {
		fmt.Fprintln(os.Stderr, "-rate must be greater than 0")
		os.Exit(2)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	conn, err := net.Dial("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to connect to %s: %v\n", *addr, err)
		os.Exit(1)
	}
	defer conn.Close()
	fmt.Printf("connected to %s, rate %d msg/s, chaos mode=%v\n", *addr, *rate, *chaos)

	ticker := time.NewTicker(time.Second / time.Duration(*rate))
	defer ticker.Stop()
	report := time.NewTicker(*interval)
	defer report.Stop()

	var sent, abnormal int
	seq := 0
	start := time.Now()

	send := func(b []byte) bool {
		if _, err := conn.Write(b); err != nil {
			fmt.Fprintf(os.Stderr, "write failed: %v\n", err)
			return false
		}
		return true
	}

	for {
		select {
		case <-stop:
			fmt.Printf("stopped: sent %d messages, %d abnormal, elapsed %s\n", sent, abnormal, time.Since(start).Round(time.Millisecond))
			return
		case <-report.C:
			fmt.Printf("[%s] sent %d messages (%d abnormal)\n", time.Since(start).Round(time.Second), sent, abnormal)
		case <-ticker.C:
			seq++
			if *chaos && seq%17 == 0 {
				// Abnormal scenario: garbage prefix + fake STX + invalid Length + missing ETX + empty-field frame.
				if !send(abnormalBatch(seq)) {
					return
				}
				abnormal++
			}
			frame := buildFrame(time.Now(), seq)
			// Every 7 frames, concatenate two frames into one write to create a coalesced packet; both count as sent.
			if seq%7 == 0 {
				frame = append(frame, buildFrame(time.Now(), seq+1)...)
				sent++
			}
			if !send(frame) {
				return
			}
			sent++
			if *count > 0 && sent >= *count {
				fmt.Printf("done: sent %d messages\n", sent)
				return
			}
		}
	}
}

// formatEventTime outputs `yyyy-MM-ddThh:mm:ss.fff`.
func formatEventTime(t time.Time) string {
	return t.Format("2006-01-02T15:04:05.000")
}

// buildFrame builds one valid Protocol A frame.
func buildFrame(now time.Time, seq int) []byte {
	level := []string{"Trace", "Debug", "Info", "Warn", "Error"}[seq%5]
	desc := fmt.Sprintf("motor started seq=%d", seq)
	if seq%11 == 0 {
		// The Description contains commas, STX/ETX and invalid UTF-8 bytes.
		desc = fmt.Sprintf("a,b%c%c\xff\x00seq=%d", 0x02, 0x03, seq)
	}
	return makeFrame(formatEventTime(now),
		level, fmt.Sprintf("PLC%d", seq%3+1), fmt.Sprintf("E%03d", seq%100), desc)
}

// makeFrame builds a frame from fields; Length is computed from the total length (3 decimal digits).
// There is a comma separator between Length and Event Time, counted in the Payload.
func makeFrame(eventTime, level, object, event, desc string) []byte {
	body := "," + eventTime + "," + level + "," + object + "," + event + "," + desc
	total := 3 + len(body)
	if total > 999 {
		// Truncate an oversized body at a rune boundary to avoid splitting a UTF-8 character in half
		// (a truncated description would become invalid UTF-8).
		limit := 999 - 3
		for limit > 0 && !utf8.RuneStart(body[limit]) {
			limit--
		}
		body = body[:limit]
		total = 3 + len(body)
	}
	frame := make([]byte, 0, total+2)
	frame = append(frame, 0x02)
	frame = append(frame, fmt.Sprintf("%03d", total)...)
	frame = append(frame, body...)
	frame = append(frame, 0x03)
	return frame
}

// abnormalBatch returns bytes containing several kinds of anomalies, used to validate resync and parse-failure handling.
func abnormalBatch(seq int) []byte {
	var b strings.Builder
	b.WriteString("\x00\x01garbage") // garbage data without STX
	b.WriteByte(0x02)                // fake STX
	b.WriteString("ABC")             // invalid Length
	b.WriteByte(0x02)                // next fake STX
	b.WriteString("010,2026-11-05T21:49:00.123,Info,PLC1,E100,no etx")
	// missing ETX: length 010 also does not match, triggering resync
	valid := buildFrame(time.Now(), seq)
	b.Write(valid)
	if rand.Intn(2) == 0 {
		// A frame with empty leading fields: valid at the frame layer but fails parsing, so it is only logged, not stored.
		b.Write(makeFrame("", "Info", "PLC1", "E100", "empty event time"))
	}
	return []byte(b.String())
}
