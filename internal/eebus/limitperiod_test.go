// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// An active limit applies from its receipt whatever its period says about a
// start (LPC TS V1.0.0 §2.6.1.1 [LPC-004]; Table 23 has no start), and without
// an expiry when its end can't be read: it is never taken for a limit that has
// run out. The next correct write applies as well. Bite: HasDuration true for
// an unreadable end.
func TestLimitWrite_Period(t *testing.T) {
	at := func(d time.Duration) string { return time.Now().UTC().Add(d).Format("2006-01-02T15:04:05Z") }
	for _, tc := range []struct {
		name   string
		period obj
		want   time.Duration // 0: no expiry; -1: not looked at
	}{
		{"relative", obj{"endTime": "PT1H"}, time.Hour},
		{"absolute", obj{"endTime": at(time.Hour)}, time.Hour},
		{"starts now", obj{"startTime": "PT0S", "endTime": "PT1H"}, time.Hour},
		{"started", obj{"startTime": at(-time.Minute), "endTime": at(time.Hour)}, time.Hour},
		{"box clock ahead", obj{"startTime": at(5 * time.Second), "endTime": "PT1H"}, time.Hour},
		{"box clock ahead, absolute end", obj{"startTime": at(5 * time.Second), "endTime": at(time.Hour)}, time.Hour},
		{"unreadable start", obj{"startTime": "nonsense", "endTime": "PT1H"}, time.Hour},
		{"start only", obj{"startTime": "PT0S"}, 0},
		{"unreadable end", obj{"endTime": "nonsense"}, 0},
		// an expiry once the library reads offsets, none before
		{"offset", obj{"endTime": time.Now().Add(time.Hour).In(time.FixedZone("", 3600)).Format("2006-01-02T15:04:05-07:00")}, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p, id := commissioned(t)
			n := r.verdictCount()
			p.result("write", p.writeLimit(r, nil, activeLimit(1000, obj{"limitId": id, "timePeriod": tc.period}), nil), 0)
			r.inForce("the limit applies", 1000)
			got := []cs.Limit{r.verdictAfter(n).Limit, r.ctl.Status(cs.LPC).Stored}
			for i, l := range got {
				if tc.want >= 0 && (l.HasDuration != (tc.want > 0) || l.Duration > tc.want+time.Second || l.Duration < tc.want-10*time.Second) {
					t.Errorf("%s: %+v, want a duration of %s", []string{"answer", "stored"}[i], l, tc.want)
				}
			}
			p.result("next write", p.writeLimit(r, nil, activeLimit(2000, obj{"limitId": id, "timePeriod": obj{"endTime": "PT1H"}}), nil), 0)
			r.inForce("the next limit applies", 2000)
			if l := r.ctl.Status(cs.LPC).Stored; !l.HasDuration || l.Duration < 59*time.Minute {
				t.Errorf("stored %+v, want an hour", l)
			}
		})
	}
}

// A limit whose end is readable and over is a deactivation, as one with a
// duration of 0 (LPC IG V1.1.0 §2.2).
func TestLimitWrite_PeriodOver_Releases(t *testing.T) {
	for _, period := range []obj{
		{"endTime": "PT0S"},
		{"endTime": "-PT1H"},
		{"startTime": "-PT2H", "endTime": "-PT1H"},
	} {
		r, p, id := commissioned(t)
		p.result("write", p.writeLimit(r, nil, activeLimit(1000, obj{"limitId": id, "timePeriod": period}), nil), 0)
		r.waitState(cs.LPC, cs.UnlimitedControlled)
	}
}
