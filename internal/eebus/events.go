// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebus

import (
	"cmp"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
	"sort"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/client"
	"github.com/enbility/eebus-go/features/server"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/cs/lpc"
	"github.com/enbility/eebus-go/usecases/cs/lpp"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/spine"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// onEvent is the one event callback of both use cases (eebus-go:
// usecases/cs/lpc/types.go:9-54, cs/lpp/types.go:9-54).
func (c *Controller) onEvent(ski string, device spineapi.DeviceRemoteInterface, _ spineapi.EntityRemoteInterface, event eebusapi.EventType) {
	if !c.enter() {
		return
	}
	defer c.inflight.Done()
	switch event {
	// raised from the DeviceDiagnosis heartbeat notify (eebus-go:
	// usecases/cs/lpc/events.go:35-38); both use cases raise it for one
	// notify, which is harmless
	case lpc.DataUpdateHeartbeat, lpp.DataUpdateHeartbeat:
		if !c.fromGuard(ski) {
			return
		}
		c.m.Heartbeat(c.now())
	case lpc.LimitWriteApprovalRequired:
		c.approveLimits(cs.LPC, ski, device)
	case lpp.LimitWriteApprovalRequired:
		c.approveLimits(cs.LPP, ski, device)
	case lpc.DataUpdateLimit:
		c.limitReceived(cs.LPC)
	case lpp.DataUpdateLimit:
		c.limitReceived(cs.LPP)
	// both use cases raise it for a duration write and both must answer
	// (notes/lpc-lpp-facts.md §3)
	case lpc.ConfigurationWriteApprovalRequired:
		c.approveConfigs(cs.LPC, ski, device)
	case lpp.ConfigurationWriteApprovalRequired:
		c.approveConfigs(cs.LPP, ski, device)
	// DataUpdateFailsafe… is not used: the use cases raise all of them for any
	// written value (eebus-go: features/internal/deviceconfiguration.go,
	// CheckEventPayloadDataForFilter), see failsafeWritten
	case lpc.UseCaseSupportUpdate, lpp.UseCaseSupportUpdate:
		c.updateBox()
		c.updateGrid()
	default:
		return
	}
	c.flush()
	c.kick()
	c.notify()
}

// fromGuard reports whether a heartbeat or a configuration write of ski is the
// Energy Guard's: the box that holds the binding to the limit server, also after
// it has left, until another one binds. Before the first binding every guard
// counts, as a box may send its heartbeat before it binds; a configuration write
// is refused then in any case, as it needs a limit first (cs: ApproveConfig).
func (c *Controller) fromGuard(ski string) bool {
	holders := c.bindingHolders()
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	switch {
	case slices.Contains(holders, ski):
		c.guard = ski
	case len(holders) > 0:
		c.guard = holders[0]
	}
	return c.guard == "" || c.guard == ski
}

// bindingHolders are the SKIs of the connected devices bound to the LoadControl
// server; the library allows one binding (spine-go: spine/binding_manager.go,
// AddBinding).
func (c *Controller) bindingHolders() []string {
	f := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
	if f == nil {
		return nil
	}
	device := c.svc.LocalDevice()
	var out []string
	for _, d := range device.RemoteDevices() {
		if d.Address() == nil {
			continue // not discovered yet
		}
		for _, b := range device.BindingManager().BindingsForRemoteDevice(d) {
			if reflect.DeepEqual(b.ServerAddress, f.Address()) {
				out = append(out, d.Ski())
			}
		}
	}
	return out
}

// overtakeWait bounds the wait in settle. Our choice: far above the delay of a
// goroutine, far below the library's 10 s write timeout.
const overtakeWait = 200 * time.Millisecond

// settle waits until ready holds, at most overtakeWait. The library hands every
// event to a goroutine of its own (spine-go: spine/events.go, Publish), so a
// write can reach us before the heartbeat or the limit the box sent, and we
// acknowledged, ahead of it. Without the wait it was refused.
func (c *Controller) settle(ready func() bool) {
	deadline := time.Now().Add(overtakeWait)
	for !ready() && time.Now().Before(deadline) {
		select {
		case <-c.done:
			return
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (c *Controller) pendingLimits(k cs.Kind) map[model.MsgCounterType]ucapi.LoadLimit {
	if k == cs.LPP {
		return c.lpp.PendingProductionLimits()
	}
	return c.lpc.PendingConsumptionLimits()
}

func (c *Controller) approveOrDenyLimit(k cs.Kind, msg model.MsgCounterType, v cs.Verdict) {
	// the library sends error number 0 or 7 with the reason as description
	// (eebus-go: usecases/cs/lpc/usecase.go:121-133)
	if k == cs.LPP {
		c.lpp.ApproveOrDenyProductionLimit(msg, v.Accept, v.Reason)
		return
	}
	c.lpc.ApproveOrDenyConsumptionLimit(msg, v.Accept, v.Reason)
}

// captureWrite is the third approval callback of the LoadControl server
// feature: it keeps the raw write for approveLimits and refuses one whose form
// the bridge does not follow. The use cases approve what they don't recognise as
// theirs (eebus-go: usecases/cs/lpc/usecase.go, loadControlWriteCB) and the
// library would store it, while the machine never hears of it.
func (c *Controller) captureWrite(f spineapi.FeatureLocalInterface, msg *spineapi.Message) {
	if msg == nil || msg.RequestHeader == nil || msg.RequestHeader.MsgCounter == nil || msg.DeviceRemote == nil {
		// nothing to answer to: the write is neither approved nor applied
		c.log.Warn("eebus: limit write without message counter ignored")
		return
	}
	// All callbacks must approve; the first denial is the answer, and what comes
	// after it is dropped (spine-go: spine/feature_local.go, ApproveOrDenyWrite).
	// approveLimits waits for the message and denies with error 7 only, so the
	// refusal goes out before the message is handed over. Only a callback held up
	// for longer than captureWait could still lose to an error 7.
	if r := c.refuse(msg); r != nil {
		c.recordRefusal(msg, r)
		f.ApproveOrDenyWrite(msg, *model.NewErrorType(r.number, r.reason))
		c.caps.put(msg, r)
		return
	}
	c.capture(f, msg)
}

// captureConfig is captureWrite for the DeviceConfiguration server feature. It
// also refuses a write that is not from the box that sets the limits, see
// fromGuard: each server feature gives its own binding, so another trusted
// device can hold this one. A box sets up both, in any order, so a write that is
// ahead of the binding to the limits waits for it a moment.
func (c *Controller) captureConfig(f spineapi.FeatureLocalInterface, msg *spineapi.Message) {
	if msg == nil || msg.RequestHeader == nil || msg.RequestHeader.MsgCounter == nil || msg.DeviceRemote == nil {
		c.log.Warn("eebus: configuration write without message counter ignored")
		return
	}
	ski := msg.DeviceRemote.Ski()
	r := refuseConfigWrite(msg)
	if r == nil {
		c.settle(func() bool { return c.fromGuard(ski) })
		if !c.fromGuard(ski) {
			r = notLimitHolder
		}
	}
	if r != nil {
		c.recordConfigRefusal(msg, r)
		f.ApproveOrDenyWrite(msg, *model.NewErrorType(r.number, r.reason))
		c.caps.put(msg, r)
		return
	}
	c.capture(f, msg)
}

// capture approves msg and hands it over. The approval comes first, so whoever
// has the message does not wait for it; it may be the last one, which stores the
// write, so it is given under stateMu.
func (c *Controller) capture(f spineapi.FeatureLocalInterface, msg *spineapi.Message) {
	c.stateMu.Lock()
	f.ApproveOrDenyWrite(msg, model.ErrorType{ErrorNumber: model.ErrorNumberTypeNoError})
	c.stateMu.Unlock()
	c.caps.put(msg, nil)
}

// limitIDs are the ids of the two limits, by use case.
func (c *Controller) limitIDs() map[cs.Kind]model.LoadControlLimitIdType {
	ids := map[cs.Kind]model.LoadControlLimitIdType{}
	for _, k := range []cs.Kind{cs.LPC, cs.LPP} {
		if _, id, err := limitID(c.entity, k); err == nil {
			ids[k] = id
		}
	}
	return ids
}

func (c *Controller) refuse(msg *spineapi.Message) *refusal {
	return refuseLimitWrite(msg, slices.Collect(maps.Values(c.limitIDs())))
}

// recordRefusal logs the refusal for every use case the write names, for both
// when it names none.
func (c *Controller) recordRefusal(msg *spineapi.Message, r *refusal) {
	if !c.enter() {
		return
	}
	defer c.inflight.Done()
	ids := c.limitIDs()
	var kinds []cs.Kind
	for _, k := range []cs.Kind{cs.LPC, cs.LPP} {
		if id, ok := ids[k]; ok && namesLimit(msg, id) {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		kinds = []cs.Kind{cs.LPC, cs.LPP}
	}
	ski, now := msg.DeviceRemote.Ski(), c.now()
	c.stateMu.Lock()
	for _, k := range kinds {
		st := c.m.Status(k, now)
		c.recordVerdict(VerdictRecord{
			Kind: k, At: now, Verdict: c.m.RefuseLimit(k, r.reason, now), Limit: writtenLimit(k, msg, ids[k]),
			SKI: ski, State: st.State, Effective: st.Effective,
		})
	}
	c.stateMu.Unlock()
	c.log.Warn("eebus: limit write refused", "ski", ski, "msg", uint64(*msg.RequestHeader.MsgCounter), "reason", r.reason)
	c.notify()
}

// recordConfigRefusal logs the refusal of a configuration write for every use
// case it names, for both when it names none.
func (c *Controller) recordConfigRefusal(msg *spineapi.Message, r *refusal) {
	if !c.enter() {
		return
	}
	defer c.inflight.Done()
	ski, now := msg.DeviceRemote.Ski(), c.now()
	c.stateMu.Lock()
	w := configWrite(c.writtenConfigs(msg))
	kinds := configKinds(w)
	if len(kinds) == 0 {
		kinds = []cs.Kind{cs.LPC, cs.LPP}
	}
	for _, k := range kinds {
		st := c.m.Status(k, now)
		c.recordVerdict(VerdictRecord{
			Kind: k, At: now, Verdict: cs.Verdict{Reason: r.reason},
			SKI: ski, State: st.State, Effective: st.Effective,
			Config: true, Write: w,
		})
	}
	c.stateMu.Unlock()
	c.log.Warn("eebus: configuration write refused", "ski", ski, "msg", uint64(*msg.RequestHeader.MsgCounter), "reason", r.reason)
	c.notify()
}

// approveLimits answers the pending limit writes of k, oldest first. It
// runs on the library's approval goroutine; the wait for the captured
// message is bounded by captureWait.
func (c *Controller) approveLimits(k cs.Kind, ski string, device spineapi.DeviceRemoteInterface) {
	c.boxMu.Lock()
	c.guard = ski // the library passes on writes of the bound box only
	c.boxMu.Unlock()
	pending := c.pendingLimits(k)
	for _, counter := range slices.Sorted(maps.Keys(pending)) {
		msg, r := c.caps.get(device, counter, captureWait)
		kinds := []cs.Kind{k}
		if msg != nil {
			if r != nil {
				// captureWrite has answered and logged it; this sends nothing and
				// ends it in the use case
				c.approveOrDenyLimit(k, counter, cs.Verdict{Reason: r.reason})
				continue
			}
			ids := c.limitIDs()
			kinds = slices.DeleteFunc([]cs.Kind{cs.LPC, cs.LPP}, func(k cs.Kind) bool {
				id, ok := ids[k]
				return !ok || !namesLimit(msg, id)
			})
		}
		// every use case the write names has it, and would take it now
		c.settle(func() bool {
			return !slices.ContainsFunc(kinds, func(k cs.Kind) bool {
				_, ok := c.pendingLimits(k)[counter]
				return !ok || !c.m.AcceptsLimit(k, c.now())
			})
		})
		c.answerLimit(k, kinds, ski, counter, msg)
	}
}

// answerLimit decides on one write for all use cases it names, kinds; k is the
// one that asks. The answer to the box is one, too, so the rows say the same.
func (c *Controller) answerLimit(k cs.Kind, kinds []cs.Kind, ski string, counter model.MsgCounterType, msg *spineapi.Message) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	// a concurrent event, or the other use case, may have answered it already
	if _, still := c.pendingLimits(k)[counter]; !still {
		return
	}
	now := c.now()
	c.m.Tick(now)
	c.flushLocked()
	c.complete()

	limits, before := map[cs.Kind]cs.Limit{}, map[cs.Kind]cs.Status{}
	for _, k := range kinds {
		limits[k] = c.pendingOf(k, msg, counter, c.pendingLimits(k)[counter])
		before[k] = c.m.Status(k, now)
	}
	verdicts := c.m.ApproveLimits(limits, now)
	answer := func() {
		// the first denial is the answer: the one with the reason goes first
		for _, other := range []bool{false, true} {
			for _, k := range kinds {
				if (verdicts[k].Reason == cs.ReasonOtherLimit) == other {
					c.approveOrDenyLimit(k, counter, verdicts[k])
				}
			}
		}
	}
	if verdicts[k].Accept && msg != nil {
		f := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
		if !c.approveStored(f, msg, msg.Cmd.LoadControlLimitListData, answer) {
			c.log.Warn("eebus: limit write approved but not stored by the library", "ski", ski, "msg", uint64(counter))
			for _, k := range kinds {
				verdicts[k] = c.m.RefuseLimit(k, cs.ReasonNotStored, now)
			}
		}
	} else {
		answer()
	}
	c.complete()

	// The change a write causes follows its row: limitReceived waits for stateMu.
	for _, k := range kinds {
		l, v := limits[k], verdicts[k]
		c.recordVerdict(VerdictRecord{
			Kind: k, At: now, Verdict: v, Limit: l,
			SKI: ski, State: before[k].State, Effective: before[k].Effective,
		})
		c.log.Debug("eebus: limit write answered", "kind", k.String(), "msg", uint64(counter),
			"value", l.Value, "active", l.Active, "duration", l.Duration, "has_duration", l.HasDuration,
			"accept", v.Accept, "reason", v.Reason)
	}
}

// pendingOf is the limit a pending write leaves stored, from the captured
// raw message; without it, the upstream pending value.
func (c *Controller) pendingOf(k cs.Kind, msg *spineapi.Message, counter model.MsgCounterType, upstream ucapi.LoadLimit) cs.Limit {
	fallback := fallbackLimit(k, upstream.Value, upstream.IsActive, upstream.Duration)
	lc, id, err := limitID(c.entity, k)
	if err != nil {
		c.log.Warn("eebus: pending limit: falling back to the upstream value", "kind", k.String(), "error", err)
		return fallback
	}
	item, partial, deletesPeriod, ok := limitItem(msg, id)
	if !ok {
		c.log.Warn("eebus: pending limit: raw write not captured in time, falling back to the upstream value",
			"kind", k.String(), "msg", uint64(counter))
		return fallback
	}
	stored, err := readLimit(c.entity, k)
	if err != nil {
		c.log.Warn("eebus: pending limit: stored limit unreadable", "kind", k.String(), "error", err)
		stored = cs.Limit{Value: math.NaN()}
	}
	if mergesValues(msg) {
		if d, err := lc.GetLimitDataForId(id); err == nil && d != nil {
			item.Value = mergeNumber(item.Value, d.Value)
		}
	}
	l := pendingLimit(k, item, partial, deletesPeriod, stored)
	if _, _, err := remaining(item.TimePeriod); err != nil && l.Active {
		c.log.Warn("eebus: the end of the limit can't be read; it applies until the box changes it",
			"kind", k.String(), "msg", uint64(counter), "error", err)
	}
	return l
}

// limitReceived stores the limit the box wrote, read with the tolerant
// reader; an unreadable one is logged and not passed on.
func (c *Controller) limitReceived(k cs.Kind) {
	c.stateMu.Lock() // the list is complete, and the row of the write is recorded
	defer c.stateMu.Unlock()
	l, err := readLimit(c.entity, k)
	if err != nil {
		c.log.Error("eebus: limit received but unreadable", "kind", k.String(), "error", err)
		return
	}
	c.m.LimitReceived(k, l, c.now())
}

// flush states the limits the machine deactivated itself as deactivated:
// inactive, the time period deleted (eebus-go: usecases/cs/lpc/public.go:61-94;
// evcc: hems/eebus/eebus.go:442-469). A failed statement is retried.
func (c *Controller) flush() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.flushLocked()
}

func (c *Controller) flushLocked() {
	deactivations := c.m.TakeDeactivations()
	for _, k := range slices.Sorted(maps.Keys(deactivations)) {
		l := ucapi.LoadLimit{Value: wire(k, deactivations[k]), IsChangeable: true}
		var err error
		if k == cs.LPP {
			err = c.lpp.SetProductionLimit(l)
		} else {
			err = c.lpc.SetConsumptionLimit(l)
		}
		if err != nil {
			c.log.Error("eebus: stating the deactivated limit failed", "kind", k.String(), "error", err)
			c.m.RestoreDeactivation(k)
		}
	}
}

func (c *Controller) pendingConfigs(k cs.Kind) map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration {
	if k == cs.LPP {
		return c.lpp.PendingDeviceConfigurations()
	}
	return c.lpc.PendingDeviceConfigurations()
}

func (c *Controller) approveOrDenyConfig(k cs.Kind, msg model.MsgCounterType, v cs.Verdict) {
	if k == cs.LPP {
		c.lpp.ApproveOrDenyDeviceConfiguration(msg, v.Accept, v.Reason)
		return
	}
	c.lpc.ApproveOrDenyDeviceConfiguration(msg, v.Accept, v.Reason)
}

// writtenConfigs are the entries of a write for keys the bridge has, with the
// value each leaves stored; caller holds stateMu.
func (c *Controller) writtenConfigs(msg *spineapi.Message) []ucapi.PendingDeviceConfiguration {
	dc, err := server.NewDeviceConfiguration(c.entity)
	if err != nil || msg.Cmd.DeviceConfigurationKeyValueListData == nil {
		return nil
	}
	stored := c.storedConfigs()
	var out []ucapi.PendingDeviceConfiguration
	for _, e := range msg.Cmd.DeviceConfigurationKeyValueListData.DeviceConfigurationKeyValueData {
		if e.KeyId == nil {
			continue
		}
		d, err := dc.GetKeyValueDescriptionFoKeyId(*e.KeyId)
		if err != nil || d == nil || d.KeyName == nil {
			continue
		}
		value := e.Value
		for _, s := range stored {
			if value != nil && s.Value != nil && s.KeyId != nil && *s.KeyId == *e.KeyId && mergesValues(msg) {
				merged := *value // the message stays as it was sent
				merged.ScaledNumber = mergeNumber(value.ScaledNumber, s.Value.ScaledNumber)
				value = &merged
			}
		}
		out = append(out, ucapi.PendingDeviceConfiguration{KeyName: *d.KeyName, Value: value})
	}
	return out
}

// configKinds are the use cases a configuration write names; the duration is one
// value of both.
func configKinds(w cs.ConfigWrite) []cs.Kind {
	var kinds []cs.Kind
	if w.Duration != nil || w.Consumption != nil {
		kinds = append(kinds, cs.LPC)
	}
	if w.Duration != nil || w.Production != nil {
		kinds = append(kinds, cs.LPP)
	}
	return kinds
}

// approveConfigs answers pending device configuration writes, oldest first
// (evcc: hems/eebus/events.go:284-285), on every interface that raised them.
func (c *Controller) approveConfigs(k cs.Kind, ski string, device spineapi.DeviceRemoteInterface) {
	pending := c.pendingConfigs(k)
	for _, counter := range slices.Sorted(maps.Keys(pending)) {
		msg, r := c.caps.get(device, counter, captureWait)
		if r != nil {
			// captureConfig has answered and logged it, as in approveLimits
			c.approveOrDenyConfig(k, counter, cs.Verdict{Reason: r.reason})
			continue
		}
		w := configWrite(pending[counter])
		kinds := configKinds(w) // all of them must answer
		c.settle(func() bool {
			return c.m.AcceptsConfig(w, c.now()) && !slices.ContainsFunc(kinds, func(k cs.Kind) bool {
				_, ok := c.pendingConfigs(k)[counter]
				return !ok
			})
		})
		c.answerConfig(k, kinds, ski, counter, msg, w)
	}
}

// answerConfig decides on one configuration write, as answerLimit does.
func (c *Controller) answerConfig(k cs.Kind, kinds []cs.Kind, ski string, counter model.MsgCounterType, msg *spineapi.Message, w cs.ConfigWrite) {
	fromGuard := c.fromGuard(ski)
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if _, still := c.pendingConfigs(k)[counter]; !still {
		return
	}
	c.complete()
	if msg != nil {
		if written := c.writtenConfigs(msg); len(written) > 0 {
			w = configWrite(written)
		}
	}
	now := c.now()
	before := map[cs.Kind]cs.Status{}
	for _, k := range kinds {
		before[k] = c.m.Status(k, now)
	}
	v := c.m.ApproveConfig(w, now)
	if !fromGuard { // captureConfig refuses it, too, but may come later
		v = cs.ConfigVerdict{Verdict: cs.Verdict{Reason: cs.ReasonNotLimitHolder}}
	}
	if v.ClampDuration {
		// above the maximum the maximum becomes the failsafe duration
		// minimum (evcc: hems/eebus/events.go:304-309); persisted like
		// a value the box wrote
		c.clampDuration()
	}
	answer := func() {
		for _, k := range kinds {
			c.approveOrDenyConfig(k, counter, v.Verdict)
		}
	}
	if v.Accept && msg != nil {
		f := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceConfiguration, model.RoleTypeServer)
		if !c.approveStored(f, msg, msg.Cmd.DeviceConfigurationKeyValueListData, answer) {
			c.log.Warn("eebus: configuration write approved but not stored by the library", "ski", ski, "msg", uint64(counter))
			v.Verdict = cs.Verdict{Reason: cs.ReasonNotStored}
		} else {
			c.untaken[msg.Cmd.DeviceConfigurationKeyValueListData] = struct{}{}
		}
	} else {
		answer()
	}
	c.complete()
	for _, k := range kinds {
		c.recordVerdict(VerdictRecord{
			Kind: k, At: now, Verdict: v.Verdict,
			SKI: ski, State: before[k].State, Effective: before[k].Effective,
			Config: true, Write: w,
		})
		c.log.Debug("eebus: configuration write answered", "kind", k.String(), "msg", uint64(counter),
			"accept", v.Accept, "reason", v.Reason, "clamp", v.ClampDuration)
	}
}

// configWrite reads the entries of a configuration write; a duration key without
// a readable value is 0 (evcc: hems/eebus/events.go:338-351), a limit key
// without one NaN, so that cs refuses either.
func configWrite(configs []ucapi.PendingDeviceConfiguration) cs.ConfigWrite {
	var w cs.ConfigWrite
	for _, cfg := range configs {
		switch cfg.KeyName {
		case model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit:
			w.Consumption = configNumber(cfg.Value)
		case model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit:
			w.Production = configNumber(cfg.Value)
		case model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum:
			var d time.Duration
			if cfg.Value != nil && cfg.Value.Duration != nil {
				if dd, err := cfg.Value.Duration.GetTimeDuration(); err == nil {
					d = dd
				}
			}
			w.Duration = &d
		default:
		}
	}
	return w
}

func configNumber(v *model.DeviceConfigurationKeyValueValueType) *float64 {
	f := math.NaN()
	if v != nil && v.ScaledNumber != nil {
		f = v.ScaledNumber.GetValue()
	}
	return &f
}

// updateBox derives the box from the use cases' remote entities, which the
// library updates before it raises UseCaseSupportUpdate (eebus-go:
// usecases/usecase/usecase.go:229-238).
func (c *Controller) updateBox() {
	// The remote devices come from spine-go under its lock, as a copy
	// (spine/device_local.go:226-236); the device is removed before the
	// disconnect event is published (:175-184). eebus-go's
	// RemoteEntitiesScenarios() hands out its internal slice, which the other
	// use case's handler rewrites concurrently on a disconnect
	// (usecases/usecase/usecase.go:127-132, :256) — a data race CI caught.
	var device spineapi.DeviceRemoteInterface
	for _, d := range c.svc.LocalDevice().RemoteDevices() {
		if isEnergyGuard(d.UseCases()) {
			device = d
			break
		}
	}
	var b BoxState
	if device != nil {
		b.Connected, b.SKI = true, device.Ski()
		seen := map[string]bool{}
		for _, uc := range device.UseCases() {
			for _, s := range uc.UseCaseSupport {
				if s.UseCaseName != nil && !seen[string(*s.UseCaseName)] {
					seen[string(*s.UseCaseName)] = true
					b.UseCases = append(b.UseCases, string(*s.UseCaseName))
				}
			}
		}
		sort.Strings(b.UseCases)
		c.readClassification(device, &b)
	}
	c.boxMu.Lock()
	if device == nil {
		// A disconnected box stays known (BoxState.SKI is "empty until a
		// box is paired"), so the coordinator can state connected=false.
		b = c.box
		b.Connected = false
	} else if c.box.SKI == b.SKI {
		// What the box said before stays until it says it again: a
		// reconnect is a new remote device without data.
		b.Brand = cmp.Or(b.Brand, c.box.Brand)
		b.Model = cmp.Or(b.Model, c.box.Model)
		b.Serial = cmp.Or(b.Serial, c.box.Serial)
		b.ShipID = c.box.ShipID
	}
	c.box = b
	c.boxMu.Unlock()
}

// readClassification fills brand, model and serial from the manufacturer
// data on the box's device information entity — the fields spine-go states
// them in for its own devices (spine-go: spine/device_local.go:581-592) —
// and asks for the data while it is missing. No use case of the bridge
// reads it; the answer comes back as a data change (boxWatcher).
func (c *Controller) readClassification(device spineapi.DeviceRemoteInterface, b *BoxState) {
	e := device.Entity([]model.AddressEntityType{model.AddressEntityType(spine.DeviceInformationEntityId)})
	if e == nil {
		return
	}
	dc, err := client.NewDeviceClassification(c.entity, e)
	if err != nil {
		c.log.Debug("eebus: the box offers no device classification", "ski", b.SKI, "error", err)
		return
	}
	d, err := dc.GetManufacturerDetails()
	if err != nil {
		if _, err := dc.RequestManufacturerDetails(); err != nil {
			c.log.Debug("eebus: requesting the manufacturer data failed", "ski", b.SKI, "error", err)
		}
		return
	}
	b.Brand = cmp.Or(str(d.BrandName), str(d.VendorName))
	b.Model = cmp.Or(str(d.DeviceName), str(d.DeviceCode))
	b.Serial = str(d.SerialNumber)
}

func str[T ~string](p *T) string {
	if p == nil {
		return ""
	}
	return string(*p)
}

// boxWatcher takes the manufacturer data a remote device sent.
type boxWatcher struct{ c *Controller }

var _ spineapi.EventHandlerInterface = boxWatcher{}

func (w boxWatcher) HandleEvent(p spineapi.EventPayload) {
	c := w.c
	if p.EventType != spineapi.EventTypeDataChange || p.ChangeType != spineapi.ElementChangeUpdate ||
		p.Function != model.FunctionTypeDeviceClassificationManufacturerData || !c.enter() {
		return
	}
	defer c.inflight.Done()
	c.updateBox()
	c.notify()
}

// isEnergyGuard reports whether a remote device announces LPC or LPP in the
// Energy Guard role, the counterpart of the bridge's CS use cases.
func isEnergyGuard(ucs []model.UseCaseInformationDataType) bool {
	return announces(ucs, model.UseCaseActorTypeEnergyGuard,
		model.UseCaseNameTypeLimitationOfPowerConsumption, model.UseCaseNameTypeLimitationOfPowerProduction)
}

// announces reports whether a remote device states one of the use cases in
// the given role.
func announces(ucs []model.UseCaseInformationDataType, actor model.UseCaseActorType, names ...model.UseCaseNameType) bool {
	for _, uc := range ucs {
		if uc.Actor == nil || *uc.Actor != actor {
			continue
		}
		for _, s := range uc.UseCaseSupport {
			if s.UseCaseName != nil && slices.Contains(names, *s.UseCaseName) {
				return true
			}
		}
	}
	return false
}

// limitWatcher re-reads the limits after a remote write that carries no
// value. The use cases raise DataUpdateLimit only for a written item with a
// value (eebus-go: features/internal/loadcontrol.go:44-52, the check of
// usecases/cs/lpc/events.go:145-157), so a value-less deactivation — the
// case the tolerant reader exists for (notes/fork-diff-facts.md §3) — and
// the value-less partial shapes of HL-LPC §6.11.4 would otherwise never
// reach the machine. Measured in TestBox_ValuelessFullListDeactivation_Releases.
type limitWatcher struct{ c *Controller }

var _ spineapi.EventHandlerInterface = limitWatcher{}

func (w limitWatcher) HandleEvent(p spineapi.EventPayload) {
	c := w.c
	if p.EventType != spineapi.EventTypeDataChange || p.ChangeType != spineapi.ElementChangeUpdate ||
		p.CmdClassifier == nil || *p.CmdClassifier != model.CmdClassifierTypeWrite ||
		p.Function != model.FunctionTypeLoadControlLimitListData || p.LocalFeature == nil ||
		p.LocalFeature != c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer) {
		return
	}
	data, ok := p.Data.(*model.LoadControlLimitListDataType)
	if !ok || !c.enter() {
		return
	}
	defer c.inflight.Done()
	handled := false
	for _, k := range []cs.Kind{cs.LPC, cs.LPP} {
		_, id, err := limitID(c.entity, k)
		if err != nil {
			continue
		}
		for _, it := range data.LoadControlLimitData {
			if it.LimitId != nil && *it.LimitId == id && it.Value == nil {
				c.limitReceived(k)
				handled = true
			}
		}
	}
	if handled {
		c.flush()
		c.kick()
		c.notify()
	}
}

// onGridEvent is the callback of the MGCP and MPC use cases (eebus-go:
// usecases/ma/mgcp/types.go, ma/mpc/types.go). Every event re-reads both
// snapshots from the stored data, so the value state is always the stored
// item's and a disconnect (UseCaseSupportUpdate with a nil entity,
// usecases/usecase/usecase.go:229-238) empties them.
func (c *Controller) onGridEvent(_ string, _ spineapi.DeviceRemoteInterface, _ spineapi.EntityRemoteInterface, _ eebusapi.EventType) {
	if !c.enter() {
		return
	}
	defer c.inflight.Done()
	c.updateGrid()
	c.notify()
}

// updateGrid reads the grid connection point and the monitored unit of the
// box's device only; another trusted device's is logged, not read.
func (c *Controller) updateGrid() {
	c.gridMu.Lock()
	defer c.gridMu.Unlock()
	c.boxMu.Lock()
	ski := c.box.SKI
	c.boxMu.Unlock()

	var grid, unit Grid
	if ski != "" {
		if dev := c.svc.LocalDevice().RemoteDeviceForSki(ski); dev != nil {
			grid = c.firstOffered(dev, c.mgcp.IsCompatibleEntityType, mgcpMeasurements, true)
			unit = c.firstOffered(dev, c.mpc.IsCompatibleEntityType, mpcMeasurements, false)
		}
	}
	for _, d := range c.svc.LocalDevice().RemoteDevices() {
		// without a known box nothing is "another" device yet
		if ski == "" || d.Ski() == ski {
			continue
		}
		for _, e := range d.Entities() {
			if e.EntityType() == model.EntityTypeTypeGridConnectionPointOfPremises {
				c.gridRd.warnOnce(d.Ski(), "other_device", slog.String("ski", d.Ski()))
			}
		}
	}
	c.boxMu.Lock()
	c.grid, c.unit = grid, unit
	c.boxMu.Unlock()
}

// firstOffered is the snapshot of the first compatible entity that offers
// a value; a CEM without measurements is compatible with MGCP but offers
// nothing.
func (c *Controller) firstOffered(dev spineapi.DeviceRemoteInterface, compatible func(spineapi.EntityRemoteInterface) bool, specs []measurementSpec, factor bool) Grid {
	for _, e := range dev.Entities() {
		if !compatible(e) {
			continue
		}
		if g := c.gridRd.read(c.entity, e, specs, factor); len(g) > 0 {
			return g
		}
	}
	return Grid{}
}
