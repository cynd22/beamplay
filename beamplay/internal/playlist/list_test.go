package playlist

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestReadPlaylistAndMatchAfterReorder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tonight.m3u")
	write := func(body string) *List {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		l, err := Read(path)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := write("\ufeff#EXTM3U\r\n# comment\r\n#BEAMPLAY-ENTRY {\"audio_track\":0,\"look\":\"one.toml\",\"subtitle\":\"off\"}\r\n one 日本.mkv\r\ntwo.mkv\n")
	a := l.Entries[0]
	if filepath.Base(a.Path) != " one 日本.mkv" || a.Look != filepath.Join(dir, "one.toml") || a.Audio == nil || *a.Audio != 0 || l.Entries[1].Audio != nil {
		t.Fatalf("%+v", l.Entries)
	}
	r, err := l.ReadRecord()
	if err != nil {
		t.Fatal(err)
	}
	r.Index, r.Path, r.Position, r.Digest = 1, l.Entries[1].Path, 42, l.Digest
	if err = r.Save(path); err != nil {
		t.Fatal(err)
	}
	l = write("two.mkv\n one 日本.mkv\n")
	read, err := l.ReadRecord()
	if err != nil || l.Digest == read.Digest {
		t.Fatal(err)
	}
	if i, p := l.Cursor(read); i != 0 || p != 42 {
		t.Fatalf("%d %g", i, p)
	}
	if err = os.WriteFile(a.Path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if i := l.Available(0, 1, &log); i != 1 || !strings.Contains(log.String(), "two.mkv") {
		t.Fatalf("%d %s", i, &log)
	}
	l = write("another.mkv")
	if i, p := l.Cursor(read); i != 0 || p != 0 {
		t.Fatalf("removed: %d %g", i, p)
	}
}

func TestPlaylistRecordAtomicReaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list")
	l := List{Path: path}
	r := Record{Version: 1, Files: map[string]Progress{}, Path: "/movie"}
	if err := r.Save(path); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			state, err := l.ReadRecord()
			if err != nil || state.Path != "/movie" {
				t.Errorf("torn record: %v %+v", err, state)
				return
			}
		}
	})
	defer func() { close(done); wg.Wait() }()
	for i := range 30 {
		r.Position = float64(i)
		if err := r.Save(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInvalidPlaylistMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list")
	for _, meta := range []string{`{"subtitle":"none"}`, `{"subtitle":"-1"}`, `{"duration":-1}`, `{"position":1e30}`, `{`} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("#BEAMPLAY-ENTRY %s\na\n", meta)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(path); err == nil {
			t.Errorf("accepted %s", meta)
		}
	}
}

func TestRegisterNamedPlaylist(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	l := List{Path: filepath.Join(t.TempDir(), "outside.m3u")}
	for range 2 {
		if err := l.Register(); err != nil {
			t.Fatal(err)
		}
	}
	links, _ := filepath.Glob(filepath.Join(filepath.Dir(DefaultPath()), "console-lists", "*.resume.json"))
	if len(links) != 1 {
		t.Fatal(links)
	}
	if target, _ := os.Readlink(links[0]); target != l.Path+".resume.json" {
		t.Fatal(target)
	}
}

func TestFinishedAfterRefreshingEntryMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.m3u")
	read := func(contents string) *List {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		list, err := Read(path)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	first := read("skipped.mkv\nlast.mkv\n")
	record := Record{Path: first.Entries[1].Path, Finished: true, Digest: first.Digest, OrderDigest: first.OrderDigest}
	refreshed := read("skipped.mkv\n#BEAMPLAY-ENTRY {\"watched\":true}\nlast.mkv\n")
	if index, _ := refreshed.Cursor(record); index != 2 {
		t.Fatalf("refreshed metadata moved the finished cursor to %d", index)
	}
}
