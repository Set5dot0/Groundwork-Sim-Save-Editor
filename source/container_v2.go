package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/klauspost/compress/zstd"
)

const (
	commitMarker      = "GWCOMMIT"
	commitTrailerSize = 96
	worldChunkSize    = 65536
	maxPatchSize      = worldChunkSize * 9
	maxPatchDepth     = 128
)

type commitLog struct {
	start          int
	end            int
	envelopeOffset int
	number         uint64
	envelope       []byte
	fields         []containerField
	body           []*chunkRef
}

type chunkRef struct {
	frameLo        int
	frameHi        int
	decoded        int
	encoded        int
	rawHash        [32]byte
	compressedHash [32]byte
	original       []byte
	base           *chunkRef
}

func findCommit(raw []byte, logStart int) (*commitLog, error) {
	if len(raw)-logStart < commitTrailerSize {
		return nil, errors.New("the Groundwork save has no complete commit")
	}
	for limit := len(raw); limit > logStart; {
		candidate := bytes.LastIndex(raw[logStart:limit], []byte(commitMarker))
		if candidate < 0 {
			break
		}
		at := logStart + candidate
		limit = at
		if len(raw)-at < commitTrailerSize {
			continue
		}
		trailer := raw[at : at+commitTrailerSize]
		trailerHash := sha256.Sum256(trailer[:64])
		if !bytes.Equal(trailerHash[:], trailer[64:]) {
			continue
		}
		offset := binary.LittleEndian.Uint64(trailer[8:16])
		length := binary.LittleEndian.Uint64(trailer[16:24])
		if offset < uint64(logStart) || offset > uint64(at) || length != uint64(at)-offset {
			continue
		}
		envelope := raw[int(offset):at]
		envelopeHash := sha256.Sum256(envelope)
		if !bytes.Equal(envelopeHash[:], trailer[32:64]) {
			return nil, errors.New("the latest Groundwork commit envelope failed its checksum")
		}
		return &commitLog{
			start:          logStart,
			end:            at + commitTrailerSize,
			envelopeOffset: int(offset),
			number:         binary.LittleEndian.Uint64(trailer[24:32]),
			envelope:       envelope,
		}, nil
	}
	return nil, errors.New("the Groundwork save has no valid commit")
}

func (c *saveContainer) readV2(logStart int, materializeWorld bool) error {
	log, err := findCommit(c.raw, logStart)
	if err != nil {
		return err
	}
	fields, end, err := containerMapFields(log.envelope, 0)
	if err != nil || end != len(log.envelope) {
		return errors.New("invalid Groundwork format 2 commit envelope")
	}
	log.fields = fields
	version, err := containerUint(log.envelope, fields, "version")
	if err != nil || version != 2 {
		return errors.New("unsupported Groundwork commit envelope version")
	}
	baseline, err := containerString(log.envelope, fields, "baseline")
	if err != nil || baseline != c.Baseline {
		return errors.New("the Groundwork save and commit baselines differ")
	}
	ext, err := readExtensions(fieldData(log.envelope, fields, "extensions"))
	if err != nil {
		return err
	}
	if err := log.readBody(fieldData(log.envelope, fields, "body")); err != nil {
		return err
	}
	if err := log.verifyFine(c.raw, fieldData(log.envelope, fields, "fine")); err != nil {
		return err
	}
	world, err := log.decodeWorld(c.raw, materializeWorld)
	if err != nil {
		return err
	}
	c.v2 = log
	c.world = world
	c.RecoveredTail = log.end != len(c.raw)
	c.initFields(fieldData(log.envelope, fields, "metadata"), ext)
	return nil
}

func (log *commitLog) readBody(data []byte) error {
	count, pos, err := mpArrayHeader(data, 0)
	if err != nil || count == 0 || count > len(data) || count > maxWorldSize/worldChunkSize*256 {
		return errors.New("invalid Groundwork world chunk list")
	}
	log.body = make([]*chunkRef, 0, count)
	for i := 0; i < count; i++ {
		ref, next, err := log.readRef(data, pos, log.envelopeOffset, 0)
		if err != nil {
			return fmt.Errorf("invalid world chunk %d: %w", i+1, err)
		}
		if ref.decoded > worldChunkSize || ref.encoded > maxPatchSize {
			return fmt.Errorf("unsupported size for world chunk %d", i+1)
		}
		log.body = append(log.body, ref)
		pos = next
	}
	if pos != len(data) {
		return errors.New("extra data after the world chunk list")
	}
	return nil
}

