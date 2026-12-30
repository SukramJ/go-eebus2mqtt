// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package conformance

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// row is one line of testdata/atc_catalog.tsv.
type row struct{ spec, id, status, summary string }

// cov is one line of testdata/coverage.tsv.
type cov struct{ id, class, evidence, note string }

// event is one line of `go test -json`.
type event struct{ Action, Package, Test string }

// The classes of coverage.tsv.
const (
	classTest          = "test"
	classLibrary       = "library"
	classNotApplicable = "not-applicable"
	classOpen          = "open"
	classAlso          = "also"
)

const (
	catalogFile  = "testdata/atc_catalog.tsv"
	coverageFile = "testdata/coverage.tsv"
	minReason    = 20 // characters of a not-applicable note
)

var (
	idForm = regexp.MustCompile(`^(ATC_(LPC|LPP|MGCP|MPC)_(COM|INS[12]|SCE[1-7])_(PT|NT)_(CS|MA|GCP)[A-Za-z0-9]+_[0-9]{3}` +
		`|TC_(SHIP|SPINE|SPS)_[A-Z]+_[0-9]{3})$`)
	// idToken finds an id-shaped token in a test name, of any role.
	idToken = regexp.MustCompile(`ATC_(LPC|LPP|MGCP|MPC)_[A-Z0-9]+_(PT|NT)_[A-Za-z0-9]+_[0-9]{3}|TC_(SHIP|SPINE|SPS)_[A-Z]+_[0-9]{3}`)
	// ownEvidence is `<package dir>:<Test>[/<subtest>…]`.
	ownEvidence = regexp.MustCompile(`^((?:internal|cmd)/[a-z0-9/]+):(Test[^\s/]*(?:/\S+)?)$`)
	// libraryEvidence is `<module>@<version>:<file>:<TestX[/sub] or Suite.Method>`.
	libraryEvidence = regexp.MustCompile(`^(github\.com/\S+?)@(v[^:\s]+):(\S+_test\.go):(\S+)$`)
)

// readTSV returns the fields of the data lines, after the header line.
func readTSV(t *testing.T, file string, columns ...string) [][]string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	header := false
	for i, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		line = strings.TrimSuffix(line, "\r") // a Windows checkout
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if !header {
			if !slices.Equal(f, columns) {
				t.Fatalf("%s:%d: columns %q, want %q", file, i+1, f, columns)
			}
			header = true
			continue
		}
		if len(f) != len(columns) {
			t.Fatalf("%s:%d: %d fields, want %d", file, i+1, len(f), len(columns))
		}
		out = append(out, f)
	}
	return out
}

func readCatalog(t *testing.T) []row {
	t.Helper()
	lines := readTSV(t, catalogFile, "spec", "test_id", "status", "summary")
	out := make([]row, len(lines))
	for i, f := range lines {
		out[i] = row{f[0], f[1], f[2], f[3]}
	}
	return out
}

func readCoverage(t *testing.T) []cov {
	t.Helper()
	lines := readTSV(t, coverageFile, "test_id", "class", "evidence", "note")
	out := make([]cov, len(lines))
	for i, f := range lines {
		out[i] = cov{f[0], f[1], f[2], f[3]}
	}
	return out
}

// checkClasses holds coverage.tsv against the catalog: every id has exactly
// one classifying row, no row names an unknown id, and each class carries
// its fields.
func checkClasses(catalog []row, coverage []cov) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	known := make(map[string]bool, len(catalog))
	for _, r := range catalog {
		known[r.id] = true
	}
	class := map[string][]string{}
	for _, c := range coverage {
		if !known[c.id] {
			add("%s: not in the catalog", c.id)
		}
		own, lib := ownEvidence.MatchString(c.evidence), libraryEvidence.MatchString(c.evidence)
		switch c.class {
		case classTest:
			if !own {
				add("%s: %s row with evidence %q", c.id, c.class, c.evidence)
			}
		case classLibrary:
			if !lib || c.note == "" {
				add("%s: library row with evidence %q and note %q", c.id, c.evidence, c.note)
			}
		case classAlso:
			if !own && !lib {
				add("%s: also row with evidence %q", c.id, c.evidence)
			}
			continue
		case classNotApplicable:
			if c.evidence != "" || len(c.note) < minReason {
				add("%s: not-applicable needs a reason and no evidence, has note %q", c.id, c.note)
			}
		case classOpen:
			if c.evidence != "" || !strings.HasPrefix(c.note, "missing: ") {
				add("%s: open needs a note starting with \"missing: \", has %q", c.id, c.note)
			}
		default:
			add("%s: unknown class %q", c.id, c.class)
		}
		class[c.id] = append(class[c.id], c.class)
	}
	for _, r := range catalog {
		if n := len(class[r.id]); n != 1 {
			add("%s: %d classifying rows %v, want one", r.id, n, class[r.id])
		}
	}
	for _, c := range coverage {
		if c.class == classAlso && slices.Contains(class[c.id], classNotApplicable) {
			add("%s: also row beside not-applicable", c.id)
		}
	}
	return problems
}

