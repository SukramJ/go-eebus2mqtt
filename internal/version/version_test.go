// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package version

import (
	"strings"
	"testing"
)

func TestStringNamesVersionCommitAndBuildDate(t *testing.T) {
	t.Parallel()

	got := String()
	for _, want := range []string{"go-eebus2mqtt", Version, Commit, BuildDate} {
		if !strings.Contains(got, want) {
			t.Errorf("String() = %q, missing %q", got, want)
		}
	}
}
