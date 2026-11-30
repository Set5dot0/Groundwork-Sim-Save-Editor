package main

// Groundwork save container layout adapted from veilednet/groundwork-save-editor.
// The format reference's MIT notice is included with this program.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"

	"github.com/klauspost/compress/zstd"
)

const (
	saveMagic    = "GRNDW001"
	logMagic     = "GRNDW002"
	maxWorldSize = 1 << 30
)

type containerField struct {
	name  string
	start int
	value int
	end   int
}

type saveContainer struct {
	Version      int
	Baseline     string
	Metadata     []byte
	Extensions   map[string][]byte
	Sections     map[string][]byte
	SectionOrder []string
	// Trailing incomplete or invalid commit bytes, skipped in format 2.
	RecoveredTail bool

	raw                []byte
	v1Payload          []byte
	v2                 *commitLog
	world              []byte
	worldFields        []containerField
	originalMetadata   []byte
	originalExtensions map[string][]byte
}

func openContainer(path string) (*saveContainer, error) {
	raw, err := readSaveFile(path)
	if err != nil {
		return nil, err
	}
	return decodeContainer(raw, true)
}

func verifyContainer(path string) error {
	raw, err := readSaveFile(path)
	if err != nil {
		return err
	}
	container, err := decodeContainer(raw, false)
	if err == nil && container.RecoveredTail {
		return errors.New("the written save contains an incomplete commit")
	}
	return err
}

func readSaveFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("select a Groundwork Simulator save file")
	}
	return os.ReadFile(path)
}

func decodeContainer(raw []byte, materializeWorld bool) (*saveContainer, error) {
	fields, end, err := containerMapFields(raw, 0)
	if err != nil {
		return nil, fmt.Errorf("could not read the Groundwork save header: %w", err)
	}
	magic, err := containerBytes(raw, fields, "magic")
	if err != nil || string(magic) != saveMagic {
		return nil, errors.New("this file is not a Groundwork Simulator save")
	}
	version, err := containerUint(raw, fields, "format_version")
	if err != nil {
		return nil, err
	}
	baseline, err := containerString(raw, fields, "baseline")
	if err != nil {
		return nil, err
	}
	c := &saveContainer{Version: int(version), Baseline: baseline, raw: raw}
	switch version {
	case 1:
		if end != len(raw) {
			return nil, errors.New("unexpected data after the Groundwork format 1 save")
		}
		err = c.readV1(fields, materializeWorld)
	case 2:
		if !bytes.HasPrefix(raw[end:], []byte(logMagic)) {
			return nil, errors.New("missing Groundwork format 2 signature")
		}
		err = c.readV2(end+len(logMagic), materializeWorld)
	default:
		return nil, fmt.Errorf("Groundwork save format %d is unsupported", version)
	}
	if err != nil {
		return nil, err
	}
	if materializeWorld {
		if err := c.indexWorld(); err != nil {
			return nil, fmt.Errorf("invalid saved world: %w", err)
		}
	}
	return c, nil
}

func (c *saveContainer) readV1(fields []containerField, materializeWorld bool) error {
	payload, err := containerBytes(c.raw, fields, "compressed_world_payload")
	if err != nil {
		return err
	}
	ext, err := readExtensions(fieldData(c.raw, fields, "extension_payloads"))
	if err != nil {
		return err
	}
	checksum, err := containerBytes(c.raw, fields, "checksum_sha256")
	if err != nil {
		return err
	}
	expected := v1Checksum(payload, ext)
	if !bytes.Equal(checksum, expected[:]) {
		return errors.New("the Groundwork save checksum does not match its contents")
	}
	decoder, err := zstd.NewReader(bytes.NewReader(payload), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxWorldSize))
	if err != nil {
		return err
	}
	defer decoder.Close()
	bounded := io.LimitReader(decoder, maxWorldSize+1)
	if !materializeWorld {
		length, err := io.Copy(io.Discard, bounded)
		return validateWorldDecompression(length, err)
	}
	world, err := io.ReadAll(bounded)
	if err := validateWorldDecompression(int64(len(world)), err); err != nil {
		return err
	}
	c.v1Payload = payload
	c.world = world
	c.initFields(fieldData(c.raw, fields, "metadata"), ext)
	return nil
}

func validateWorldDecompression(length int64, err error) error {
	if err != nil {
		return fmt.Errorf("could not decompress the Groundwork world: %w", err)
	}
	if length > maxWorldSize {
		return errors.New("the decompressed save world exceeds 1 GiB")
	}
	return nil
}

