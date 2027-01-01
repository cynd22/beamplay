package shaders

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestRuntimeSourcePreservesGLSL(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"documentation", "// feature description\n  // details\n#define X 1\nfloat f() { return X; } // code comment\n", "\n\n#define X 1\nfloat f() { return X; } // code comment\n"},
		{"no final newline", "float f();\n// details", "float f();\n"},
		{"block closing on a comment line", "/* explanation\n// */\nfloat f();", "/* explanation\n// */\nfloat f();"},
		{"continued comment", "// still a comment \\\nfloat not_code;\nfloat f();", "// still a comment \\\nfloat not_code;\nfloat f();"},
		{"continued macro", "#define X \\\n// macro comment\n1\n", "#define X \\\n// macro comment\n1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := runtimeSource(tc.input); got != tc.want {
				t.Fatalf("runtime source = %q, want %q", got, tc.want)
			}
		})
	}
}

// Recorded before the generic grille and spot fixes. The public comments have a
// few more or fewer lines, so these hashes differ from the development tree's by
// blank lines only.
func TestSpecializedBeamHeadersMatchMaster(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"common", CommonBeamHeader(), "c0e47e41297c4378c7b075e6487b7d958b4a2cf01095c605e8552c517d55215c"},
		{"default grille", DefaultGrilleHeader(), "c8ef98382624342699c71c04b5547684da5c615558e36258cddf107ead85483c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fmt.Sprintf("%x", sha256.Sum256([]byte(tc.source))); got != tc.want {
				t.Fatalf("assembled shader SHA-256 = %s, want %s", got, tc.want)
			}
		})
	}
}