// seen is what the events say about test name of pkg: "" when it passed and
// neither it, a parent nor a child skipped or failed.
func seen(events []event, pkg, name string) string {
	passed := false
	for _, e := range events {
		if e.Package != pkg || e.Test == "" {
			continue
		}
		related := e.Test == name || strings.HasPrefix(e.Test, name+"/") || strings.HasPrefix(name, e.Test+"/")
		if !related {
			continue
		}
		switch e.Action {
		case "skip", "fail":
			return e.Action + " of " + e.Test
		case "pass":
			passed = passed || e.Test == name
		}
	}
	if !passed {
		return "no pass event"
	}
	return ""
}

// checkBound holds the test rows and our also rows against a real run.
func checkBound(module string, coverage []cov, events []event) []string {
	var problems []string
	for _, c := range coverage {
		m := ownEvidence.FindStringSubmatch(c.evidence)
		if m == nil || c.class != classTest && c.class != classAlso {
			continue
		}
		if c.class == classTest && !strings.Contains(m[2], c.id) {
			problems = append(problems, fmt.Sprintf("%s: the evidence %s does not name the id", c.id, c.evidence))
		}
		if s := seen(events, module+"/"+m[1], m[2]); s != "" {
			problems = append(problems, fmt.Sprintf("%s: %s: %s", c.id, c.evidence, s))
		}
	}
	return problems
}

// checkStray reports every test that ran under an id-shaped name without a
// row for that id. The name may end in the id or carry more after it.
func checkStray(module string, coverage []cov, events []event) []string {
	bound := map[string]bool{}
	for _, c := range coverage {
		if m := ownEvidence.FindStringSubmatch(c.evidence); m != nil {
			bound[c.id+" "+module+"/"+m[1]+" "+m[2]] = true
		}
	}
	var problems []string
	for _, e := range events {
		if e.Action != "run" {
			continue
		}
		ids := idToken.FindAllStringIndex(e.Test, -1)
		if len(ids) == 0 {
			continue
		}
		// A subtest below the bound name belongs to it: cut the name at the
		// end of the path element that carries the last id.
		last := ids[len(ids)-1]
		name := e.Test
		if i := strings.IndexByte(name[last[1]:], '/'); i >= 0 {
			name = name[:last[1]+i]
		}
		id := e.Test[last[0]:last[1]]
		if !bound[id+" "+e.Package+" "+name] {
			problems = append(problems, fmt.Sprintf("%s: %s in %s is no evidence of that id", id, name, e.Package))
		}
	}
	slices.Sort(problems)
	return slices.Compact(problems)
}

// goTest runs `go test -json` in the module root and returns its events. A
// failing test is not an error here, it is in the events; output is what
// the run printed beside them.
func goTest(root string, args ...string) (events []event, output string, err error) {
	cmd := exec.Command("go", append([]string{"test", "-json", "-count=1"}, args...)...) //nolint:gosec,noctx // our own arguments; -timeout bounds the run
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if _, isExit := errors.AsType[*exec.ExitError](err); err != nil && !isExit {
		return nil, stderr.String(), err
	}
	var plain strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		var e struct {
			event
			Output string
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			plain.Write(sc.Bytes())
			plain.WriteByte('\n')
			continue
		}
		if e.Action == "output" || e.Action == "build-output" {
			plain.WriteString(e.Output)
			continue
		}
		events = append(events, e.event)
	}
	return events, plain.String() + stderr.String(), sc.Err()
}

// moduleRoot is the directory of go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatal(err)
	}
	return dir
}

