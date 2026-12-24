// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package conformance

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// upstream maps a fork of the evidence to the import path its packages keep
// (the replace lines of go.mod).
var upstream = map[string]string{
	"github.com/SukramJ/ship-go":  "github.com/enbility/ship-go",
	"github.com/SukramJ/spine-go": "github.com/enbility/spine-go",
	"github.com/SukramJ/eebus-go": "github.com/enbility/eebus-go",
}

// pinned is the module go.mod resolves an import path to.
type pinned struct{ path, version, dir string }

func resolve(root, importPath string) (pinned, error) {
	cmd := exec.Command("go", "list", "-m", "-json", importPath) //nolint:gosec,noctx // a constant of this file
	cmd.Dir = root
	b, err := cmd.Output()
	if err != nil {
		return pinned{}, fmt.Errorf("go list -m %s: %w", importPath, err)
	}
	var m struct {
		Path, Version, Dir string
		Replace            *struct{ Path, Version, Dir string }
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return pinned{}, err
	}
	if m.Replace != nil {
		return pinned{m.Replace.Path, m.Replace.Version, m.Replace.Dir}, nil
	}
	return pinned{m.Path, m.Version, m.Dir}, nil
}

// runName resolves the evidence name in file to the name `go test` prints:
// a declared function TestX (with its subtest), or Suite.Method as
// Runner/Method, where Runner is the one function that runs the suite.
func runName(file, name string) (string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	fn, sub, _ := strings.Cut(name, "/")
	suite, method, isSuite := strings.Cut(fn, ".")
	if !isSuite {
		if !declares(f, "", fn) {
			return "", fmt.Errorf("%s is not declared", fn)
		}
		return name, nil
	}
	if !declares(f, suite, method) {
		return "", fmt.Errorf("%s is not declared", fn)
	}
	siblings, err := filepath.Glob(filepath.Join(filepath.Dir(file), "*_test.go"))
	if err != nil {
		return "", err
	}
	var runners []string
	for _, s := range siblings {
		g, err := parser.ParseFile(token.NewFileSet(), s, nil, parser.SkipObjectResolution)
		if err != nil {
			return "", err
		}
		for _, d := range g.Decls {
			if d, ok := d.(*ast.FuncDecl); ok && d.Recv == nil && strings.HasPrefix(d.Name.Name, "Test") && runsSuite(d, suite) {
				runners = append(runners, d.Name.Name)
			}
		}
	}
	if len(runners) != 1 {
		return "", fmt.Errorf("%d runners of suite %s, want one", len(runners), suite)
	}
	out := runners[0] + "/" + method
	if sub != "" {
		out += "/" + sub
	}
	return out, nil
}

// declares reports whether f has the function name, as a method of recv
// when that is set.
func declares(f *ast.File, recv, name string) bool {
	return slices.ContainsFunc(f.Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != name {
			return false
		}
		if recv == "" || fn.Recv == nil {
			return recv == "" && fn.Recv == nil
		}
		t := fn.Recv.List[0].Type
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		id, ok := t.(*ast.Ident)
		return ok && id.Name == recv
	})
}

// runsSuite reports whether fn passes new(suite) or &suite{…} to suite.Run.
func runsSuite(fn *ast.FuncDecl, suite string) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Run" {
			return true
		}
		var t ast.Expr
		switch a := call.Args[1].(type) {
		case *ast.CallExpr:
			if id, ok := a.Fun.(*ast.Ident); ok && id.Name == "new" && len(a.Args) == 1 {
				t = a.Args[0]
			}
		case *ast.UnaryExpr:
			if lit, ok := a.X.(*ast.CompositeLit); ok {
				t = lit.Type
			}
		}
		if id, ok := t.(*ast.Ident); ok && id.Name == suite {
			found = true
		}
		return true
	})
	return found
}

