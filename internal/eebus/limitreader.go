// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from eebus-go, Copyright 2022 Andreas Linde & Timo Vogel, Copyright 2023-2024 Andreas Linde, MIT.

package eebus

import (
	"errors"
	"fmt"

	"github.com/enbility/eebus-go/features/server"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/util"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// errNoValue is an active limit stored without a value.
var errNoValue = errors.New("eebus: active limit without value")

// limitFilter is the description filter of the use case's limit (eebus-go:
// usecases/cs/lpc/usecase.go:102-107; LPP direction Produce,
// usecases/cs/lpp/usecase.go:101-106).
func limitFilter(k cs.Kind) model.LoadControlLimitDescriptionDataType {
	dir := model.EnergyDirectionTypeConsume
	if k == cs.LPP {
		dir = model.EnergyDirectionTypeProduce
	}
	return model.LoadControlLimitDescriptionDataType{
		LimitType:      util.Ptr(model.LoadControlLimitTypeTypeSignDependentAbsValueLimit),
		LimitCategory:  util.Ptr(model.LoadControlCategoryTypeObligation),
		LimitDirection: util.Ptr(dir),
		ScopeType:      util.Ptr(model.ScopeTypeTypeActivePowerLimit),
	}
}

// limitID is the local limit id of the use case.
func limitID(entity spineapi.EntityLocalInterface, k cs.Kind) (*server.LoadControl, model.LoadControlLimitIdType, error) {
	lc, err := server.NewLoadControl(entity)
	if err != nil {
		return nil, 0, err
	}
	descs, err := lc.GetLimitDescriptionsForFilter(limitFilter(k))
	if err != nil || len(descs) != 1 || descs[0].LimitId == nil {
		return nil, 0, fmt.Errorf("eebus: %s limit description not found", k)
	}
	return lc, *descs[0].LimitId, nil
}

// readLimit reads the stored limit of the use case, tolerating a value-less
// inactive limit (notes/fork-diff-facts.md §3). Upstream returns
// ErrDataNotAvailable whenever the value is nil (eebus-go:
// usecases/cs/lpc/public.go:39-42). Here a nil value of an inactive limit
// reads as {Active false, Value 0}; a nil value of an active one is an
// error; otherwise as upstream (:44-55), plus HasDuration. The LPP value is
// negated to a magnitude. Duration is the library's remaining wall-clock
// time (notes/lpc-lpp-facts.md §2).
func readLimit(entity spineapi.EntityLocalInterface, k cs.Kind) (cs.Limit, error) {
	lc, id, err := limitID(entity, k)
	if err != nil {
		return cs.Limit{}, err
	}
	d, err := lc.GetLimitDataForId(id)
	if err != nil || d == nil || d.LimitId == nil {
		return cs.Limit{}, fmt.Errorf("eebus: %s limit data not available", k)
	}
	return limitOf(k, *d)
}

// limitOf converts stored limit data, the rule of readLimit.
func limitOf(k cs.Kind, d model.LoadControlLimitDataType) (cs.Limit, error) {
	var l cs.Limit
	l.Active = d.IsLimitActive != nil && *d.IsLimitActive
	switch {
	case d.Value != nil:
		l.Value = magnitude(k, d.Value.GetValue())
	case l.Active:
		return cs.Limit{}, errNoValue
	}
	if d.TimePeriod != nil && d.TimePeriod.EndTime != nil {
		l.HasDuration = true
		if dur, err := d.TimePeriod.GetDuration(); err == nil {
			l.Duration = dur
			if dur == 0 {
				// as upstream, eebus-go: usecases/cs/lpc/public.go:50-53
				l.Active = false
			}
		}
	}
	return l, nil
}

// magnitude turns a wire value into the machine's watts: LPP limits are
// negative on the wire (notes/lpc-lpp-facts.md §2), so a positive wire
// value becomes negative, which cs refuses as invalid.
func magnitude(k cs.Kind, v float64) float64 {
	if k == cs.LPP {
		v = -v
	}
	if v == 0 {
		return 0 // no -0
	}
	return v
}

// wire turns the machine's watts back into the wire value.
func wire(k cs.Kind, v float64) float64 { return magnitude(k, v) }