const module = "github.com/SukramJ/go-eebus2mqtt"

// boundRun is the one nested run of the tests that carry an id, without
// -race: under -race most of them skip (eebustest.SkipLibraryRace).
var (
	boundOutput string // what the bound tests printed, set by boundRun
	testLine    = regexp.MustCompile(`(?m)^.*(?:_test\.go:\d+:|--- FAIL|panic: ).*$`)
	// eebustest.ShipTraceMark
	shipTraceLine = regexp.MustCompile(`(?m)^.*ship-go trace:.*$`)
)

var boundRun = sync.OnceValues(func() ([]event, error) {
	b, err := os.ReadFile(coverageFile)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for line := range strings.Lines(string(b)) {
		if f := strings.Split(line, "\t"); len(f) == 4 {
			if m := ownEvidence.FindStringSubmatch(f[2]); m != nil {
				dirs = append(dirs, "./"+m[1]+"/")
			}
		}
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)
	root, err := filepath.Abs("../..")
	if err != nil {
		return nil, err
	}
	events, output, err := goTest(root, append([]string{"-timeout=280s", "-run", "ATC"}, dirs...)...)
	if err != nil {
		return nil, fmt.Errorf("%w\n%s", err, output)
	}
	for _, dir := range dirs {
		pkg := module + strings.TrimSuffix(strings.TrimPrefix(dir, "."), "/")
		if !slices.ContainsFunc(events, func(e event) bool { return e.Package == pkg && e.Action == "run" }) {
			return nil, fmt.Errorf("no test ran in %s:\n%s", pkg, output)
		}
	}
	boundOutput = output
	return events, nil
})

// The catalog holds the ids of the roles the bridge takes, counted per
// specification and actor (notes/conformance-catalog.md §1–§4,
// notes/transport-ids.md §9.3), each once and well-formed. Bite: delete a
// catalog row.
func TestCatalog_Counts(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(catalogFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"not included in this repository", "eebus.org"} {
		if !strings.Contains(string(b), s) {
			t.Errorf("the header lacks the specification notice (%q)", s)
		}
	}
	marks := []string{"m", "r", "o", "o/m"}
	got, ids := map[string]int{}, map[string]bool{}
	catalog := readCatalog(t)
	for _, r := range catalog {
		m := idForm.FindStringSubmatch(r.id)
		if m == nil {
			t.Errorf("%s: malformed id", r.id)
			continue
		}
		if ids[r.id] {
			t.Errorf("%s: listed twice", r.id)
		}
		ids[r.id] = true
		if r.summary == "" {
			t.Errorf("%s: no summary", r.id)
		}
		want, key, status := "HL-"+m[2], r.spec+" "+m[5], marks
		if m[6] != "" {
			want, key, status = "TS-"+m[6], r.spec, []string{"M"}
			if m[6] == "SPS" {
				status = []string{"-"} // the document has no mark
			}
		}
		if r.spec != want || !slices.Contains(status, r.status) {
			t.Errorf("%s: spec %q status %q, want %s and one of %v", r.id, r.spec, r.status, want, status)
		}
		got[key]++
	}
	for key, n := range map[string]int{
		"HL-LPC CS": 43, "HL-LPP CS": 43, "HL-MGCP MA": 29, "HL-MGCP GCP": 18, "HL-MPC MA": 34,
		"TS-SHIP": 33, "TS-SPINE": 27, "TS-SPS": 22,
	} {
		if got[key] != n {
			t.Errorf("%s: %d ids, want %d", key, got[key], n)
		}
	}
	if len(catalog) != 249 {
		t.Errorf("%d ids, want 249", len(catalog))
	}
}

// Every id of the catalog is classified, once.
// Bite: delete a coverage row.
func TestCoverage_Classified(t *testing.T) {
	t.Parallel()
	for _, p := range checkClasses(readCatalog(t), readCoverage(t)) {
		t.Error(p)
	}
}

// The bound tests ran and passed, and none of their subtests skipped.
// Bite: t.Skip at the top of a bound subtest.
func TestCoverage_BoundTestsPass(t *testing.T) {
	t.Parallel()
	events, err := boundRun()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range checkBound(module, readCoverage(t), events) {
		t.Error(p)
	}
	if t.Failed() {
		t.Logf("the bound tests said:\n%s", strings.Join(testLine.FindAllString(boundOutput, 40), "\n"))
		if trace := shipTraceLine.FindAllString(boundOutput, 400); len(trace) > 0 {
			t.Logf("ship-go logged about the missed connections:\n%s", strings.Join(trace, "\n"))
		}
	}
}

