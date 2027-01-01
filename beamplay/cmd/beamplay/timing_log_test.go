package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTimingLogNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.jsonl")
	if err := os.WriteFile(path, []byte("first run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 3, 23, 3, 14, 0, time.UTC)
	seen := map[string]bool{path: true}
	for i := 0; i < 3; i++ {
		f, got, err := createTimingLog(path, now)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if seen[got] {
			t.Fatalf("reused path %s", got)
		}
		seen[got] = true
	}
	if b, _ := os.ReadFile(path); string(b) != "first run\n" {
		t.Fatalf("original log overwritten: %q", b)
	}
	if !seen[filepath.Join(dir, "run-20261103-230314.jsonl")] || !seen[filepath.Join(dir, "run-20261103-230314-1.jsonl")] {
		t.Fatalf("unexpected names: %v", seen)
	}
}
