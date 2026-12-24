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
// The grid tests (grid_test.go) meet two more races of eebus-go v0.8.0 in
// the Monitoring Appliance use cases, both between the handlers of two
// events of the same use case: the first sort of a scenario's stored
// ServerFeatures slice (usecases/usecase/events.go:109 against :118) when
// the box's entities arrive, and the remote entity scenarios slice
// (usecases/usecase/usecase.go:215 against :256) when the link is removed.
// The race detector reports each pair once per process, so an unlucky
// test fails at random; those tests skip as well.
//
// CI and `make test` run the packages that use it a second time without
// the race detector.
func SkipLibraryRace(tb testing.TB) {
	tb.Helper()
	if raceDetector && os.Getenv("EEBUS_TEST_FINDINGS") != "1" {
		tb.Skip("FINDING (reported): data race inside the eeBUS libraries, see eebustest.SkipLibraryRace")
	}
}
