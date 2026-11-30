package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// mpValue describes one value's exact byte range in the original MessagePack
// buffer. An edit only replaces a leaf, leaving every other byte intact.
type mpValue struct {
	Kind  string
	Text  string
	Start int
	End   int
	Items []*mpValue
	Pairs []mpPair
	code  byte
}

type mpPair struct {
	Key   *mpValue
	Value *mpValue
}

func (value *mpValue) Lookup(key string) *mpValue {
	if value == nil {
		return nil
	}
	for _, pair := range value.Pairs {
		if pair.Key.Kind == "string" && pair.Key.Text == key {
			return pair.Value
		}
	}
	return nil
}

const (
	mpNil = iota
	mpBool
	mpUint
	mpInt
	mpFloat
	mpString
	mpArray
	mpMap
	mpBinary
	mpExt
)

var (
	errMPTruncated = errors.New("truncated MessagePack value")
	errMPShape     = errors.New("MessagePack tree exceeds the editor's depth or node limit")
)

type mpToken struct {
	kind      int
	code      byte
	end       int
	bodyStart int
	count     int
	number    uint64
}

func decodeMessagePack(data []byte) (*mpValue, error) {
	value, end, err := mpDecode(data, 0)
	if err != nil {
		return nil, err
	}
	if end != len(data) {
		return nil, fmt.Errorf("trailing bytes after MessagePack value at byte %d", end)
	}
	return value, nil
}

// mpDecode reads one record at start. Returned offsets are relative to data.
func mpDecode(data []byte, start int) (*mpValue, int, error) {
	budget := 1_000_000
	value, err := mpReadValue(data, start, 0, &budget)
	if err != nil {
		return nil, start, fmt.Errorf("decode MessagePack at byte %d: %w", start, err)
	}
	return value, value.End, nil
}

func mpReadValue(data []byte, start, depth int, budget *int) (*mpValue, error) {
	if depth > 128 || *budget == 0 {
		return nil, errMPShape
	}
	*budget = *budget - 1

	token, err := mpReadToken(data, start)
	if err != nil {
		return nil, err
	}
	value := &mpValue{Start: start, End: token.end, code: token.code}
	switch token.kind {
	case mpNil:
		value.Kind = "nil"
		value.Text = "null"
	case mpBool:
		value.Kind = "bool"
		value.Text = strconv.FormatBool(token.code == 0xc3)
	case mpUint:
		value.Kind = "uint"
		value.Text = strconv.FormatUint(token.number, 10)
	case mpInt:
		value.Kind = "int"
		value.Text = strconv.FormatInt(int64(token.number), 10)
	case mpFloat:
		value.Kind = "float"
		if token.code == 0xca {
			value.Text = strconv.FormatFloat(float64(math.Float32frombits(uint32(token.number))), 'g', -1, 32)
		} else {
			value.Text = strconv.FormatFloat(math.Float64frombits(token.number), 'g', -1, 64)
		}
	case mpString:
		body := data[token.bodyStart:token.end]
		if !utf8.Valid(body) {
			value.Kind = "invalid string"
			return value, nil
		}
		value.Kind = "string"
		value.Text = string(body)
	case mpBinary:
		value.Kind = "binary"
	case mpExt:
		value.Kind = "extension"
	case mpArray:
		if token.count > len(data)-token.end {
			return nil, errMPTruncated
		}
		if token.count > *budget {
			return nil, errMPShape
		}
		value.Kind = "array"
		value.Items = make([]*mpValue, 0, token.count)
		for i := 0; i < token.count; i++ {
			child, err := mpReadValue(data, value.End, depth+1, budget)
			if err != nil {
				return nil, err
			}
			value.Items = append(value.Items, child)
			value.End = child.End
		}
	case mpMap:
		if token.count > (len(data)-token.end)/2 {
			return nil, errMPTruncated
		}
		if token.count > *budget/2 {
			return nil, errMPShape
		}
		value.Kind = "map"
		value.Pairs = make([]mpPair, 0, token.count)
		for i := 0; i < token.count; i++ {
			key, err := mpReadValue(data, value.End, depth+1, budget)
			if err != nil {
				return nil, err
			}
			child, err := mpReadValue(data, key.End, depth+1, budget)
			if err != nil {
				return nil, err
			}
			value.Pairs = append(value.Pairs, mpPair{Key: key, Value: child})
			value.End = child.End
		}
	}
	return value, nil
}