// No test runs under an id it is not the evidence of.
// Bite: a subtest named after an id that is not in the catalog.
func TestCoverage_NoStrayIDs(t *testing.T) {
	t.Parallel()
	events, err := boundRun()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range checkStray(module, readCoverage(t), events) {
		t.Error(p)
	}
}

// The rules themselves, on invented files and events.
// Bite: drop the child check of seen → "a child skips".
func TestCheck_Rules(t *testing.T) {
	t.Parallel()
	const a, b = "ATC_LPC_COM_PT_CSInit_001", "ATC_LPC_COM_PT_CSInit_002"
	catalog := []row{{id: a}, {id: b}}
	ev := func(action, test string) event { return event{action, module + "/internal/cs", test} }
	parent, name := "TestATC_LPC", "TestATC_LPC/"+a
	bound := cov{a, classTest, "internal/cs:" + name, ""}
	open := cov{b, classOpen, "", "missing: a box"}
	good := []event{ev("run", parent), ev("run", name), ev("pass", name), ev("pass", parent)}
	const reason = "a reason that is long enough"

	for _, tc := range []struct {
		name     string
		coverage []cov
		events   []event
		want     string // "" for none
	}{
		{"pass", []cov{bound, open}, good, ""},
		{"the test skips", []cov{bound, open}, []event{ev("run", name), ev("skip", name), ev("pass", parent)}, "skip of"},
		{"a child skips", []cov{bound, open}, append(slices.Clone(good), ev("skip", name+"/lpp")), "skip of"},
		{"a parent fails", []cov{bound, open}, []event{ev("pass", name), ev("fail", parent)}, "fail of"},
		{"the test fails", []cov{bound, open}, []event{ev("fail", name)}, "fail of"},
		{"no event", []cov{bound, open}, nil, "no pass event"},
		{"another package passes", []cov{bound, open}, []event{{"pass", module + "/internal/eebus", name}}, "no pass event"},
		{"the evidence lacks the id", []cov{{a, classTest, "internal/cs:" + parent, ""}, open}, good, "does not name the id"},
		{"also need not name it", []cov{bound, {a, classAlso, "internal/cs:" + parent, ""}, open}, good, ""},
		{"also is held to the run", []cov{bound, {a, classAlso, "internal/cs:TestOther", ""}, open}, good, "no pass event"},
		{"an id without a row", []cov{bound}, good, "0 classifying rows"},
		{"two classifying rows", []cov{bound, open, {b, classNotApplicable, "", reason}}, good, "2 classifying rows"},
		{"only an also row", []cov{bound, {b, classAlso, "internal/cs:" + parent, ""}}, good, "0 classifying rows"},
		{"a row outside the catalog", []cov{bound, open, {"ATC_LPC_COM_PT_CSInit_009", classOpen, "", "missing: x"}}, good, "not in the catalog"},
		{"not applicable without a reason", []cov{bound, {b, classNotApplicable, "", ""}}, good, "needs a reason"},
		{"open without missing", []cov{bound, {b, classOpen, "", "later"}}, good, "missing: "},
		{"library without a file", []cov{bound, {b, classLibrary, "github.com/x/y@v1.0.0:TestX", "n"}}, good, "library row"},
		{"unknown class", []cov{bound, open, {b, "tested", "", ""}}, good, "unknown class"},
		{"a stray id", []cov{bound, open}, append(slices.Clone(good), ev("run", parent+"/"+b)), "is no evidence"},
		{"a subtest of the bound test", []cov{bound, open}, append(slices.Clone(good), ev("run", name+"/sub"), ev("pass", name+"/sub")), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := slices.Concat(checkClasses(catalog, tc.coverage), checkBound(module, tc.coverage, tc.events), checkStray(module, tc.coverage, tc.events))
			switch {
			case tc.want == "" && len(got) != 0:
				t.Errorf("problems %q, want none", got)
			case tc.want != "" && !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, tc.want) }):
				t.Errorf("problems %q, want one with %q", got, tc.want)
			}
		})
	}
}
