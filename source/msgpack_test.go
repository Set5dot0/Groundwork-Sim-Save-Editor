package main

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

func TestMessagePackRangesAndSurgicalEdit(t *testing.T) {
	source := []byte{
		0x82,
		0xa4, 'f', 'u', 'e', 'l', 0xca, 0x42, 0x20, 0x00, 0x00,
		0xa5, 'o', 't', 'h', 'e', 'r', 0x94,
		0xc4, 0x03, 0xff, 0x00, 0x42,
		0xd4, 0x07, 0xff,
		0xd0, 0xfe,
		0xc0,
	}
	root, err := decodeMessagePack(source)
	if err != nil {
		t.Fatal(err)
	}
	fuel := root.Lookup("fuel")
	if fuel.Kind != "float" || fuel.Text != "40" || fuel.Start != 6 || fuel.End != 11 {
		t.Fatalf("fuel = %#v", fuel)
	}
	other := root.Lookup("other")
	if other.Kind != "array" || len(other.Items) != 4 || other.End != len(source) {
		t.Fatalf("other = %#v", other)
	}
	for index, kind := range []string{"binary", "extension", "int", "nil"} {
		if other.Items[index].Kind != kind {
			t.Errorf("item %d kind = %s, want %s", index, other.Items[index].Kind, kind)
		}
	}
	encoded, err := encodeMPValue(fuel, "83.25")
	if err != nil || len(encoded) != 5 || encoded[0] != 0xca {
		t.Fatalf("encoding = %x, %v", encoded, err)
	}
	modified := bytes.Join([][]byte{source[:fuel.Start], encoded, source[fuel.End:]}, nil)
	updated, err := decodeMessagePack(modified)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Lookup("fuel").Text; got != "83.25" || !bytes.Equal(source[other.Start:other.End], modified[other.Start:other.End]) {
		t.Fatalf("edited fuel = %s, unmodified bytes = %v", got, bytes.Equal(source[other.Start:], modified[other.Start:]))
	}
}

func TestMessagePackMaintainsValueTypes(t *testing.T) {
	cases := []struct {
		source []byte
		input  string
		want   []byte
	}{
		{source: []byte{0xcf, 0, 0, 0, 0, 0, 0, 0, 3}, input: "5", want: []byte{0xcf, 0, 0, 0, 0, 0, 0, 0, 5}},
		{source: []byte{0xcc, 200}, input: "256", want: []byte{0xcd, 0x01, 0x00}},
		{source: []byte{0xd1, 0xff, 0xf0}, input: "-4294967296", want: []byte{0xd3, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0}},
		{source: []byte{0xd0, 0x01}, input: "1", want: []byte{0xd0, 0x01}},
		{source: []byte{0xfe}, input: "-1", want: []byte{0xff}},
		{source: []byte{0xc3}, input: " false ", want: []byte{0xc2}},
		{source: []byte{0xd9, 1, 'x'}, input: " あ ", want: []byte{0xd9, 5, ' ', 0xe3, 0x81, 0x82, ' '}},
	}
	for _, tc := range cases {
		source, err := decodeMessagePack(tc.source)
		if err != nil {
			t.Fatal(err)
		}
		got, err := encodeMPValue(source, tc.input)
		if err != nil || !bytes.Equal(got, tc.want) {
			t.Errorf("encoding %x with %q = %x, %v, want %x", tc.source, tc.input, got, err, tc.want)
		}
	}
	float, err := decodeMessagePack([]byte{0xcb, 0, 0, 0, 0, 0, 0, 0, 0})
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"NaN", "+Inf", "-Inf", "1e309", "not a number"} {
		if _, err := encodeMPValue(float, invalid); err == nil {
			t.Errorf("accepted invalid float %q", invalid)
		}
	}
}

func TestMessagePackStreamAndByteArrays(t *testing.T) {
	target := []byte{0x03, 0x7f, 0x80, 0xff}
	source := mpAppendMap(nil, 2)
	source = mpAppendString(source, "bytes")
	source = mpAppendBytes(source, target)
	source = mpAppendString(source, "maximum")
	source = mpAppendUint(source, math.MaxUint64)
	count, pos, err := mpMapHeader(source, 0)
	if err != nil || count != 2 || pos != 1 {
		t.Fatalf("map header = %d, %d, %v", count, pos, err)
	}
	_, pos, err = mpDecode(source, pos)
	if err != nil {
		t.Fatal(err)
	}
	skipEnd, err := mpSkip(source, pos)
	if err != nil {
		t.Fatal(err)
	}
	read, end, err := mpDecodeBytes(source, pos)
	if err != nil || end != skipEnd || !bytes.Equal(read, target) {
		t.Fatalf("decoded array = %x, %d, %v", read, end, err)
	}
	binary := append([]byte{0xc4, 4}, target...)
	read, end, err = mpDecodeBytes(binary, 0)
	if err != nil || end != len(binary) || !bytes.Equal(read, target) {
		t.Fatalf("decoded binary = %x, %d, %v", read, end, err)
	}
	root, err := decodeMessagePack(source)
	if err != nil || root.Lookup("maximum").Text != "18446744073709551615" {
		t.Fatalf("maximum integer did not round trip: %v, %v", root, err)
	}
}

func TestMessagePackMalformedData(t *testing.T) {
	broken := [][]byte{
		{}, {0xc1}, {0x82, 0xa0, 0x00}, {0x01, 0x02}, {0xd4}, {0xd4, 0xff},
		{0xd9, 0xff}, {0xdd, 0xff, 0xff, 0xff, 0xff}, {0xca, 0, 0, 0},
	}
	for _, source := range broken {
		if _, err := decodeMessagePack(source); err == nil {
			t.Errorf("accepted malformed record %x", source)
		}
	}
	deep := append([]byte(strings.Repeat("\x91", 129)), 0x00)
	if _, err := decodeMessagePack(deep); err == nil {
		t.Errorf("accepted excessively deep tree")
	}
	if end, err := mpSkip(deep, 0); err != nil || end != len(deep) {
		t.Errorf("could not skip deep but valid tree: %d, %v", end, err)
	}
	if _, _, err := mpDecodeBytes([]byte{0x91, 0xcd, 0x01, 0x00}, 0); err == nil {
		t.Error("accepted byte array value above 255")
	}
}