// mpSkip finds the end of a record without allocating values for its contents.
func mpSkip(data []byte, start int) (int, error) {
	pos := start
	for remaining := uint64(1); remaining > 0; remaining-- {
		token, err := mpReadToken(data, pos)
		if err != nil {
			return start, err
		}
		pos = token.end
		switch token.kind {
		case mpArray:
			remaining += uint64(token.count)
		case mpMap:
			remaining += 2 * uint64(token.count)
		}
		if remaining-1 > uint64(len(data)-pos) {
			return start, errMPTruncated
		}
	}
	return pos, nil
}

func mpMapHeader(data []byte, start int) (count, next int, err error) {
	token, err := mpReadToken(data, start)
	if err != nil {
		return 0, start, err
	}
	if token.kind != mpMap {
		return 0, start, fmt.Errorf("expected a MessagePack map at byte %d", start)
	}
	if token.count > (len(data)-token.end)/2 {
		return 0, start, errMPTruncated
	}
	return token.count, token.end, nil
}

func mpArrayHeader(data []byte, start int) (count, next int, err error) {
	token, err := mpReadToken(data, start)
	if err != nil {
		return 0, start, err
	}
	if token.kind != mpArray {
		return 0, start, fmt.Errorf("expected a MessagePack array at byte %d", start)
	}
	if token.count > len(data)-token.end {
		return 0, start, errMPTruncated
	}
	return token.count, token.end, nil
}

// mpDecodeBytes accepts a MessagePack binary record or Serde's Vec<u8> array.
// Binary data borrows the input buffer. Vec<u8> data gets its own backing array.
func mpDecodeBytes(data []byte, start int) ([]byte, int, error) {
	token, err := mpReadToken(data, start)
	if err != nil {
		return nil, start, err
	}
	if token.kind == mpBinary {
		return data[token.bodyStart:token.end], token.end, nil
	}
	if token.kind != mpArray {
		return nil, start, fmt.Errorf("expected a MessagePack byte array at byte %d", start)
	}
	if token.count > len(data)-token.end {
		return nil, start, errMPTruncated
	}
	values := make([]byte, token.count)
	pos := token.end
	for i := range values {
		if pos >= len(data) {
			return nil, start, errMPTruncated
		}
		code := data[pos]
		switch {
		case code <= 0x7f:
			values[i] = code
			pos++
		case code == 0xcc && pos+1 < len(data):
			values[i] = data[pos+1]
			pos += 2
		default:
			item, err := mpReadToken(data, pos)
			if err != nil {
				return nil, start, err
			}
			if (item.kind != mpUint && item.kind != mpInt) || item.number > 255 {
				return nil, start, fmt.Errorf("invalid MessagePack byte at byte %d", pos)
			}
			values[i] = byte(item.number)
			pos = item.end
		}
	}
	return values, pos, nil
}

