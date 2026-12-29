// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"maps"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestAddonTranslations holds the labels of the add-on's configuration page to
// the options: Home Assistant shows the raw key for an option without a label.
func TestAddonTranslations(t *testing.T) {
	t.Parallel()
	read := func(name string, into any) {
		b, err := os.ReadFile("../../addon/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(b, into); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var manifest struct {
		Schema map[string]any `yaml:"schema"`
	}
	read("config.yaml", &manifest)
	want := slices.Sorted(maps.Keys(manifest.Schema))
	if len(want) == 0 {
		t.Fatal("no schema in addon/config.yaml")
	}
	for _, lang := range []string{"en", "de"} {
		var labels struct {
			Configuration map[string]struct {
				Name        string `yaml:"name"`
				Description string `yaml:"description"`
			} `yaml:"configuration"`
		}
		read("translations/"+lang+".yaml", &labels)
		if got := slices.Sorted(maps.Keys(labels.Configuration)); !slices.Equal(got, want) {
			t.Errorf("%s: labels for %v, options are %v", lang, got, want)
		}
		for key, l := range labels.Configuration {
			if l.Name == "" || l.Description == "" {
				t.Errorf("%s: %s has no name or no description", lang, key)
			}
		}
	}
}
