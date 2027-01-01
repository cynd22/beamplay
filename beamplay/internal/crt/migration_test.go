package crt

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// Recorded from the Go table before moving it, after adding the format design
// and updating the documentation's source pointer. This pins the migration,
// including prose whitespace and slice order, independently of the new parser.
// Updated: Black lift exception, hand-off Idea/Check, ceiling
// Idea/Check/Unknown, and the generated sanitization/token-policy documentation.
// Capture marks add BeamEnabled/SlotNits/BlackLift to the calibration Uses list.
// Version 2 adds Summary and corrects Where links; only the table and doc hashes
// change for that representation. The full legacy prose and machine fields remain.
// Version 2 shared records now label settings with setting=, and the summaries
// distinguish suggested shader values from defaults and omit known audio drift.
// Only documentation and the summary-bearing table hashes change for that edit.
// Independent glass/area image references update their proof metadata and the
// standard exception table; only the table and two documentation hashes change.
// Planning extraction updates only source pointers: the table and features.md
// hashes change; production layouts, shader bodies and pixel fixtures do not.
// Deflicker splits its unchanged entries and adds image references, updating
// only the feature table and two documentation hashes (28 to 27 exceptions).
// Picture extraction updates only implementation/test source pointers: the
// feature-table and features.md hashes change, with shader tokens, production
// layouts and all pixel fingerprints unchanged.
// The resize fix deliberately fixes window resizing and removes its exception (27 to
// 26). Only the feature-table and two documentation hashes change here; the
// shader identity test separately pins the new window-only look_scale body.
// The shader editor uses feature summaries; its explanatory paragraph changes
// only the shader-features.md hash, without changing feature metadata.
// The spot skirt appends one logical pass and three aliases. The original
// slot values and the C dispatcher layout stay pinned. The shader token
// test checks the original programs apart from the new unused aliases.
// The glass-thickness halo appends only its look-pass uniforms, leaving the
// C layout header untouched. Its additions to the GLSL header and Go layout
// are recorded here alongside the feature table and generated documents.
// The emitter feature appends two scanline aliases and an entry without
// changing the earlier offsets. Its table, two layouts and two generated
// documents have new hashes. The native C layout is unchanged.
// The generic grille and spot corrections update the borrowed input lists and
// the shader standard. The uniform layouts keep their recorded hashes.
// A future intentional feature change must retire/update this migration proof
// explicitly; go generate never updates it or the shader/picture fixtures.
func TestFeatureFileMigration(t *testing.T) {
	data, err := os.ReadFile("testdata/feature-file-migration.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	outputs := Artifacts()
	outputs["feature-table"], err = json.Marshal(Features)
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range outputs {
		got := fmt.Sprintf("%x", sha256.Sum256(data))
		if want[path] != got {
			t.Errorf("%s differs from the recorded feature contract: got %s want %s", path, got, want[path])
		}
	}
	if len(outputs) != len(want) {
		t.Fatal("migration artifact set changed")
	}
}