func mpReadToken(data []byte, pos int) (mpToken, error) {
	if pos < 0 || pos >= len(data) {
		return mpToken{}, errMPTruncated
	}
	code := data[pos]
	pos++
	token := mpToken{code: code, end: pos}
	var width, payload int
	switch {
	case code <= 0x7f:
		token.kind, token.number = mpUint, uint64(code)
		return token, nil
	case code <= 0x8f:
		token.kind, token.count = mpMap, int(code&0x0f)
		return token, nil
	case code <= 0x9f:
		token.kind, token.count = mpArray, int(code&0x0f)
		return token, nil
	case code <= 0xbf:
		token.kind, payload = mpString, int(code&0x1f)
	case code >= 0xe0:
		token.kind, token.number = mpInt, uint64(int64(int8(code)))
		return token, nil
	default:
		switch code {
		case 0xc0:
			token.kind = mpNil
			return token, nil
		case 0xc2, 0xc3:
			token.kind = mpBool
			return token, nil
		case 0xc4, 0xc5, 0xc6:
			token.kind, width = mpBinary, 1<<(code-0xc4)
		case 0xc7, 0xc8, 0xc9:
			token.kind, width = mpExt, 1<<(code-0xc7)
		case 0xca, 0xcb:
			token.kind, width = mpFloat, 4<<(code-0xca)
		case 0xcc, 0xcd, 0xce, 0xcf:
			token.kind, width = mpUint, 1<<(code-0xcc)
		case 0xd0, 0xd1, 0xd2, 0xd3:
			token.kind, width = mpInt, 1<<(code-0xd0)
		case 0xd4, 0xd5, 0xd6, 0xd7, 0xd8:
			token.kind, payload = mpExt, 1<<(code-0xd4)
		case 0xd9, 0xda, 0xdb:
			token.kind, width = mpString, 1<<(code-0xd9)
		case 0xdc, 0xdd:
			token.kind, width = mpArray, 2<<(code-0xdc)
		case 0xde, 0xdf:
			token.kind, width = mpMap, 2<<(code-0xde)
		default:
			return mpToken{}, fmt.Errorf("invalid MessagePack tag 0x%02x at byte %d", code, pos-1)
		}
	}

	if width > 0 {
		if width > len(data)-pos {
			return mpToken{}, errMPTruncated
		}
		number := mpReadNumber(data[pos:pos+width], width)
		pos += width
		switch token.kind {
		case mpUint, mpFloat:
			token.number, token.end = number, pos
			return token, nil
		case mpInt:
			shift := uint(64 - 8*width)
			token.number = uint64(int64(number<<shift) >> shift)
			token.end = pos
			return token, nil
		case mpArray, mpMap:
			if number > uint64(len(data)-pos) {
				return mpToken{}, errMPTruncated
			}
			token.count, token.end = int(number), pos
			return token, nil
		default:
			if number > uint64(len(data)-pos) {
				return mpToken{}, errMPTruncated
			}
			payload = int(number)
		}
	}
	if token.kind == mpExt {
		pos++ // Extension type byte.
	}
	if pos > len(data) || payload > len(data)-pos {
		return mpToken{}, errMPTruncated
	}
	token.bodyStart, token.end = pos, pos+payload
	return token, nil
}

func mpReadNumber(data []byte, width int) uint64 {
	switch width {
	case 1:
		return uint64(data[0])
	case 2:
		return uint64(binary.BigEndian.Uint16(data))
	case 4:
		return uint64(binary.BigEndian.Uint32(data))
	default:
		return binary.BigEndian.Uint64(data)
	}
}

func encodeMPValue(value *mpValue, input string) ([]byte, error) {
	if value == nil {
		return nil, errors.New("missing MessagePack value")
	}
	trimmed := strings.TrimSpace(input)
	switch value.Kind {
	case "uint":
		number, err := strconv.ParseUint(trimmed, 10, 64)
		if err != nil {
			return nil, errors.New("enter a nonnegative whole number")
		}
		minimum := byte(0)
		if value.code >= 0xcc && value.code <= 0xcf {
			minimum = value.code
		}
		return mpAppendUnsigned(nil, number, minimum), nil
	case "int":
		number, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return nil, errors.New("enter a whole number")
		}
		minimum := byte(0)
		if value.code >= 0xd0 && value.code <= 0xd3 {
			minimum = value.code
		}
		return mpAppendSigned(nil, number, minimum), nil
	case "float":
		bits := 64
		if value.code == 0xca {
			bits = 32
		}
		number, err := strconv.ParseFloat(trimmed, bits)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, errors.New("enter a finite number in range")
		}
		if bits == 32 {
			return binary.BigEndian.AppendUint32([]byte{0xca}, math.Float32bits(float32(number))), nil
		}
		return binary.BigEndian.AppendUint64([]byte{0xcb}, math.Float64bits(number)), nil
	case "bool":
		switch strings.ToLower(trimmed) {
		case "true":
			return []byte{0xc3}, nil
		case "false":
			return []byte{0xc2}, nil
		default:
			return nil, errors.New("enter true or false")
		}
	case "string":
		if !utf8.ValidString(input) || uint64(len(input)) > math.MaxUint32 {
			return nil, errors.New("enter valid UTF-8 text that fits in a MessagePack string")
		}
		minimum := byte(0)
		if value.code >= 0xd9 && value.code <= 0xdb {
			minimum = value.code
		}
		return mpAppendText(nil, input, minimum), nil
	default:
		return nil, errors.New("this MessagePack value is read-only")
	}
}

