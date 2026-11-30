package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	campaignExtension = "groundwork-simulator-campaign-v1"
	maxSectionBytes   = 8_000_000
	maxFields         = 30_000
)

type Field struct {
	ID, Label, Group, Value, Kind, Description string
	ReadOnly                                   bool
}

type fieldEntry struct {
	Field
	value func() string
	set   func(string) error
}

type binaryFields struct {
	original []byte
	patches  map[int]valuePatch
}

type valuePatch struct {
	start, end int
	data       []byte
}

type jsonFields struct {
	root  *any
	dirty bool
}

type Save struct {
	container  *saveContainer
	entries    []*fieldEntry
	byID       map[string]*fieldEntry
	binary     map[string]*binaryFields
	extensions map[string]*jsonFields
	mirrors    map[string]string
}

func OpenSave(path string) (*Save, error) {
	sourcePath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	container, err := openContainer(sourcePath)
	if err != nil {
		return nil, err
	}
	save := &Save{
		container: container,
		byID:      make(map[string]*fieldEntry), binary: make(map[string]*binaryFields),
		extensions: make(map[string]*jsonFields),
	}
	save.loadExtensions()
	save.addBinaryFields("metadata", "Save info", "File metadata", container.Metadata)
	sections := append([]string(nil), container.SectionOrder...)
	sort.SliceStable(sections, func(i, j int) bool {
		groupPriority := func(name string) int {
			switch name {
			case "machines", "player", "session_difficulty", "gold_cleanup", "clock", "tick", "elapsed_simulation_seconds":
				return 0
			default:
				return 1
			}
		}
		return groupPriority(sections[i]) < groupPriority(sections[j])
	})
	for _, name := range sections {
		save.addBinaryFields("world/"+escapePart(name), worldGroup(name), name, container.Sections[name])
	}
	if len(save.entries) == 0 {
		return nil, fmt.Errorf("this save has no supported editable fields")
	}
	save.linkLocalPlayerFields()
	return save, nil
}

func (s *Save) SourceNotice() string {
	if s.container.RecoveredTail {
		return "Opened the last complete save. The newest write was incomplete."
	}
	return ""
}

func (s *Save) Fields() []Field {
	list := make([]Field, len(s.entries))
	for i, entry := range s.entries {
		list[i] = entry.Field
		if entry.value != nil {
			list[i].Value = entry.value()
		}
	}
	return list
}

func (s *Save) Set(id, value string) error {
	entry := s.byID[id]
	if entry == nil {
		return fmt.Errorf("field no longer exists")
	}
	if entry.set == nil {
		return fmt.Errorf("this field is read-only")
	}
	previous := entry.value()
	if value != previous {
		if err := entry.set(value); err != nil {
			return err
		}
	}
	if mirrorID := s.mirrors[id]; mirrorID != "" {
		mirror := s.byID[mirrorID]
		if value != mirror.value() {
			if err := mirror.set(value); err != nil {
				_ = entry.set(previous)
				return err
			}
		}
	}
	return nil
}

func (s *Save) linkLocalPlayerFields() {
	const operatorPrefix = "world/operators/"
	s.mirrors = make(map[string]string)
	for id, entry := range s.byID {
		if entry.set == nil || !strings.HasPrefix(id, operatorPrefix) {
			continue
		}
		operator, playerID, ok := strings.Cut(strings.TrimPrefix(id, operatorPrefix), "/player/")
		if !ok || !strings.HasPrefix(operator, "0#") {
			continue
		}
		name, _, _ := strings.Cut(playerID, "/")
		switch name {
		case "translation", "heading", "camera_yaw", "camera_pitch", "flashlight_enabled", "first_person":
			primaryID := "world/player/" + playerID
			primary := s.byID[primaryID]
			if primary != nil && primary.set != nil && primary.Kind == entry.Kind && primary.value() == entry.value() {
				s.mirrors[primaryID] = id
				s.mirrors[id] = primaryID
				primary.Description += " · Updates the matching local operator value."
				entry.Description += " · Updates the matching player value."
			}
		}
	}
}

func (s *Save) add(entry *fieldEntry) {
	if len(s.entries) >= maxFields || s.byID[entry.ID] != nil {
		return
	}
	entry.ReadOnly = entry.set == nil
	s.entries = append(s.entries, entry)
	s.byID[entry.ID] = entry
}

