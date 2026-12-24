// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
)

type fakeSource struct{ lpc, lpp cs.Status }

func (f fakeSource) Status(k cs.Kind) cs.Status {
	if k == cs.LPP {
		return f.lpp
	}
	return f.lpc
}

func (f fakeSource) Box() eebus.BoxState { return eebus.BoxState{} }

// A box may state a number JSON has none for; the view stays valid JSON and
// gives it as text.
func TestViewNonFiniteNumbers(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	limits := limitlog.Open(limitlog.Options{Dir: t.TempDir(), Now: func() time.Time { return now }})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = limits.Close(ctx)
	})
	nan := math.NaN()
	limits.Append(limitlog.Record{Time: now, UseCase: "lpc", Kind: limitlog.KindNack, Value: &nan})

	v := NewView(now, Inputs{
		Source: fakeSource{
			lpc: cs.Status{Kind: cs.LPC, Stored: cs.Limit{Value: math.Inf(1)}, StoredAt: now},
			lpp: cs.Status{Kind: cs.LPP, Stored: cs.Limit{Value: math.Inf(-1)}, StoredAt: now},
		},
		LimitLog: limits,
	})
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("view is no JSON: %v", err)
	}
	var got struct {
		UseCases []struct {
			Stored struct {
				ValueW any `json:"value_w"`
			} `json:"stored"`
		} `json:"use_cases"`
		Verdicts []struct {
			ValueW any `json:"value_w"`
		} `json:"verdicts"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if len(got.UseCases) != 2 || got.UseCases[0].Stored.ValueW != "+Inf" || got.UseCases[1].Stored.ValueW != "-Inf" {
		t.Errorf("stored limits = %+v, want the texts +Inf and -Inf", got.UseCases)
	}
	if len(got.Verdicts) != 1 || got.Verdicts[0].ValueW != "NaN" {
		t.Errorf("verdicts = %+v, want the text NaN", got.Verdicts)
	}
}
