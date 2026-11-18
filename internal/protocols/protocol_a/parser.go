package protocol_a

import (
	"bytes"
	"errors"
	"fmt"

	"tcp-log-collector/internal/plugin"
)

// Parse errors (testable with errors.Is).
var (
	ErrNotEnoughCommas = errors.New("payload has fewer than 5 commas")
	ErrMalformedLayout = errors.New("malformed payload field layout")
	ErrEmptyField      = errors.New("the first four business fields must not be empty")
)

// Parse converts the Payload returned by the framing layer into a Record.
//
// The Payload does not include Length (the framing layer reads and validates
// it) and starts with the ',' separator between Length and Event Time:
// ,Event Time,Event Level,Object,Event,Event Description.
// The Payload has 5 commas in total: the first is the separator, the remaining
// 4 delimit the business fields, and all bytes after the 5th comma (possibly
// empty) form the Description.
func Parse(payload []byte) (Record, error) {
	if len(payload) == 0 || payload[0] != ',' {
		return Record{}, fmt.Errorf("%w: missing ',' separator after Length", ErrMalformedLayout)
	}

	var commas [4]int
	searchFrom := 1
	for i := 0; i < 4; i++ {
		idx := bytes.IndexByte(payload[searchFrom:], ',')
		if idx < 0 {
			return Record{}, fmt.Errorf("%w: only found %d of 4 field separators", ErrNotEnoughCommas, i)
		}
		commas[i] = searchFrom + idx
		searchFrom = commas[i] + 1
	}

	// The separator comma (first byte) plus the 4 field commas split the Payload
	// into 5 parts: Event Time, Level, Object, Event, Description.
	eventTime := payload[1:commas[0]]
	eventLevel := payload[commas[0]+1 : commas[1]]
	object := payload[commas[1]+1 : commas[2]]
	event := payload[commas[2]+1 : commas[3]]
	description := payload[commas[3]+1:]

	for _, f := range []struct {
		name  string
		value []byte
	}{
		{"Event Time", eventTime},
		{"Event Level", eventLevel},
		{"Object", object},
		{"Event", event},
	} {
		if len(f.value) == 0 {
			return Record{}, fmt.Errorf("%w: %s", ErrEmptyField, f.name)
		}
	}

	return Record{
		EventTime:   EncodeText(eventTime),
		EventLevel:  EncodeText(eventLevel),
		Object:      EncodeText(object),
		Event:       EncodeText(event),
		Description: EncodeText(description),
		HexPayload:  HexUpper(payload),
	}, nil
}

// EncodeText converts raw bytes to text (same rules as every protocol, see plugin.EncodeText).
func EncodeText(b []byte) string { return plugin.EncodeText(b) }

// HexUpper returns an uppercase, contiguous hexadecimal string without separators.
func HexUpper(b []byte) string { return plugin.HexUpper(b) }
