// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"math"
	"testing"
	"time"

	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// The rows of the pendingLimit table of notes/s5-s6-guard-spec.md §1:
// present elements win, a partial write keeps the stored ones (LPC TS
// §3.4.1.4) unless the delete filter names timePeriod, a full write
// replaces the list (spine-go: spine/function_data.go:59-63); a full write
// leaving an active limit without value is NaN (design decision). LPP
// values are magnitudes of the negative wire value.
func TestPendingLimit(t *testing.T) {
	stored := cs.Limit{Value: 4200, Active: true, Duration: 300 * time.Second, HasDuration: true}
	v := model.NewScaledNumberType
	b := func(x bool) *bool { return &x }
	d60 := &model.TimePeriodType{EndTime: model.NewAbsoluteOrRelativeTimeTypeFromDuration(60 * time.Second)}

	cases := []struct {
		name         string
		k            cs.Kind
		item         model.LoadControlLimitDataType
		partial, del bool
		want         cs.Limit
		wantNaN      bool
	}{
		{
			"present all", cs.LPC,
			model.LoadControlLimitDataType{Value: v(6000), IsLimitActive: b(false), TimePeriod: d60},
			true, false,
			cs.Limit{Value: 6000, Active: false, Duration: 60 * time.Second, HasDuration: true},
			false,
		},
		{"partial absent keeps stored", cs.LPC, model.LoadControlLimitDataType{}, true, false, stored, false},
		{
			"partial delete drops duration", cs.LPC,
			model.LoadControlLimitDataType{},
			true, true,
			cs.Limit{Value: 4200, Active: true},
			false,
		},
		{"full absent inactive is 0", cs.LPC, model.LoadControlLimitDataType{}, false, false, cs.Limit{}, false},
		{
			"full active without value is NaN", cs.LPC,
			model.LoadControlLimitDataType{IsLimitActive: b(true)},
			false, false,
			cs.Limit{Active: true},
			true,
		},
		{
			"full keeps no duration", cs.LPC,
			model.LoadControlLimitDataType{Value: v(6000), IsLimitActive: b(true)},
			false, false,
			cs.Limit{Value: 6000, Active: true},
			false,
		},
		{
			"LPP negative wire is a magnitude", cs.LPP,
			model.LoadControlLimitDataType{Value: v(-6000)},
			true, false,
			cs.Limit{Value: 6000, Active: true, Duration: 300 * time.Second, HasDuration: true},
			false,
		},
		{
			"LPP positive wire is negative", cs.LPP,
			model.LoadControlLimitDataType{Value: v(1000)},
			true, false,
			cs.Limit{Value: -1000, Active: true, Duration: 300 * time.Second, HasDuration: true},
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pendingLimit(tc.k, tc.item, tc.partial, tc.del, stored)
			if tc.wantNaN {
				if !math.IsNaN(got.Value) || got.Active != tc.want.Active {
					t.Fatalf("got %+v, want NaN value, active %v", got, tc.want.Active)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
