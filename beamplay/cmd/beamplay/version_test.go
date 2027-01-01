package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// A report from a source archive has no commit, so the release must be there.
func TestVersionNamesReleaseWithoutGit(t *testing.T) {
	if got := versionFrom(nil); !strings.HasPrefix(got, releaseVersion+",") {
		t.Errorf("source archive build says %q, want it to start with %s", got, releaseVersion)
	}
	got := versionFrom(map[string]string{"vcs.revision": "0123456789abcdef", "vcs.time": "2027-01-02T03:04:05Z", "vcs.modified": "true"})
	if want := releaseVersion + ", commit 0123456789ab of 2027-01-02, with local changes"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReleaseVersionAgrees(t *testing.T) {
	for path, pattern := range map[string]string{
		"../../../CHANGELOG.md":    `(?m)^## ([0-9]+\.[0-9]+\.[0-9]+)`,
		"../../../nix/package.nix": `(?m)^  version = "([^"]+)"`,
	} {
		text, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			t.Skipf("%s is not in this copy", path)
		}
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(pattern).FindSubmatch(text)
		if m == nil || string(m[1]) != releaseVersion {
			t.Errorf("%s: newest release %q, the player says %s", path, m, releaseVersion)
		}
	}
}
