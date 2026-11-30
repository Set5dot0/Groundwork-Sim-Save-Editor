package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBalanceUsesLedgerAndPreservesPostings(t *testing.T) {
	s := &Save{byID: make(map[string]*fieldEntry)}
	root := map[string]any{"funds": map[string]any{
		"opening_balance_eur": json.Number("10000"),
		"ledger_postings": []any{
			map[string]any{"amount_eur": json.Number("-1550")},
			map[string]any{"amount_eur": json.Number("600")},
		},
	}}
	funds := root["funds"].(map[string]any)
	postings, err := json.Marshal(funds["ledger_postings"])
	if err != nil {
		t.Fatal(err)
	}
	var document any = root
	section := &jsonFields{root: &document}
	s.addBalance(section, root)
	if got := s.Fields()[0].Value; got != "9050" {
		t.Fatalf("balance %s, expected 9050", got)
	}
	if err := s.Set("balance", "1,000,000"); err == nil {
		t.Fatal("accepted a number the UI cannot parse as whole euros")
	}
	if err := s.Set("balance", "1000000"); err != nil {
		t.Fatal(err)
	}
	if got := s.Fields()[0].Value; got != "1000000" || !section.dirty {
		t.Fatalf("staged balance %s, expected 1000000", got)
	}
	if got := funds["opening_balance_eur"]; got != json.Number("1000950") {
		t.Fatalf("opening balance %s, expected 1000950", got)
	}
	after, err := json.Marshal(funds["ledger_postings"])
	if err != nil || !bytes.Equal(postings, after) {
		t.Fatal("ledger entries changed")
	}
}

func TestEditAndExportFixtures(t *testing.T) {
	fixtures := os.Getenv("GROUNDWORK_EDITOR_FIXTURES")
	if fixtures == "" {
		t.Skip("private save fixtures unavailable")
	}
	outputDir := os.Getenv("GROUNDWORK_EDITOR_TEST_OUTPUTS")
	if outputDir == "" {
		outputDir = t.TempDir()
	}
	for _, fixture := range []struct {
		source, output string
		editWorld      bool
	}{
		{"slot-01.groundwork-simulator", "v2-money.groundwork-simulator", false},
		{"slot-02.groundwork-simulator", "v2-mixed.groundwork-simulator", true},
		{"slot-03.groundwork-simulator", "v2-alt.groundwork-simulator", false},
		{"legacy-fixture.groundwork-simulator", "v1-mixed.groundwork-simulator", true},
	} {
		t.Run(fixture.output, func(t *testing.T) {
			save, err := OpenSave(filepath.Join(fixtures, fixture.source))
			if err != nil {
				t.Fatal(err)
			}
			if err := save.Set("balance", "1250000"); err != nil {
				t.Fatal(err)
			}
			if fixture.editWorld {
				if err := save.Set("world/machines/#0/fuel_fraction", "120"); err == nil {
					t.Fatal("accepted fuel over 100%")
				}
				if err := save.Set("world/machines/#0/fuel_fraction", "65"); err != nil {
					t.Fatal(err)
				}
				if err := save.Set("world/session_difficulty/level", "realistic"); err != nil {
					t.Fatal(err)
				}
			}
			if err := save.Export(filepath.Join(fixtures, fixture.source)); err == nil {
				t.Fatal("overwrote original save")
			}
			output := filepath.Join(outputDir, fixture.output)
			if err := save.Export(output); err != nil {
				t.Fatal(err)
			}
			if err := save.Export(output); err == nil {
				t.Fatal("overwrote existing output")
			}
		})
	}
}