// checkLibrary runs the upstream tests the rows name and reports what does
// not hold (notes/s11-transport-ids.md §8.3). Only the cited tests run: some
// upstream packages fail as a whole on a host (§8.2 there).
func checkLibrary(root string, coverage []cov) ([]string, error) {
	var problems []string
	type want struct{ id, evidence, name string }
	pins := map[string]pinned{}
	// A run per package for the plain tests and one for the methods and
	// subtests: one pattern for both would run whole suites.
	type run struct {
		pkg string
		sub bool
	}
	byRun := map[run][]want{}
	for _, c := range coverage {
		m := libraryEvidence.FindStringSubmatch(c.evidence)
		if m == nil {
			continue
		}
		mod, version, file, name := m[1], m[2], m[3], m[4]
		add := func(format string, args ...any) {
			problems = append(problems, fmt.Sprintf("%s: %s: ", c.id, c.evidence)+fmt.Sprintf(format, args...))
		}
		importPath := upstream[mod]
		if importPath == "" {
			add("unknown module")
			continue
		}
		p, ok := pins[importPath]
		if !ok {
			var err error
			if p, err = resolve(root, importPath); err != nil {
				return nil, err
			}
			pins[importPath] = p
		}
		if p.path != mod || p.version != version {
			add("go.mod pins %s@%s; read the evidence again", p.path, p.version)
			continue
		}
		test, err := runName(filepath.Join(p.dir, filepath.FromSlash(file)), name)
		if err != nil {
			add("%v", err)
			continue
		}
		pkg := importPath + "/" + path.Dir(file)
		key := run{pkg, strings.Contains(test, "/")}
		byRun[key] = append(byRun[key], want{c.id, c.evidence, test})
	}
	for key, wants := range byRun {
		pkg := key.pkg
		var levels [2][]string // test, and method or subtest
		for _, w := range wants {
			for i, name := range strings.Split(w.name, "/") {
				if i < len(levels) {
					levels[i] = append(levels[i], regexp.QuoteMeta(name))
				}
			}
		}
		pattern := "^(" + strings.Join(levels[0], "|") + ")$"
		if key.sub {
			pattern += "/^(" + strings.Join(levels[1], "|") + ")$"
		}
		events, output, err := goTest(root, "-mod=readonly", "-timeout=300s", "-run", pattern, pkg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w\n%s", pkg, err, output)
		}
		packageOK := slices.Contains(events, event{Action: "pass", Package: pkg})
		for _, w := range wants {
			s := seen(events, pkg, w.name)
			if s == "" && !packageOK {
				s = "the package did not pass:\n" + output
			}
			if s != "" {
				problems = append(problems, fmt.Sprintf("%s: %s: %s", w.id, w.evidence, s))
			}
		}
	}
	return problems, nil
}

// The upstream tests cited as evidence exist at the pinned version, run and
// pass. A new pin turns every row red until its evidence has been read again.
// Bite: misspell a cited test.
func TestCoverage_LibraryRows(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("compiles and runs upstream tests")
	}
	// Some upstream tests hold wall-clock windows of 10 ms, which the CI
	// hosts of the other systems miss; the code they test is the same.
	if runtime.GOOS != "linux" {
		t.Skip("upstream tests run on Linux only")
	}
	problems, err := checkLibrary(moduleRoot(t), readCoverage(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// A declared upstream test is no evidence by itself: it may skip, and a
// wrong name selects nothing without an error (notes/s11-transport-ids.md
// §8.1).
// Bite: drop the event check of checkLibrary → the skipping row turns green.
func TestCoverage_LibraryRowsRunTheEvidence(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("compiles and runs upstream tests")
	}
	root := moduleRoot(t)
	p, err := resolve(root, "github.com/enbility/ship-go")
	if err != nil {
		t.Fatal(err)
	}
	at := p.path + "@" + p.version + ":"
	problems, err := checkLibrary(root, []cov{
		{"skips", classLibrary, at + "mdns/helper_test.go:TestValidateTxtversOrder", ""},
		{"undeclared", classLibrary, at + "ship/hs_init_server_test.go:InitServerSuite.Test_NoSuchMethod", ""},
		{"no-subtest", classLibrary, at + "ship/helper_test.go:TestJsonFromEEBUSJsonWhitespace/no_such_subtest", ""},
		{"good", classLibrary, at + "ship/hs_init_server_test.go:InitServerSuite.Test_ServerWait_InvalidMsgType", ""},
		{"old-pin", classLibrary, p.path + "@v0.0.1:ship/helper_test.go:TestJsonFromEEBUSJsonWhitespace", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"skips": "skip of", "undeclared": "is not declared", "no-subtest": "no pass event", "old-pin": "go.mod pins"}
	for _, pr := range problems {
		id, _, _ := strings.Cut(pr, ":")
		w, ok := want[id]
		if !ok || !strings.Contains(pr, w) {
			t.Errorf("unexpected problem %s", pr)
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("no problem reported for %v", slices.Sorted(maps.Keys(want)))
	}
}