func (log *commitLog) readRef(data []byte, start int, before int, depth int) (*chunkRef, int, error) {
	if depth > maxPatchDepth {
		return nil, 0, errors.New("Groundwork chunk patch chain is too long")
	}
	fields, end, err := containerMapFields(data, start)
	if err != nil {
		return nil, 0, err
	}
	offset, err := containerUint(data, fields, "offset")
	if err != nil || offset < uint64(log.start) || offset >= uint64(before) {
		return nil, 0, errors.New("chunk offset is outside the available save data")
	}
	length, err := containerUint(data, fields, "length")
	if err != nil || length == 0 || length > uint64(before)-offset {
		return nil, 0, errors.New("chunk length is outside the available save data")
	}
	encoded, err := containerUint(data, fields, "encoded")
	if err != nil || encoded > maxWorldSize {
		return nil, 0, errors.New("invalid encoded chunk size")
	}
	decoded, err := containerUint(data, fields, "decoded")
	if err != nil || decoded > maxWorldSize {
		return nil, 0, errors.New("invalid decoded chunk size")
	}
	rawHash, err := containerBytes(data, fields, "raw_hash")
	if err != nil || len(rawHash) != 32 {
		return nil, 0, errors.New("invalid chunk raw checksum")
	}
	compressedHash, err := containerBytes(data, fields, "compressed_hash")
	if err != nil || len(compressedHash) != 32 {
		return nil, 0, errors.New("invalid chunk compressed checksum")
	}
	var base *chunkRef
	baseData := fieldData(data, fields, "base")
	if !bytes.Equal(baseData, []byte{0xc0}) {
		var baseEnd int
		base, baseEnd, err = log.readRef(baseData, 0, int(offset), depth+1)
		if err != nil {
			return nil, 0, err
		}
		if baseEnd != len(baseData) {
			return nil, 0, errors.New("extra data after a base chunk")
		}
	} else if decoded != encoded {
		return nil, 0, errors.New("unpatched chunk has incompatible sizes")
	}
	return &chunkRef{
		frameLo:        int(offset),
		frameHi:        int(offset + length),
		decoded:        int(decoded),
		encoded:        int(encoded),
		rawHash:        [32]byte(rawHash),
		compressedHash: [32]byte(compressedHash),
		original:       data[start:end:end],
		base:           base,
	}, end, nil
}

func (log *commitLog) verifyFine(raw, fine []byte) error {
	if len(fine) == 0 || bytes.Equal(fine, []byte{0xc0}) {
		return nil
	}
	fineFields, end, err := containerMapFields(fine, 0)
	if err != nil || end != len(fine) {
		return errors.New("invalid Groundwork fine terrain index")
	}
	tiles := fieldData(fine, fineFields, "tiles")
	if tiles == nil {
		return nil
	}
	count, pos, err := mpArrayHeader(tiles, 0)
	if err != nil || count > len(tiles)/4 {
		return errors.New("invalid Groundwork fine terrain tiles")
	}
	for i := 0; i < count; i++ {
		var fields int
		fields, pos, err = mpArrayHeader(tiles, pos)
		if err != nil || fields != 4 {
			return errors.New("invalid fine terrain tile")
		}
		for j := 0; j < 3; j++ {
			pos, err = mpSkip(tiles, pos)
			if err != nil {
				return err
			}
		}
		var ref *chunkRef
		ref, pos, err = log.readRef(tiles, pos, log.envelopeOffset, 0)
		if err != nil {
			return fmt.Errorf("invalid fine terrain tile %d: %w", i+1, err)
		}
		for ref != nil {
			if sha256.Sum256(raw[ref.frameLo:ref.frameHi]) != ref.compressedHash {
				return fmt.Errorf("fine terrain tile %d failed its chunk checksum", i+1)
			}
			ref = ref.base
		}
	}
	if pos != len(tiles) {
		return errors.New("extra data after fine terrain tiles")
	}
	return nil
}

func (log *commitLog) decodeWorld(raw []byte, materializeWorld bool) ([]byte, error) {
	total := 0
	for _, ref := range log.body {
		if ref.decoded > maxWorldSize-total {
			return nil, errors.New("the decompressed save world exceeds 1 GiB")
		}
		total += ref.decoded
	}
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20), zstd.WithDecodeAllCapLimit(true))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	var world []byte
	buffer := make([]byte, worldChunkSize)
	if materializeWorld {
		world = make([]byte, total)
	}
	offset := 0
	for i, ref := range log.body {
		next := offset + ref.decoded
		result := buffer[:ref.decoded:ref.decoded]
		if materializeWorld {
			result = world[offset:next:next]
		}
		if err := decodeAppliedChunk(result, raw, ref, decoder); err != nil {
			return nil, fmt.Errorf("could not read world chunk %d: %w", i+1, err)
		}
		offset = next
	}
	return world, nil
}