func (s *Save) loadExtensions() {
	names := sortedKeys(s.container.Extensions)
	if _, ok := s.container.Extensions[campaignExtension]; ok {
		names = append([]string{campaignExtension}, names...)
	}
	for _, name := range names {
		if s.extensions[name] != nil {
			continue
		}
		raw := s.container.Extensions[name]
		if len(raw) > maxSectionBytes || !json.Valid(raw) {
			continue
		}
		var root any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&root); err != nil {
			continue
		}
		section := &jsonFields{root: &root}
		s.extensions[name] = section
		group := "Extensions"
		path := name
		if name == campaignExtension {
			s.addBalance(section, root)
			group = "Campaign"
			path = "Campaign"
		}
		s.addJSONFields(section, "json/"+escapePart(name), path, group, "", func() any { return root }, func(v any) { root = v })
	}
}

func (s *Save) addBalance(section *jsonFields, root any) {
	campaign, _ := root.(map[string]any)
	funds, _ := campaign["funds"].(map[string]any)
	if _, ok := ledgerBalance(funds); !ok {
		return
	}
	s.add(&fieldEntry{
		Field: Field{ID: "balance", Label: "Available money (€)", Group: "Money", Kind: "integer",
			Description: "Sets your in-game balance in whole euros. Ledger history is preserved."},
		value: func() string {
			balance, _ := ledgerBalance(funds)
			if balance == nil {
				return ""
			}
			return balance.String()
		},
		set: func(text string) error {
			target, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
			if err != nil {
				return fmt.Errorf("enter a whole euro amount without commas or a currency symbol")
			}
			current, ok := ledgerBalance(funds)
			if !ok {
				return fmt.Errorf("the ledger can no longer be read")
			}
			opening, _ := jsonInteger(funds["opening_balance_eur"])
			required := new(big.Int).Sub(big.NewInt(target), current)
			required.Add(required, big.NewInt(opening))
			if !required.IsInt64() {
				return fmt.Errorf("the resulting opening balance would exceed the save's integer range")
			}
			funds["opening_balance_eur"] = json.Number(required.String())
			section.dirty = true
			return nil
		},
	})
}

func ledgerBalance(funds map[string]any) (*big.Int, bool) {
	opening, ok := jsonInteger(funds["opening_balance_eur"])
	if !ok {
		return nil, false
	}
	postings, ok := funds["ledger_postings"].([]any)
	if !ok {
		return nil, false
	}
	result := big.NewInt(opening)
	var addend big.Int
	for _, posting := range postings {
		row, _ := posting.(map[string]any)
		amount, ok := jsonInteger(row["amount_eur"])
		if !ok {
			return nil, false
		}
		result.Add(result, addend.SetInt64(amount))
	}
	return result, true
}

func jsonInteger(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := number.Int64()
	return n, err == nil
}

func (s *Save) addJSONFields(section *jsonFields, id, path, group, name string, get func() any, write func(any)) {
	if len(s.entries) >= maxFields {
		return
	}
	switch value := get().(type) {
	case map[string]any:
		for _, key := range sortedKeys(value) {
			childGroup := group
			if path == "Campaign" && key == "funds" {
				childGroup = "Money"
			}
			if path == "Campaign / funds" {
				switch key {
				case "clock":
					childGroup = "Time"
				case "gold", "metal_market":
					childGroup = "Gold & market"
				}
			}
			s.addJSONFields(section, id+"/"+escapePart(key), path+" / "+key, childGroup, key,
				func() any { return value[key] }, func(v any) { value[key] = v })
		}
	case []any:
		for i := range value {
			if len(s.entries) >= maxFields {
				break
			}
			s.addJSONFields(section, id+"/#"+strconv.Itoa(i), indexedPath(path, i), group, "",
				func() any { return value[i] }, func(v any) { value[i] = v })
		}
	case bool, string, json.Number:
		kind := jsonKind(value)
		getText := func() string { return fmt.Sprint(get()) }
		entry := &fieldEntry{Field: Field{ID: id, Label: fieldLabel(path, name),
			Group: group, Kind: kind, Description: path}, value: getText}
		if !reservedField(name) && !uneditableText(getText()) {
			entry.set = func(text string) error {
				if kind == "integer" && strings.HasSuffix(name, "_eur") {
					if _, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64); err != nil {
						return fmt.Errorf("enter a whole euro amount within the signed 64-bit range")
					}
				}
				parsed, err := parseJSONScalar(kind, text)
				if err != nil {
					return err
				}
				write(parsed)
				section.dirty = true
				return nil
			}
		}
		s.add(entry)
	}
}

func jsonKind(value any) string {
	switch v := value.(type) {
	case bool:
		return "boolean"
	case string:
		return "text"
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			return "number"
		}
		return "integer"
	default:
		return ""
	}
}

