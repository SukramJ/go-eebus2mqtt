// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"reflect"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
)

// No key of the configuration reaches a report unclassified, and the table
// names no key that does not exist.
func TestConfigKeysClassified(t *testing.T) {
	typ := reflect.TypeFor[config.Config]()
	tags := map[string]bool{}
	for i := range typ.NumField() {
		tag := typ.Field(i).Tag.Get("yaml")
		if tag == "" {
			t.Errorf("field %s has no yaml tag", typ.Field(i).Name)
			continue
		}
		tags[tag] = true
		if classes[tag] == classUnknown {
			t.Errorf("%s is not classified", tag)
		}
	}
	for key := range classes {
		if !tags[key] {
			t.Errorf("%s is classified but is no configuration key", key)
		}
	}
}
