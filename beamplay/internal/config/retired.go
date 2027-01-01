package config

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// retiredKeys is the explicit compatibility list for removed config keys.
// Add a spelling here only when removing its parser case and Values entry.
// These keys are ignored on load and dropped on save; all other unknown
// keys remain errors. No real keys have been retired under this rule yet.
// Existing bring-up gates keep their separate legacy bool validation.
var retiredKeys = map[string]bool{}

func warnRetired(path string, ignored map[string]bool) {
	if path == "" || len(ignored) == 0 {
		return
	}
	keys := make([]string, 0, len(ignored))
	for k := range ignored {
		keys = append(keys, strconv.Quote(k))
	}
	sort.Strings(keys)
	fmt.Fprintf(os.Stderr, "config warning: %q: retired keys ignored: %s; save again to remove them\n", path, strings.Join(keys, ", "))
}

// withoutRetired keeps in-place edits' comments, order and line endings,
// removing only assignment lines for retired keys (including duplicates).
func withoutRetired(text string) string {
	var out strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		if !retiredKeys[lineKey(line)] {
			out.WriteString(line)
		}
	}
	return out.String()
}