func parseJSONScalar(kind, text string) (any, error) {
	switch kind {
	case "text":
		return text, validText(text)
	case "boolean":
		return parseBoolean(text)
	case "integer":
		text = strings.TrimSpace(text)
		if _, err := strconv.ParseInt(text, 10, 64); err != nil {
			if _, err := strconv.ParseUint(text, 10, 64); err != nil {
				return nil, fmt.Errorf("enter a whole number within the 64-bit range")
			}
		}
		if !json.Valid([]byte(text)) {
			return nil, fmt.Errorf("enter a whole number without a plus sign or leading zeros")
		}
		return json.Number(text), nil
	default:
		text = strings.TrimSpace(text)
		f, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || !json.Valid([]byte(text)) {
			return nil, fmt.Errorf("enter a finite number, such as 12.5")
		}
		return json.Number(text), nil
	}
}

func (s *Save) addBinaryFields(id, group, path string, raw []byte) {
	if len(raw) == 0 || len(raw) > maxSectionBytes || len(s.entries) >= maxFields {
		return
	}
	if path == "terrain" || path == "fine_terrain" || path == "authored_map" || strings.HasPrefix(path, "water_v") {
		return
	}
	root, err := decodeMessagePack(raw)
	if err != nil {
		return
	}
	section := &binaryFields{original: raw, patches: make(map[int]valuePatch)}
	s.binary[id] = section
	s.walkBinary(section, root, id, group, path, path)
}

func (s *Save) walkBinary(section *binaryFields, node *mpValue, id, group, path, name string) {
	if len(s.entries) >= maxFields {
		return
	}
	switch node.Kind {
	case "array":
		for i, child := range node.Items {
			if len(s.entries) >= maxFields {
				break
			}
			s.walkBinary(section, child, id+"/#"+strconv.Itoa(i), group, indexedPath(path, i), "")
		}
	case "map":
		for i, pair := range node.Pairs {
			if len(s.entries) >= maxFields {
				break
			}
			key := pair.Key.Text
			if key == "" {
				key = "Entry " + strconv.Itoa(i+1)
			}
			childID := id + "/" + escapePart(key)
			if pair.Key.Kind != "string" {
				childID += "#" + strconv.Itoa(i)
			}
			s.walkBinary(section, pair.Value, childID, group, path+" / "+key, key)
		}
	case "int", "uint", "float", "bool", "string":
		s.addBinaryField(section, node, id, group, path, name)
	}
}

func (s *Save) addBinaryField(section *binaryFields, node *mpValue, id, group, path, name string) {
	kind := map[string]string{"int": "integer", "uint": "integer", "float": "number", "bool": "boolean", "string": "text"}[node.Kind]
	label, description := fieldLabel(path, name), path
	isFuel := name == "fuel_fraction" && node.Kind == "float"
	if isFuel {
		label = strings.TrimSuffix(label, "fuel fraction") + "Fuel (%)"
		description += " · Enter a percentage between 0 and 100."
	}
	isDifficulty := id == "world/session_difficulty/level"
	if isDifficulty {
		description += " · Easy, Normal, Realistic, or Creative."
	}
	shown := func(value string) string {
		if isFuel {
			if fraction, err := strconv.ParseFloat(value, 64); err == nil {
				return strconv.FormatFloat(fraction*100, 'f', -1, 64)
			}
		}
		return value
	}
	current := shown(node.Text)
	entry := &fieldEntry{Field: Field{ID: id, Label: label, Group: group, Kind: kind, Description: description},
		value: func() string { return current }}
	if !reservedField(name) && !uneditableText(node.Text) {
		entry.set = func(text string) error {
			if isFuel {
				percent, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(text), "%"), 64)
				if err != nil || math.IsNaN(percent) || percent < 0 || percent > 100 {
					return fmt.Errorf("fuel must be between 0 and 100 percent")
				}
				text = strconv.FormatFloat(percent/100, 'g', -1, 64)
			}
			if isDifficulty {
				difficulties := []string{"Easy", "Normal", "Realistic", "Creative"}
				i := 0
				for i < len(difficulties) && !strings.EqualFold(strings.TrimSpace(text), difficulties[i]) {
					i++
				}
				if i == len(difficulties) {
					return fmt.Errorf("choose Easy, Normal, Realistic, or Creative")
				}
				text = difficulties[i]
			}
			if kind == "boolean" {
				value, err := parseBoolean(text)
				if err != nil {
					return err
				}
				text = strconv.FormatBool(value)
			}
			if kind == "text" {
				if err := validText(text); err != nil {
					return err
				}
			}
			encoded, err := encodeMPValue(node, text)
			if err != nil {
				return err
			}
			newValue, err := decodeMessagePack(encoded)
			if err != nil {
				return err
			}
			if bytes.Equal(encoded, section.original[node.Start:node.End]) {
				delete(section.patches, node.Start)
			} else {
				section.patches[node.Start] = valuePatch{start: node.Start, end: node.End, data: encoded}
			}
			current = shown(newValue.Text)
			return nil
		}
	}
	s.add(entry)
}

