// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package failsafe

import (
	"math"
	"os"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

// A failsafe value the box wrote survives a restart and wins over the
// configured preset (plan C3). Bite: make Store.Load return Written{}
// before reading the file.
func TestWrittenValuesSurviveARestartAndWin(t *testing.T) {
	dir := t.TempDir()
	preset := Values{ConsumptionLimit: 4200, DurationMinimum: 2 * time.Hour}

	if err := NewStore(dir).Save(Written{
		ConsumptionLimit: ptr(3800.0),
		ProductionLimit:  ptr(0.0),
		DurationMinimum:  ptr(int64((6 * time.Hour).Seconds())),
	}); err != nil {
		t.Fatal(err)
	}

	w, err := NewStore(dir).Load() // a new store: what a restart sees
	if err != nil {
		t.Fatal(err)
	}
	got := Resolve(preset, w)
	if got.ConsumptionLimit != 3800 {
		t.Errorf("consumption limit %v, want the written 3800", got.ConsumptionLimit)
	}
	if got.ProductionLimit == nil || *got.ProductionLimit != 0 {
		t.Errorf("production limit %v, want the written 0", got.ProductionLimit)
	}
	if got.DurationMinimum != 6*time.Hour {
		t.Errorf("duration minimum %s, want the written 6h", got.DurationMinimum)
	}
}

func TestPresetsApplyUntilWritten(t *testing.T) {
	w, err := NewStore(t.TempDir()).Load()
	if err != nil {
		t.Fatal(err)
	}
	preset := Values{ConsumptionLimit: 4200, ProductionLimit: ptr(1000.0), DurationMinimum: 2 * time.Hour}
	got := Resolve(preset, w)
	if got.ConsumptionLimit != 4200 || *got.ProductionLimit != 1000 || got.DurationMinimum != 2*time.Hour {
		t.Fatalf("Resolve without written values = %+v, want the preset", got)
	}
	// Resolve must not alias the preset's pointer when a value is written.
	got = Resolve(preset, Written{ProductionLimit: ptr(500.0)})
	*got.ProductionLimit = 1
	if *preset.ProductionLimit != 1000 {
		t.Fatal("Resolve aliased the preset")
	}
}

func TestInvalidValuesAreRefused(t *testing.T) {
	cases := map[string]Written{
		"negative consumption": {ConsumptionLimit: ptr(-1.0)},
		"NaN production":       {ProductionLimit: ptr(math.NaN())},
		"duration below 2h":    {DurationMinimum: ptr(int64(3600))},
		"duration above 24h":   {DurationMinimum: ptr(int64(25 * 3600))},
	}
	for name, w := range cases {
		t.Run(name, func(t *testing.T) {
			if err := NewStore(t.TempDir()).Save(w); err == nil {
				t.Fatal("Save accepted an invalid value")
			}
		})
	}
}

func TestCorruptFileStopsTheStart(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := os.WriteFile(s.Path(), []byte(`{"consumption_limit_w": -5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("Load accepted a negative stored limit")
	}
	if err := os.WriteFile(s.Path(), []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("Load accepted a corrupt file")
	}
}