func (c *saveContainer) initFields(metadata []byte, ext map[string][]byte) {
	c.originalMetadata = metadata
	c.Metadata = metadata
	c.originalExtensions = ext
	c.Extensions = make(map[string][]byte, len(ext))
	for name, value := range ext {
		c.Extensions[name] = value
	}
}

func (c *saveContainer) indexWorld() error {
	fields, end, err := containerMapFields(c.world, 0)
	if err != nil {
		return err
	}
	if end != len(c.world) {
		return errors.New("unexpected data after the world map")
	}
	c.worldFields = fields
	c.Sections = make(map[string][]byte, len(fields))
	for _, field := range fields {
		c.SectionOrder = append(c.SectionOrder, field.name)
		c.Sections[field.name] = c.world[field.value:field.end:field.end]
	}
	return nil
}

func (c *saveContainer) worldHeader() []byte {
	if len(c.worldFields) == 0 {
		return c.world
	}
	return c.world[:c.worldFields[0].start]
}

func (c *saveContainer) changedWorld() (bool, error) {
	if len(c.Sections) != len(c.worldFields) {
		return false, errors.New("world sections cannot be added or removed")
	}
	changed := false
	for _, field := range c.worldFields {
		current, ok := c.Sections[field.name]
		if !ok {
			return false, fmt.Errorf("world section %q is missing", field.name)
		}
		if bytes.Equal(current, c.world[field.value:field.end]) {
			continue
		}
		end, err := mpSkip(current, 0)
		if err != nil || end != len(current) {
			return false, fmt.Errorf("world section %q has an invalid edit", field.name)
		}
		changed = true
	}
	return changed, nil
}

func (c *saveContainer) changes() (world, metadata, extensions bool, err error) {
	world, err = c.changedWorld()
	if err != nil {
		return
	}
	metadata = !bytes.Equal(c.Metadata, c.originalMetadata)
	if metadata {
		end, skipErr := mpSkip(c.Metadata, 0)
		if skipErr != nil || end != len(c.Metadata) {
			err = errors.New("invalid save metadata edits")
			return
		}
	}
	extensions = len(c.Extensions) != len(c.originalExtensions)
	for name, value := range c.Extensions {
		original, ok := c.originalExtensions[name]
		extensions = extensions || !ok || !bytes.Equal(value, original)
	}
	return
}

func (c *saveContainer) writeTo(w io.Writer) error {
	world, metadata, extensions, err := c.changes()
	if err != nil {
		return err
	}
	if !world && !metadata && !extensions {
		end := len(c.raw)
		if c.v2 != nil {
			end = c.v2.end
		}
		return writeContainerBytes(w, c.raw[:end])
	}
	if c.Version == 1 {
		return c.writeV1(w, world, metadata, extensions)
	}
	return c.writeV2(w, world, metadata, extensions)
}

func (c *saveContainer) writeV1(w io.Writer, world, metadata, extensions bool) error {
	payload := c.v1Payload
	replacements := make(map[string][]byte, 4)
	if world {
		var compressed bytes.Buffer
		encoder, err := zstd.NewWriter(&compressed, zstd.WithEncoderConcurrency(1), zstd.WithEncoderCRC(false))
		if err != nil {
			return err
		}
		if err := c.writeWorld(encoder); err != nil {
			encoder.Close()
			return err
		}
		if err := encoder.Close(); err != nil {
			return err
		}
		payload = compressed.Bytes()
		replacements["compressed_world_payload"] = mpAppendBytes(nil, payload)
	}
	if metadata {
		replacements["metadata"] = c.Metadata
	}
	if extensions {
		replacements["extension_payloads"] = encodeExtensions(c.Extensions)
	}
	if world || extensions {
		checksum := v1Checksum(payload, c.Extensions)
		replacements["checksum_sha256"] = mpAppendBytes(nil, checksum[:])
	}
	fields, _, err := containerMapFields(c.raw, 0)
	if err != nil {
		return err
	}
	return writePatchedMap(w, c.raw, fields, replacements)
}

func (c *saveContainer) writeWorld(w io.Writer) error {
	if err := writeContainerBytes(w, c.worldHeader()); err != nil {
		return err
	}
	for _, field := range c.worldFields {
		if err := writeContainerBytes(w, c.world[field.start:field.value]); err != nil {
			return err
		}
		if err := writeContainerBytes(w, c.Sections[field.name]); err != nil {
			return err
		}
	}
	return nil
}

