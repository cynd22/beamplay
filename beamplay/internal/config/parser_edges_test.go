package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

type parserEdgeCase struct {
	ID string
	masterCase
}

// These are current-behaviour recordings from 2026-11-13, not master
// recordings. Keep their provenance separate from compat-master.json.
func TestReadParserEdgesCurrentBehavior(t *testing.T) {
	data, err := os.ReadFile("testdata/compat-parser-2026-11-13.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		RecordedFrom string
		Cases        []parserEdgeCase
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.RecordedFrom == "" || len(fixture.Cases) == 0 {
		t.Fatal("missing recording provenance or cases")
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			var warnings bytes.Buffer
			c, err := read(strings.NewReader(tc.Text), &warnings)
			message := ""
			if err != nil {
				message = err.Error()
			}
			// The recording predates this runtime-only direct-display switch.
			// Assert its default and omit only that exact field, preserving the fixture.
			text := configBeforeGlassHalo(t, c)
			if c.Diag.OSDWithClient || strings.Count(text, ", OSDWithClient:false") != 1 {
				t.Fatal("unexpected OSDWithClient default or spelling")
			}
			text = strings.Replace(text, ", OSDWithClient:false", "", 1)
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
			if message != tc.Error || hash != tc.Config || warnings.String() != tc.Warnings {
				t.Errorf("error %q (want %q); Config %s (want %s); warnings %q (want %q)", message, tc.Error, hash, tc.Config, warnings.String(), tc.Warnings)
			}
		})
	}
}
