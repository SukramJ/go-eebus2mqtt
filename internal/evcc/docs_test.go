// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package evcc

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// TestDocsSnippetMatchesTheProfile is the contract of docs/evcc.md (pattern
// go-keba2mqtt: internal/evcc/docs_test.go), extended to the two named
// blocks of docs/evcc.md — the `custom` HEMS with the grid meter and the
// `relay` alternative: every topic a block names is one of this profile's
// status topics, every getter reads `.val`, no `timeout` anywhere, and
// every evcc/hems key is read by one of the blocks.
func TestDocsSnippetMatchesTheProfile(t *testing.T) {
	t.Parallel()
	md, err := os.ReadFile("../../docs/evcc.md")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may carry CRLF line endings.
	md = bytes.ReplaceAll(md, []byte("\r\n"), []byte("\n"))
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllSubmatch(md, -1)

	const own = "0123456789abcdef0123456789abcdef01234567"
	hems := map[string]string{}
	for _, k := range HEMSKeys() {
		hems[hass.StateTopic("eebus", own, hass.GroupEVCCHEMS, k)] = k
	}
	grid := map[string]bool{}
	for _, k := range GridKeys() {
		grid[hass.StateTopic("eebus", own, hass.GroupEVCCGrid, k)] = true
	}

	named := map[string]map[string]any{}
	read := map[string]bool{}
	for _, b := range blocks {
		if bytes.Contains(b[1], []byte("timeout")) {
			t.Errorf("a snippet sets a timeout; evcc would then treat a steady value as outdated:\n%s", b[1])
		}
		var doc map[string]any
		if err := yaml.Unmarshal(b[1], &doc); err != nil {
			t.Fatalf("snippet is not YAML: %v", err)
		}
		h, _ := doc["hems"].(map[string]any)
		typ, _ := h["type"].(string)
		if _, dup := named[typ]; dup || typ == "" {
			t.Fatalf("want one block per hems type, got a second or empty %q", typ)
		}
		named[typ] = doc
		delete(doc, "mqtt") // evcc's own broker settings, not a getter
		walk(doc, func(path string, src map[string]any) {
			topic, _ := src["topic"].(string)
			if src["source"] != "mqtt" {
				t.Errorf("%s: source %v, want mqtt", path, src["source"])
			}
			if src["jq"] != ".val" {
				t.Errorf("%s reads %s without jq: .val", path, topic)
			}
			switch {
			case hems[topic] != "":
				read[hems[topic]] = true
			case grid[topic]:
			default:
				t.Errorf("%s: %q is not a status topic of the profile", path, topic)
			}
		})
	}
	types := make([]string, 0, len(named))
	for k := range named {
		types = append(types, k)
	}
	slices.Sort(types)
	if !slices.Equal(types, []string{"custom", "relay"}) {
		t.Fatalf("named blocks %v, want custom and relay", types)
	}
	for _, k := range HEMSKeys() {
		if !read[k] {
			t.Errorf("no snippet reads the published key %q", k)
		}
	}
	if _, ok := named["custom"]["meters"]; !ok {
		t.Error("the custom block has no grid meter")
	}
}

// walk calls fn for every map that names a topic, with its YAML path.
func walk(v any, fn func(path string, src map[string]any)) {
	var rec func(path string, v any)
	rec = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if _, ok := x["topic"]; ok {
				fn(path, x)
				return
			}
			for k, e := range x {
				rec(strings.TrimPrefix(path+"."+k, "."), e)
			}
		case []any:
			for _, e := range x {
				rec(path+"[]", e)
			}
		}
	}
	rec("", v)
}

// TestDocsGridKeys: every grid topic the snippets name is one the profile
// publishes, and the page no longer says the grid topics are not published.
func TestDocsGridKeys(t *testing.T) {
	t.Parallel()
	md, err := os.ReadFile("../../docs/evcc.md")
	if err != nil {
		t.Fatal(err)
	}
	md = bytes.ReplaceAll(md, []byte("\r\n"), []byte("\n"))

	const own = "0123456789abcdef0123456789abcdef01234567"
	published := map[string]bool{}
	for _, k := range GridKeys() {
		published[hass.StateTopic("eebus", own, hass.GroupEVCCGrid, k)] = true
	}
	re := regexp.MustCompile(`eebus/status/` + own + `/evcc/grid/[a-z_0-9]+`)
	named := re.FindAllString(string(md), -1)
	if len(named) == 0 {
		t.Fatal("the page names no grid topic")
	}
	for _, topic := range named {
		if !published[topic] {
			t.Errorf("the page names %s, which the profile does not publish", topic)
		}
	}
	flat := strings.Join(strings.Fields(string(md)), " ")
	for _, stale := range []string{"does not publish them yet", "not publish them yet", "not published yet"} {
		if strings.Contains(flat, stale) {
			t.Errorf("the page still says %q", stale)
		}
	}
}