func writeContainerBytes(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func writePatchedMap(w io.Writer, raw []byte, fields []containerField, replacements map[string][]byte) error {
	cursor := 0
	used := 0
	for _, field := range fields {
		value, ok := replacements[field.name]
		if !ok {
			continue
		}
		if err := writeContainerBytes(w, raw[cursor:field.value]); err != nil {
			return err
		}
		if err := writeContainerBytes(w, value); err != nil {
			return err
		}
		cursor = field.end
		used++
	}
	if used != len(replacements) {
		return errors.New("save header is missing a field needed for the edit")
	}
	return writeContainerBytes(w, raw[cursor:])
}

func containerMapFields(raw []byte, start int) ([]containerField, int, error) {
	count, pos, err := mpMapHeader(raw, start)
	if err != nil {
		return nil, 0, err
	}
	if count > len(raw)/2 || count > 1<<20 {
		return nil, 0, errors.New("unreasonable MessagePack map size")
	}
	out := make([]containerField, 0, count)
	seen := make(map[string]struct{}, count)
	for i := 0; i < count; i++ {
		key, startValue, err := mpDecode(raw, pos)
		if err != nil || key.Kind != "string" {
			return nil, 0, fmt.Errorf("expected a text key at byte %d", pos)
		}
		if _, ok := seen[key.Text]; ok {
			return nil, 0, fmt.Errorf("duplicate field %q", key.Text)
		}
		seen[key.Text] = struct{}{}
		end, err := mpSkip(raw, startValue)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid field %q: %w", key.Text, err)
		}
		out = append(out, containerField{name: key.Text, start: pos, value: startValue, end: end})
		pos = end
	}
	return out, pos, nil
}

func fieldData(raw []byte, fields []containerField, name string) []byte {
	for _, field := range fields {
		if field.name == name {
			return raw[field.value:field.end:field.end]
		}
	}
	return nil
}

func containerBytes(raw []byte, fields []containerField, name string) ([]byte, error) {
	data := fieldData(raw, fields, name)
	out, end, err := mpDecodeBytes(data, 0)
	if err != nil || end != len(data) {
		return nil, fmt.Errorf("invalid or missing byte field %q", name)
	}
	return out, nil
}

func containerUint(raw []byte, fields []containerField, name string) (uint64, error) {
	data := fieldData(raw, fields, name)
	value, end, err := mpDecode(data, 0)
	if err != nil || end != len(data) || (value.Kind != "int" && value.Kind != "uint") {
		return 0, fmt.Errorf("invalid or missing unsigned field %q", name)
	}
	return strconv.ParseUint(value.Text, 10, 64)
}

func containerString(raw []byte, fields []containerField, name string) (string, error) {
	data := fieldData(raw, fields, name)
	value, end, err := mpDecode(data, 0)
	if err != nil || end != len(data) || value.Kind != "string" {
		return "", fmt.Errorf("invalid or missing text field %q", name)
	}
	return value.Text, nil
}

func readExtensions(raw []byte) (map[string][]byte, error) {
	out := make(map[string][]byte)
	if len(raw) == 0 || bytes.Equal(raw, []byte{0xc0}) {
		return out, nil
	}
	fields, end, err := containerMapFields(raw, 0)
	if err != nil {
		return nil, fmt.Errorf("invalid save extensions: %w", err)
	}
	if end != len(raw) {
		return nil, errors.New("unexpected data after save extensions")
	}
	for _, field := range fields {
		value, err := containerBytes(raw, fields, field.name)
		if err != nil {
			return nil, err
		}
		out[field.name] = value
	}
	return out, nil
}

func sortedExtensionKeys(ext map[string][]byte) []string {
	keys := make([]string, 0, len(ext))
	for name := range ext {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	return keys
}

func encodeExtensions(ext map[string][]byte) []byte {
	out := mpAppendMap(nil, len(ext))
	for _, name := range sortedExtensionKeys(ext) {
		out = mpAppendString(out, name)
		out = mpAppendBytes(out, ext[name])
	}
	return out
}

func v1Checksum(payload []byte, ext map[string][]byte) [32]byte {
	h := sha256.New()
	h.Write(payload)
	var length [8]byte
	for _, name := range sortedExtensionKeys(ext) {
		binary.LittleEndian.PutUint64(length[:], uint64(len(name)))
		h.Write(length[:])
		h.Write([]byte(name))
		binary.LittleEndian.PutUint64(length[:], uint64(len(ext[name])))
		h.Write(length[:])
		h.Write(ext[name])
	}
	return [32]byte(h.Sum(nil))
}
