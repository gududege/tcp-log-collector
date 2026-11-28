package plc

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"tcp-log-collector/internal/config"
)

// S7 address parsing. The library-free representation maps to gos7 constants
// in s7.go; this file stays testable without a PLC.

// Area of an S7 address.
type s7Area string

const (
	areaPE s7Area = "pe" // process image inputs (I)
	areaPA s7Area = "pa" // process image outputs (Q)
	areaMK s7Area = "mk" // merkers (M)
	areaDB s7Area = "db" // data block (DBn)
)

// Width class of an S7 address.
type s7Width int

const (
	widthBit s7Width = iota
	widthByte
	widthWord
	widthDWord
)

func (w s7Width) size() int {
	switch w {
	case widthBit, widthByte:
		return 1
	case widthWord:
		return 2
	}
	return 4
}

// expectedAddrForm describes the address forms a data type accepts (error text).
func expectedAddrForm(typ string) string {
	switch typ {
	case config.VarTypeBool:
		return `bit addresses like I0.0, M2.3, DB1.DBX0.0`
	case config.VarTypeByte, config.VarTypeUSInt:
		return `byte addresses like IB0, QB1, MB2, DB1.DBB0`
	case config.VarTypeWord, config.VarTypeUInt, config.VarTypeInt:
		return `word addresses like IW0, QW2, MW4, DB1.DBW0`
	}
	return `double-word addresses like ID0, QD4, MD8, DB1.DBD0`
}

// widthForType is the S7 width class a data type needs.
func widthForType(typ string) (s7Width, error) {
	switch typ {
	case config.VarTypeBool:
		return widthBit, nil
	case config.VarTypeByte, config.VarTypeUSInt:
		return widthByte, nil
	case config.VarTypeWord, config.VarTypeUInt, config.VarTypeInt:
		return widthWord, nil
	case config.VarTypeDWord, config.VarTypeUDInt, config.VarTypeDInt, config.VarTypeReal:
		return widthDWord, nil
	}
	return 0, fmt.Errorf("data type %q is not supported by S7", typ)
}

// S7Address is the parsed form of an S7 address string.
type S7Address struct {
	Area  s7Area
	DB    int // DB number (areaDB only)
	Start int // byte offset
	Bit   int // bit index (widthBit only)
	Width s7Width
}

// Size is the number of bytes to transfer for the value (1 for bit/byte).
func (a *S7Address) Size() int { return a.Width.size() }

var (
	reDB   = regexp.MustCompile(`^DB(\d+)\.DB([XBWD])(\d+)(?:\.(\d))?$`)
	reArea = regexp.MustCompile(`^([IQM])([BWD]?)(\d+)(?:\.(\d))?$`)
)

// ParseS7Address parses an S7 address string for the given data type:
//
//	bit:   I0.0 / Q0.1 / M2.3 / DB1.DBX0.0
//	byte:  IB0 / QB1 / MB2 / DB1.DBB0
//	word:  IW0 / QW2 / MW4 / DB1.DBW0
//	dword: ID0 / QD4 / MD8 / DB1.DBD0
//
// The address width must match the data type (bool=bit, byte=byte,
// word/int=word, dword/dint/real=dword); byte offsets need no alignment.
func ParseS7Address(addr string, typ string) (*S7Address, error) {
	width, err := widthForType(typ)
	if err != nil {
		return nil, err
	}
	s := strings.ToUpper(strings.TrimSpace(addr))
	if s == "" {
		return nil, fmt.Errorf("address must not be empty")
	}

	var out S7Address
	if m := reDB.FindStringSubmatch(s); m != nil {
		out.Area = areaDB
		if out.DB, err = strconv.Atoi(m[1]); err != nil || out.DB <= 0 || out.DB > 65535 {
			return nil, fmt.Errorf("invalid DB number in %q (1..65535)", addr)
		}
		out.Start, err = strconv.Atoi(m[3])
		if err != nil || out.Start < 0 || out.Start > 65535 {
			return nil, fmt.Errorf("invalid byte offset in %q", addr)
		}
		switch m[2] {
		case "X":
			out.Width = widthBit
			if m[4] == "" {
				return nil, fmt.Errorf("bit address %q needs a bit index (DBn.DBX<byte>.<bit>)", addr)
			}
			if out.Bit, err = strconv.Atoi(m[4]); err != nil || out.Bit > 7 {
				return nil, fmt.Errorf("bit index in %q must be 0..7", addr)
			}
		case "B":
			out.Width = widthByte
		case "W":
			out.Width = widthWord
		case "D":
			out.Width = widthDWord
		}
	} else if m := reArea.FindStringSubmatch(s); m != nil {
		switch m[1] {
		case "I":
			out.Area = areaPE
		case "Q":
			out.Area = areaPA
		case "M":
			out.Area = areaMK
		}
		out.Start, err = strconv.Atoi(m[3])
		if err != nil || out.Start < 0 || out.Start > 65535 {
			return nil, fmt.Errorf("invalid byte offset in %q", addr)
		}
		switch m[2] {
		case "": // I0 / M0: bit access, the bit index is required
			out.Width = widthBit
			if m[4] == "" {
				return nil, fmt.Errorf("bit address %q needs a bit index (I<Q|M><byte>.<bit>)", addr)
			}
			if out.Bit, err = strconv.Atoi(m[4]); err != nil || out.Bit > 7 {
				return nil, fmt.Errorf("bit index in %q must be 0..7", addr)
			}
		case "B":
			out.Width = widthByte
		case "W":
			out.Width = widthWord
		case "D":
			out.Width = widthDWord
		}
		if m[4] != "" && out.Width != widthBit {
			return nil, fmt.Errorf("only bit addresses take a bit index (%q)", addr)
		}
	} else {
		return nil, fmt.Errorf("unsupported address %q", addr)
	}

	if out.Width != width {
		return nil, fmt.Errorf("address %q is a %s address; %s needs %s",
			addr, widthName(out.Width), typ, expectedAddrForm(typ))
	}
	return &out, nil
}

func widthName(w s7Width) string {
	switch w {
	case widthBit:
		return "bit"
	case widthByte:
		return "byte"
	case widthWord:
		return "word"
	}
	return "double-word"
}
