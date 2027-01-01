package kmshost

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The real runner: `BINARY play --kms ARGS` in the given directory, stderr
// piped, exit codes and signals reported like a shell.
func TestExecRunner(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-beamplay")
	os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >&2\npwd >&2\n[ \"$3\" = hang ] && exec sleep 30\nexit 3\n"), 0o755)
	p, err := ExecRunner{Binary: bin}.Start([]string{"play", "--kms", "/clips/a.mkv"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stderr().Close()
	out, _ := io.ReadAll(p.Stderr())
	if code, sig := p.Wait(); code != 3 || sig != "" {
		t.Fatal(code, sig)
	}
	if want := "play --kms /clips/a.mkv\n" + dir + "\n"; string(out) != want {
		t.Fatalf("%q", out)
	}

	p, err = ExecRunner{Binary: bin}.Start([]string{"play", "--kms", "hang"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stderr().Close()
	go io.Copy(io.Discard, p.Stderr())
	p.Signal(syscall.SIGTERM)
	if code, sig := p.Wait(); code != 128+int(syscall.SIGTERM) || sig != "terminated" {
		t.Fatal(code, sig)
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		t.Fatal("signal after exit:", err)
	}

	if _, err := (ExecRunner{Binary: filepath.Join(dir, "missing")}).Start([]string{"play", "--kms", "x"}, dir); err == nil {
		t.Fatal("missing binary started")
	}
	if _, err := (ExecRunner{Binary: bin}).Start([]string{"play", "--kms", "x"}, filepath.Join(dir, "nope")); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatal(err)
	}
}