func mpAppendBytes(dst, data []byte) []byte {
	dst = mpAppendArray(dst, len(data))
	for _, value := range data {
		if value > 0x7f {
			dst = append(dst, 0xcc)
		}
		dst = append(dst, value)
	}
	return dst
}

func mpAppendString(dst []byte, value string) []byte {
	return mpAppendText(dst, value, 0)
}

func mpAppendText(dst []byte, value string, minimum byte) []byte {
	size := len(value)
	switch {
	case size <= 31 && minimum == 0:
		dst = append(dst, 0xa0|byte(size))
	case size <= math.MaxUint8 && minimum <= 0xd9:
		dst = append(dst, 0xd9, byte(size))
	case size <= math.MaxUint16 && minimum <= 0xda:
		dst = binary.BigEndian.AppendUint16(append(dst, 0xda), uint16(size))
	default:
		dst = binary.BigEndian.AppendUint32(append(dst, 0xdb), uint32(size))
	}
	return append(dst, value...)
}

func mpAppendUint(dst []byte, value uint64) []byte {
	return mpAppendUnsigned(dst, value, 0)
}

func mpAppendUnsigned(dst []byte, value uint64, minimum byte) []byte {
	switch {
	case value <= 0x7f && minimum == 0:
		return append(dst, byte(value))
	case value <= math.MaxUint8 && minimum <= 0xcc:
		return append(dst, 0xcc, byte(value))
	case value <= math.MaxUint16 && minimum <= 0xcd:
		return binary.BigEndian.AppendUint16(append(dst, 0xcd), uint16(value))
	case value <= math.MaxUint32 && minimum <= 0xce:
		return binary.BigEndian.AppendUint32(append(dst, 0xce), uint32(value))
	default:
		return binary.BigEndian.AppendUint64(append(dst, 0xcf), value)
	}
}

func mpAppendSigned(dst []byte, value int64, minimum byte) []byte {
	switch {
	case value >= -32 && value <= 127 && minimum == 0:
		return append(dst, byte(value))
	case value >= math.MinInt8 && value <= math.MaxInt8 && minimum <= 0xd0:
		return append(dst, 0xd0, byte(value))
	case value >= math.MinInt16 && value <= math.MaxInt16 && minimum <= 0xd1:
		return binary.BigEndian.AppendUint16(append(dst, 0xd1), uint16(value))
	case value >= math.MinInt32 && value <= math.MaxInt32 && minimum <= 0xd2:
		return binary.BigEndian.AppendUint32(append(dst, 0xd2), uint32(value))
	default:
		return binary.BigEndian.AppendUint64(append(dst, 0xd3), uint64(value))
	}
}

func mpAppendMap(dst []byte, count int) []byte {
	return mpAppendCollection(dst, count, 0x80, 0xde)
}

func mpAppendArray(dst []byte, count int) []byte {
	return mpAppendCollection(dst, count, 0x90, 0xdc)
}

func mpAppendCollection(dst []byte, count int, fixTag, shortTag byte) []byte {
	switch {
	case count <= 15:
		return append(dst, fixTag|byte(count))
	case count <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(dst, shortTag), uint16(count))
	default:
		return binary.BigEndian.AppendUint32(append(dst, shortTag+1), uint32(count))
	}
}
