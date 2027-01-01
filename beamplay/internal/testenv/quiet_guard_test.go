package testenv

import (
	_ "embed"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

//go:embed quiet_packages.txt
var quietPackagesFile string

// QuietPackages is quiet_packages.txt without comments: the packages the full
// check runs in its quiet stage.
func quietPackages() map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(quietPackagesFile, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out[line] = true
		}
	}
	return out
}

// Tests outside the quiet packages that touch wall time but are safe beside
// other work, each with the reason. Anything else that touches wall time must
// call QuietMachine. Keep the reasons honest: "the bound is generous" is not
// one (a 15 s wait failed under load on 2026-11-25).
var busyOK = map[string]string{
	"internal/gpu.TestBeamPassHostProfile": "opt-in profile: skips unless BEAMPLAY_COST_TESTS=1, and only logs",
	// lastSample = time.Now().Add(-time.Second) makes a cached sample old on
	// purpose; a slow machine only makes it older, which is what they test.
	"internal/present.TestObservedKernelPeriodCacheWrapDrift":            "back-dated sample: load only makes it staler",
	"internal/present.TestObservedKernelPeriodUnavailable":               "back-dated sample: load only makes it staler",
	"internal/present.TestObservedSequenceRefusesUnqualifiedAssociation": "back-dated sample: load only makes it staler",
}

// A test passes or fails by wall-clock time when it, or a test helper it
// calls in its own package, waits with a deadline or timeout, sleeps, paces
// itself on a ticker, or compares an elapsed time (unless the comparison is
// fenced by CostBoundsEnforced, which only logs in the ordinary checks).
func TestWallTimeTestsAreMarked(t *testing.T) {
	quiet := quietPackages()
	for name := range quiet {
		if _, err := os.Stat(filepath.Join("..", "..", name)); err != nil {
			t.Errorf("quiet_packages.txt names %s: %v", name, err)
		}
	}
	dirs := map[string]bool{}
	err := filepath.WalkDir(filepath.Join("..", ".."), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".cache" || d.Name() == "testdata" || d.Name() == "ui" || strings.HasPrefix(d.Name(), ".") && path != filepath.Join("..", "..")) {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, "_test.go") {
			dirs[filepath.Dir(path)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var unmarked []string
	seenOK := map[string]bool{}
	for dir := range dirs {
		rel, _ := filepath.Rel(filepath.Join("..", ".."), dir)
		rel = filepath.ToSlash(rel)
		if quiet[rel] {
			continue
		}
		for _, test := range wallTimeTests(t, dir) {
			key := rel + "." + test.name
			if _, ok := busyOK[key]; ok {
				seenOK[key] = true
				continue
			}
			if !test.marked {
				unmarked = append(unmarked, key+" ("+test.why+")")
			}
		}
	}
	sort.Strings(unmarked)
	for _, u := range unmarked {
		t.Errorf("%s touches wall time: call testenv.QuietMachine(t), or add it to busyOK with the reason it is safe under load", u)
	}
	for key := range busyOK {
		if !seenOK[key] {
			t.Errorf("busyOK lists %s, which no longer touches wall time (or no longer exists)", key)
		}
	}
}

type wallTest struct {
	name, why string
	marked    bool
}

func wallTimeTests(t *testing.T, dir string) []wallTest {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	funcs := map[string]*ast.FuncDecl{}
	var tests []string
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Body != nil {
				funcs[fd.Name.Name] = fd
				if fd.Recv == nil && strings.HasPrefix(fd.Name.Name, "Test") && fd.Name.Name != "TestMain" {
					tests = append(tests, fd.Name.Name)
				}
			}
		}
	}
	var out []wallTest
	for _, name := range tests {
		why, marked := "", false
		seen := map[string]bool{}
		var walk func(string)
		walk = func(fn string) {
			fd := funcs[fn]
			if fd == nil || seen[fn] {
				return
			}
			seen[fn] = true
			if w := wallUse(fd); w != "" && why == "" {
				why = fn + ": " + w
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch f := call.Fun.(type) {
				case *ast.SelectorExpr:
					if isPkgCall(call, "testenv", "QuietMachine") {
						marked = true
					}
					walk(f.Sel.Name)
				case *ast.Ident:
					walk(f.Name)
				}
				return true
			})
		}
		walk(name)
		if why != "" {
			out = append(out, wallTest{name: name, why: why, marked: marked})
		}
	}
	return out
}

func isPkgCall(call *ast.CallExpr, pkg, fn string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != fn {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// wallUse names the first wall-time dependence in one function body.
func wallUse(fd *ast.FuncDecl) string {
	fenced := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && isPkgCall(call, "testenv", "CostBoundsEnforced") {
			fenced = true
		}
		return true
	})
	found := ""
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if found != "" {
			return false
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			for _, fn := range []string{"After", "AfterFunc", "NewTimer", "NewTicker", "Tick", "Sleep"} {
				if isPkgCall(x, "time", fn) {
					found = "time." + fn
				}
			}
			for _, fn := range []string{"WithTimeout", "WithDeadline"} {
				if isPkgCall(x, "context", fn) {
					found = "context." + fn
				}
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "SetDeadline", "SetReadDeadline", "SetWriteDeadline":
					found = sel.Sel.Name
				case "Add":
					if inner, ok := sel.X.(*ast.CallExpr); ok && isPkgCall(inner, "time", "Now") {
						found = "time.Now().Add (a deadline)"
					}
				}
			}
		case *ast.BinaryExpr:
			if fenced {
				return true
			}
			switch x.Op {
			case token.LSS, token.GTR, token.LEQ, token.GEQ:
				ast.Inspect(x, func(m ast.Node) bool {
					if call, ok := m.(*ast.CallExpr); ok && (isPkgCall(call, "time", "Since") || isPkgCall(call, "time", "Until")) {
						found = "an elapsed-time comparison"
					}
					return found == ""
				})
			}
		}
		return found == ""
	})
	return found
}