func (b *binaryFields) edited() []byte {
	positions := make([]int, 0, len(b.patches))
	for offset := range b.patches {
		positions = append(positions, offset)
	}
	sort.Ints(positions)
	out := make([]byte, 0, len(b.original))
	cursor := 0
	for _, offset := range positions {
		patch := b.patches[offset]
		out = append(out, b.original[cursor:patch.start]...)
		out = append(out, patch.data...)
		cursor = patch.end
	}
	return append(out, b.original[cursor:]...)
}

func (s *Save) Export(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".groundwork-simulator") {
		return fmt.Errorf("use the .groundwork-simulator file extension")
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("choose a new filename so existing saves stay intact")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".groundwork-save-*.tmp")
	if err != nil {
		return fmt.Errorf("create export: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := s.write(tmp); err != nil {
		return fmt.Errorf("build edited save: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("flush edited save: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := verifyContainer(tmp.Name()); err != nil {
		return fmt.Errorf("the exported save failed verification: %w", err)
	}
	if err := publishSaveCopy(tmp.Name(), path); err != nil {
		return fmt.Errorf("save the edited copy: %w", err)
	}
	return nil
}

func (s *Save) write(out io.Writer) error {
	container := *s.container
	container.Sections = cloneMap(s.container.Sections)
	container.Extensions = cloneMap(s.container.Extensions)
	for id, section := range s.binary {
		if len(section.patches) == 0 {
			continue
		}
		if id == "metadata" {
			container.Metadata = section.edited()
			continue
		}
		key := unescapePart(strings.TrimPrefix(id, "world/"))
		container.Sections[key] = section.edited()
	}
	for key, extension := range s.extensions {
		if !extension.dirty {
			continue
		}
		data, err := json.Marshal(*extension.root)
		if err != nil {
			return err
		}
		container.Extensions[key] = data
	}
	return container.writeTo(out)
}

func worldGroup(name string) string {
	switch {
	case strings.Contains(name, "gold"), strings.Contains(name, "wash_"), name == "trommels":
		return "Gold & market"
	case name == "tick", name == "paused", strings.Contains(name, "clock"), strings.Contains(name, "elapsed"):
		return "Time"
	case name == "player", name == "operators", name == "session_difficulty":
		return "Player & difficulty"
	case name == "machines", strings.Contains(name, "fleet"), strings.Contains(name, "cargo"),
		strings.Contains(name, "fuel"), strings.Contains(name, "vehicle"), strings.Contains(name, "tool"),
		strings.Contains(name, "trailer"), strings.Contains(name, "attachment"):
		return "Machines & equipment"
	case strings.Contains(name, "mission"), strings.Contains(name, "job"):
		return "Jobs"
	default:
		return "World"
	}
}

func fieldLabel(path, name string) string {
	head, _, _ := strings.Cut(path, " / ")
	label := strings.ReplaceAll(strings.ReplaceAll(path, "_", " "), " / ", " › ")
	if name == "display_name" && head == "File metadata" {
		return "Save display name (file metadata)"
	}
	if path == "session_difficulty / level" {
		return "Difficulty"
	}
	return label
}

func reservedField(name string) bool {
	switch strings.ToLower(name) {
	case "id", "ids", "uuid", "version", "format_version", "magic", "seed",
		"type", "schema", "kind", "baseline", "site", "geology":
		return true
	default:
		return strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_hash")
	}
}

func parseBoolean(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("enter true or false")
	}
}

func validText(value string) error {
	if uneditableText(value) {
		return fmt.Errorf("enter up to 4,096 bytes of valid single-line text")
	}
	return nil
}

func uneditableText(value string) bool {
	return len(value) > 4096 || !utf8.ValidString(value) || strings.ContainsAny(value, "\x00\r\n")
}

func escapePart(text string) string {
	return strings.NewReplacer("~", "~0", "/", "~1", "#", "~2").Replace(text)
}

func unescapePart(text string) string {
	return strings.NewReplacer("~2", "#", "~1", "/", "~0", "~").Replace(text)
}

func indexedPath(path string, index int) string {
	return path + " [" + strconv.Itoa(index+1) + "]"
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func cloneMap[V any](m map[string]V) map[string]V {
	copy := make(map[string]V, len(m))
	for key, value := range m {
		copy[key] = value
	}
	return copy
}
