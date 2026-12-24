// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"os"
	"testing"
)

// SkipLibraryRace skips a test under the race detector where the fake box
// trips a data race inside the libraries: a notify or reply without filter
// stores the received object itself (spine-go: spine/function_data.go:59-63)
// and publishes the same object to the asynchronous event handlers
// (spine/feature_local.go:839-856, spine/events.go:108); the next partial
// notify then rewrites it (model/*_additions.go UpdateList) while an EG
// handler still reads it (eebus-go: features/internal/*.go
// CheckEventPayloadDataForFilter). Reported, not fixed; set
// EEBUS_TEST_FINDINGS=1 to run anyway.
//
// The race detector reports each pair once per process, so an unlucky test
// fails at random. The grid tests skip as well, because the Monitoring
// Appliance use cases read stored objects the same way.
//
// CI and `make test` run the packages that use it a second time without
// the race detector.
func SkipLibraryRace(tb testing.TB) {
	tb.Helper()
	if raceDetector && os.Getenv("EEBUS_TEST_FINDINGS") != "1" {
		tb.Skip("FINDING (reported): data race inside the eeBUS libraries, see eebustest.SkipLibraryRace")
	}
}
