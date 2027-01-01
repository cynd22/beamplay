package crt

import (
	"beamplay/internal/crt/featurefile"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var uniformDeclaration = regexp.MustCompile(`\buniform\b`)

var entryFunction = regexp.MustCompile(`\bvec4\s+(\w+)\s*\(ivec2\s+pos\)\s*\{`)

// Only these legacy files may have exceptions. This list may only shrink;
// new feature files must satisfy the standard instead of adding an exception.
var legacyShaderExceptions = map[string]bool{
	"pulse_overlap.glsl":    true,
	"flash_length.glsl":     true,
	"beam.glsl":             true,
	"beam_output.glsl":      true,
	"decay.glsl":            true,
	"black_lift.glsl":       true,
	"flash.glsl":            true,
	"min_flash.glsl":        true,
	"handoff.glsl":          true,
	"ceiling.glsl":          true,
	"picture_frame.glsl":    true,
	"scanline_profile.glsl": true,
	"scanline.glsl":         true,
	"bloom.glsl":            true,
	"horizontal_spot.glsl":  true,
	"mask.glsl":             true,
	"halo_shape.glsl":       true,
	"halation.glsl":         true,
	"halo.glsl":             true,
	"halo_mask.glsl":        true,
	"tube_colour.glsl":      true,
	"damper.glsl":           true,
	"svm.glsl":              true,
	"pq.glsl":               true,
	"output.glsl":           true,
	"flash_balance.glsl":    true,
}

func TestShaderFileContracts(t *testing.T) {
	owners := map[string]string{}
	for _, f := range Features {
		for _, u := range f.Uniforms {
			owners[u.GLSL] = f.Name
		}
	}
	paths := map[string]bool{}
	exceptions := map[string]bool{}
	order := map[string]map[int]bool{"native": {}, "look": {}}
	for _, f := range Features {
		for _, s := range f.Shaders {
			t.Run(s.File, func(t *testing.T) {
				if paths[s.File] {
					t.Fatal("source has multiple owners")
				}
				paths[s.File] = true
				if s.Exception != "" {
					exceptions[s.File] = true
				}
				if s.Exception != "" && !legacyShaderExceptions[s.File] {
					t.Error("new shader files may not declare legacy exceptions")
				}
				if order[s.Stage] == nil || s.Order <= 0 || order[s.Stage][s.Order] {
					t.Fatal("invalid/duplicate stage order")
				}
				order[s.Stage][s.Order] = true
				data, err := os.ReadFile(filepath.Join("../../shaders", s.File))
				if err != nil {
					t.Fatal(err)
				}
				record, err := featurefile.Parse(s.File, data)
				if err != nil {
					t.Fatal(err)
				}
				common := f
				common.Shaders = nil
				if !reflect.DeepEqual(record.Feature, common) || !reflect.DeepEqual(record.Shader, s) {
					t.Error("file metadata differs from the embedded feature table")
				}
				code := comments.ReplaceAllString(string(data), "")
				if uniformDeclaration.MatchString(code) {
					t.Error("feature declares an input outside the generated table")
				}
				if rawSlot.MatchString(code) {
					t.Error("numbered uniform slot in feature file")
				}
				var entries []string
				for _, m := range entryFunction.FindAllStringSubmatch(code, -1) {
					entries = append(entries, m[1])
				}
				if !reflect.DeepEqual(entries, s.Entries) {
					t.Errorf("entry functions %v, table says %v", entries, s.Entries)
				}
				if len(entries) != 1 && s.Exception == "" {
					t.Error("expected one vec4 entry(ivec2 pos), or an explicit legacy exception")
				}
				borrowed := map[string]bool{}
				for _, u := range alias.FindAllString(code, -1) {
					if owners[u] == "" {
						t.Errorf("unknown generated input %s", u)
					} else if owners[u] != f.Name {
						borrowed[u] = true
					}
				}
				var names []string
				for name := range borrowed {
					names = append(names, name)
				}
				sort.Strings(names)
				if !reflect.DeepEqual(names, s.Borrowed) {
					t.Errorf("cross-feature inputs %v, table exceptions %v", names, s.Borrowed)
				}
				if len(names) > 0 && s.Exception == "" {
					t.Error("cross-feature input needs an explicit exception")
				}
				if s.Test == "" || !goSymbolExists(t, s.Test, true) {
					t.Errorf("missing named existing test %q", s.Test)
				}
				if s.Reference == "" {
					if s.Exception == "" {
						t.Error("missing independent CPU reference")
					}
				} else if !goSymbolExists(t, s.Reference, false) {
					t.Errorf("missing CPU reference %s", s.Reference)
				}
			})
		}
	}
	if !reflect.DeepEqual(exceptions, legacyShaderExceptions) {
		t.Error("legacy exception list must exactly match the remaining exceptions")
	}
	files, err := filepath.Glob("../../shaders/*.glsl")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		name := filepath.Base(path)
		if name != "uniforms.glsl" && !paths[name] {
			t.Errorf("%s is absent from the assembly table", name)
		}
	}
}

// Parse actual Go declarations instead of accepting a name in a comment.
func goSymbolExists(t *testing.T, spec string, test bool) bool {
	t.Helper()
	pkg, symbol, ok := strings.Cut(spec, ":")
	if !ok || strings.ContainsAny(pkg, "/\\.") {
		return false
	}
	receiver := ""
	if i := strings.LastIndex(symbol, "."); i >= 0 {
		receiver, symbol = symbol[:i], symbol[i+1:]
	}
	if test && !strings.HasPrefix(symbol, "Test") {
		return false
	}
	paths, err := filepath.Glob(filepath.Join("..", pkg, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if test && !strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == symbol {
				actualReceiver := ""
				if fn.Recv != nil {
					recv := fn.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					if name, ok := recv.(*ast.Ident); ok {
						actualReceiver = name.Name
					}
				}
				if actualReceiver != receiver {
					continue
				}
				if test {
					if fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
						continue
					}
					pointer, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
					if !ok {
						continue
					}
					name, ok := pointer.X.(*ast.SelectorExpr)
					if !ok || name.Sel.Name != "T" {
						continue
					}
				}
				return true
			}
		}
	}
	return false
}

// This includes CPU/external descriptors, which never enter the GLSL assembler.
func TestAllFeatureBlocks(t *testing.T) {
	table, err := featurefile.Load(os.DirFS("../../shaders"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(table, Features) {
		t.Fatal("disk metadata differs from embedded table")
	}
	files, err := filepath.Glob("../../shaders/*.feature")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := featurefile.Parse(filepath.Base(path), data)
		if err != nil {
			t.Fatal(err)
		}
		if !goSymbolExists(t, r.Shader.Test, true) {
			t.Errorf("%s: missing named test %s", path, r.Shader.Test)
		}
		if !goSymbolExists(t, r.Shader.Reference, false) {
			t.Errorf("%s: missing named reference %s", path, r.Shader.Reference)
		}
	}
}
