// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
)

// FuzzWrite: whatever the page submits sets a test limit only with a finite
// power above 0, and only the two test limits can be written.
func FuzzWrite(f *testing.F) {
	for _, v := range []string{"0", "4200", "-1", "NaN", " 42 ", "1e400", "", "Inf", "0x1p4", "1_000"} {
		f.Add(itemTestLimit, v)
		f.Add(itemTestLimitLPP, v)
		f.Add("lpc_limit", v)
	}
	f.Fuzz(func(t *testing.T, key, value string) {
		src := &fakeSource{setW: -1}
		a := &adapter{d: &Deps{Cfg: &config.Config{TestLimitTTL: time.Hour}, Source: src, Logger: slog.New(slog.DiscardHandler)}}
		err := a.Write(context.Background(), "", key, value)
		set := src.setTTL != 0
		if key != itemTestLimit && key != itemTestLimitLPP {
			if !errors.Is(err, bridgeui.ErrNotWritable) || set || len(src.cleared) != 0 {
				t.Fatalf("%q = %q: %v, set %t, cleared %v", key, value, err, set, src.cleared)
			}
			return
		}
		if set && (!(src.setW > 0) || math.IsInf(src.setW, 0)) {
			t.Fatalf("%q set a test limit of %v W", value, src.setW)
		}
		if (err == nil) != (set != (len(src.cleared) == 1)) {
			t.Fatalf("%q: %v, set %t, cleared %v", value, err, set, src.cleared)
		}
	})
}