func decodeAppliedChunk(result, raw []byte, ref *chunkRef, decoder *zstd.Decoder) error {
	if ref.decoded != len(result) || ref.decoded > worldChunkSize || ref.encoded > maxPatchSize {
		return errors.New("incompatible world chunk size")
	}
	frame := raw[ref.frameLo:ref.frameHi]
	if sha256.Sum256(frame) != ref.compressedHash {
		return errors.New("compressed checksum failed")
	}
	if ref.base == nil {
		decoded, err := decoder.DecodeAll(frame, result[:0])
		if err != nil {
			return err
		}
		if len(decoded) != len(result) {
			return errors.New("decompressed chunk length disagrees with save metadata")
		}
		// DecodeAll appends to its input slice when the capacity is sufficient.
		copy(result, decoded)
	} else {
		patch, err := decoder.DecodeAll(frame, make([]byte, 0, ref.encoded))
		if err != nil {
			return err
		}
		if len(patch) != ref.encoded {
			return errors.New("decompressed patch length disagrees with save metadata")
		}
		baseLength := ref.base.decoded
		working := result
		if baseLength > len(result) {
			working = make([]byte, baseLength)
		}
		if err := decodeAppliedChunk(working[:baseLength:baseLength], raw, ref.base, decoder); err != nil {
			return err
		}
		clear(working[baseLength:])
		for len(patch) > 0 {
			if len(patch) < 8 {
				return errors.New("truncated world chunk patch")
			}
			at := int(binary.LittleEndian.Uint32(patch[:4]))
			count := int(binary.LittleEndian.Uint32(patch[4:8]))
			patch = patch[8:]
			if at > len(working) || count > len(working)-at || count > len(patch) {
				return errors.New("patch range falls outside its world chunk")
			}
			copy(working[at:at+count], patch[:count])
			patch = patch[count:]
		}
		copy(result, working)
	}
	if sha256.Sum256(result) != ref.rawHash {
		return errors.New("decompressed checksum failed")
	}
	return nil
}

func (c *saveContainer) writeV2(w io.Writer, world, metadata, extensions bool) error {
	log := c.v2
	if log.number == math.MaxUint64 {
		return errors.New("the Groundwork commit number cannot be increased")
	}
	var frames bytes.Buffer
	replacements := make(map[string][]byte, 3)
	if world {
		refs, err := c.rebuildChunks(&frames)
		if err != nil {
			return err
		}
		replacements["body"] = refs
	}
	if metadata {
		replacements["metadata"] = c.Metadata
	}
	if extensions {
		replacements["extensions"] = encodeExtensions(c.Extensions)
	}
	var envelope bytes.Buffer
	if err := writePatchedMap(&envelope, log.envelope, log.fields, replacements); err != nil {
		return err
	}
	trailer := make([]byte, commitTrailerSize)
	copy(trailer, commitMarker)
	binary.LittleEndian.PutUint64(trailer[8:], uint64(log.end)+uint64(frames.Len()))
	binary.LittleEndian.PutUint64(trailer[16:], uint64(envelope.Len()))
	binary.LittleEndian.PutUint64(trailer[24:], log.number+1)
	hash := sha256.Sum256(envelope.Bytes())
	copy(trailer[32:], hash[:])
	hash = sha256.Sum256(trailer[:64])
	copy(trailer[64:], hash[:])
	for _, part := range [][]byte{c.raw[:log.end], frames.Bytes(), envelope.Bytes(), trailer} {
		if err := writeContainerBytes(w, part); err != nil {
			return err
		}
	}
	return nil
}

type chunkIdentity struct {
	hash [32]byte
	size int
}

func (c *saveContainer) rebuildChunks(frames *bytes.Buffer) ([]byte, error) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderCRC(false), zstd.WithSingleSegment(false))
	if err != nil {
		return nil, err
	}
	defer encoder.Close()
	known := make(map[chunkIdentity][]byte, len(c.v2.body))
	for _, ref := range c.v2.body {
		known[chunkIdentity{hash: ref.rawHash, size: ref.decoded}] = ref.original
	}
	var refs []byte
	count := 0
	add := func(piece []byte) {
		key := chunkIdentity{hash: sha256.Sum256(piece), size: len(piece)}
		ref, ok := known[key]
		if !ok {
			frame := encoder.EncodeAll(piece, nil)
			offset := c.v2.end + frames.Len()
			frames.Write(frame)
			ref = encodeFullChunkRef(uint64(offset), uint64(len(frame)), uint64(len(piece)), key.hash, sha256.Sum256(frame))
			known[key] = ref
		}
		refs = append(refs, ref...)
		count++
	}
	add(c.worldHeader())
	for _, field := range c.worldFields {
		current := c.Sections[field.name]
		piece := c.world[field.start:field.end]
		if !bytes.Equal(current, c.world[field.value:field.end]) {
			piece = make([]byte, 0, field.value-field.start+len(current))
			piece = append(piece, c.world[field.start:field.value]...)
			piece = append(piece, current...)
		}
		for len(piece) > 0 {
			length := min(len(piece), worldChunkSize)
			add(piece[:length])
			piece = piece[length:]
		}
	}
	return append(mpAppendArray(nil, count), refs...), nil
}

func encodeFullChunkRef(offset, length, size uint64, raw, compressed [32]byte) []byte {
	out := mpAppendMap(nil, 7)
	out = mpAppendUint(mpAppendString(out, "offset"), offset)
	out = mpAppendUint(mpAppendString(out, "length"), length)
	out = mpAppendUint(mpAppendString(out, "decoded"), size)
	out = mpAppendUint(mpAppendString(out, "encoded"), size)
	out = mpAppendBytes(mpAppendString(out, "raw_hash"), raw[:])
	out = mpAppendBytes(mpAppendString(out, "compressed_hash"), compressed[:])
	out = append(mpAppendString(out, "base"), 0xc0)
	return out
}
