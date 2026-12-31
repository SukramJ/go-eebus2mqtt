// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"math"
	"slices"
	"sync"
	"time"

	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// captureWait bounds the wait for the raw message of a pending write; then the
// adapter falls back to the upstream pending value (a design decision). Well
// inside the library's 10 s write timeout (spine-go:
// spine/feature_local.go:46).
const captureWait = 2 * time.Second

// captureTTL drops captured messages nobody asked for.
const captureTTL = 30 * time.Second

// captureKey names a write: a box counts its messages anew after a reconnect,
// and the library then has a new remote device for it.
type captureKey struct {
	device  spineapi.DeviceRemoteInterface
	counter model.MsgCounterType
}

type captured struct {
	ready   chan struct{}
	msg     *spineapi.Message
	refused *refusal // the capture callback has refused it; nil: approved
	created time.Time
}

// captures holds the raw pending writes. The upstream pending getter
// defaults absent fields (eebus-go: usecases/cs/lpc/public.go:121-137) and
// the raw message map is private (usecase.go:23), so the adapter registers
// its own write-approval callback on the LoadControl server feature
// (spine-go: api/feature.go:35, :56).
type captures struct {
	mu sync.Mutex
	m  map[captureKey]*captured
}

func newCaptures() *captures { return &captures{m: map[captureKey]*captured{}} }

// entry returns the slot of k; caller holds mu.
func (c *captures) entry(k captureKey) *captured {
	e, ok := c.m[k]
	if !ok {
		e = &captured{ready: make(chan struct{}), created: time.Now()}
		c.m[k] = e
	}
	return e
}

// put stores msg, and why it was refused if it was, and releases its waiters.
func (c *captures) put(msg *spineapi.Message, refused *refusal) {
	if msg == nil || msg.RequestHeader == nil || msg.RequestHeader.MsgCounter == nil || msg.DeviceRemote == nil {
		return
	}
	k := captureKey{msg.DeviceRemote, *msg.RequestHeader.MsgCounter}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, e := range c.m {
		if time.Since(e.created) > captureTTL {
			delete(c.m, key)
		}
	}
	e := c.entry(k)
	if e.msg == nil {
		e.msg, e.refused = msg, refused
		close(e.ready)
	}
}

// get waits up to wait for the message of (device, counter); nil: it did not come.
func (c *captures) get(device spineapi.DeviceRemoteInterface, counter model.MsgCounterType, wait time.Duration) (*spineapi.Message, *refusal) {
	c.mu.Lock()
	e := c.entry(captureKey{device, counter})
	c.mu.Unlock()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-e.ready:
		return e.msg, e.refused
	case <-t.C:
		return nil, nil
	}
}

// limitItem finds the item of limit id in a write, and whether the write is
// partial and deletes the item's time period. An entry next to a delete filter
// alone counts as partial: SPINE wants none there, the library merges it
// (spine-go: model/update.go, UpdateList).
func limitItem(msg *spineapi.Message, id model.LoadControlLimitIdType) (item model.LoadControlLimitDataType, partial, deletesPeriod, ok bool) {
	if msg == nil || msg.Cmd.LoadControlLimitListData == nil {
		return item, false, false, false
	}
	for _, it := range msg.Cmd.LoadControlLimitListData.LoadControlLimitData {
		if it.LimitId != nil && *it.LimitId == id {
			item, ok = it, true
			break
		}
	}
	partial = msg.FilterPartial != nil || msg.FilterDelete != nil
	if del := msg.FilterDelete; del != nil && del.LoadControlLimitDataElements != nil &&
		del.LoadControlLimitDataElements.TimePeriod != nil {
		sel := del.LoadControlLimitListDataSelectors
		deletesPeriod = sel == nil || sel.LimitId == nil || *sel.LimitId == id
	}
	return item, partial, deletesPeriod, ok
}

// refusal is why the bridge does not follow a write, before its values are
// looked at.
type refusal struct {
	number model.ErrorNumberType
	reason string
}

var (
	// the write contradicts itself, lacks something required, or asks for what
	// the use case does not allow
	ambiguousWrite = &refusal{model.ErrorNumberTypeCommandRejected, cs.ReasonAmbiguousLimit}
	// a form of SPINE (Protocol Specification V1.3.0 §5.3.4.2 Table 6) that the
	// bridge does not support
	unsupportedWrite = &refusal{model.ErrorNumberTypeRestrictedFunctionExchangeCombinationNotSupported, cs.ReasonUnsupportedLimit}

	// error 7 is the use case's answer to a failsafe value that can't be applied
	// (LPC TS V1.0.0 §3.4.2.4)
	unsupportedConfig = &refusal{model.ErrorNumberTypeCommandRejected, cs.ReasonUnsupportedConfig}
	notLimitHolder    = &refusal{model.ErrorNumberTypeCommandRejected, cs.ReasonNotLimitHolder}
)

// refuseLimitWrite is nil for a write the bridge can follow. Such a write says
// with the limitId, the primary identifier (LPC TS V1.0.0 §3.2.2.2.2.2 Table
// 23), which of the limits ids every entry changes, and a delete filter reaches
// only limits it has an entry for: the use cases, and with them the machine,
// hear of a limit by its entry alone.
//
// A partial filter's selector beside the identifier is tolerated. SPINE does not
// allow it (§5.3.4.6 rule 2), but it can't be misunderstood while it names the
// one entry.
//
// A whole write replaces the list (spine-go: spine/function_data.go,
// UpdateData). A limit it leaves out is not changed by it: its machine keeps it,
// and the bridge puts its entry back (complete.go).
func refuseLimitWrite(msg *spineapi.Message, ids []model.LoadControlLimitIdType) *refusal {
	if msg.Cmd.LoadControlLimitListData == nil {
		return ambiguousWrite
	}
	items := msg.Cmd.LoadControlLimitListData.LoadControlLimitData
	ours := func(id *model.LoadControlLimitIdType) bool { return id != nil && slices.Contains(ids, *id) }

	del := msg.FilterDelete
	if del != nil {
		// the end of the period is the one deletion the use case has (LPC TS §3.4.1.4)
		el, sel := del.LoadControlLimitDataElements, del.LoadControlLimitListDataSelectors
		if el == nil || el.TimePeriod == nil ||
			el.LimitId != nil || el.IsLimitActive != nil || el.IsLimitChangeable != nil || el.Value != nil ||
			sel != nil && !ours(sel.LimitId) {
			return ambiguousWrite
		}
	}
	var selector *model.LoadControlLimitListDataSelectorsType
	if msg.FilterPartial != nil {
		selector = msg.FilterPartial.LoadControlLimitListDataSelectors
		if selector != nil && !ours(selector.LimitId) {
			return ambiguousWrite
		}
	}

	switch {
	case len(items) == 0 && del != nil && msg.FilterPartial == nil:
		return unsupportedWrite // deletes only
	case len(items) == 0:
		return ambiguousWrite
	case len(items) == 1 && items[0].LimitId == nil && msg.FilterPartial != nil:
		return unsupportedWrite // for the selected limit, or for all
	}

	whole := msg.FilterPartial == nil && del == nil
	seen := map[model.LoadControlLimitIdType]bool{}
	for _, it := range items {
		if !ours(it.LimitId) || seen[*it.LimitId] || whole && it.IsLimitActive == nil {
			return ambiguousWrite
		}
		seen[*it.LimitId] = true
	}
	if selector != nil && (len(items) != 1 || !seen[*selector.LimitId]) {
		return ambiguousWrite
	}

	if del != nil {
		period, sel := del.LoadControlLimitDataElements.TimePeriod, del.LoadControlLimitListDataSelectors
		if period.StartTime != nil && period.EndTime == nil || // the library deletes the end with it
			sel == nil && len(seen) < len(ids) ||
			sel != nil && !seen[*sel.LimitId] {
			return unsupportedWrite
		}
	}
	return nil
}

// refuseConfigWrite is nil for a configuration write the bridge can follow: every
// entry has a keyId of its own, the primary identifier (LPC TS V1.0.0
// §3.2.2.2.3.2 Table 25), and nothing else in the write says what it changes. The
// use cases, and with them the machine, hear of the entries alone, while the
// library also applies the filters (spine-go: model/update.go, UpdateList).
//
// A selector is tolerated under the rule of refuseLimitWrite. A deletion is not:
// a written value replaces the stored one without it. Unknown keys are left to
// the library and to complete.go.
func refuseConfigWrite(msg *spineapi.Message) *refusal {
	data := msg.Cmd.DeviceConfigurationKeyValueListData
	if data == nil || len(data.DeviceConfigurationKeyValueData) == 0 || msg.FilterDelete != nil {
		return unsupportedConfig
	}
	seen := map[model.DeviceConfigurationKeyIdType]bool{}
	for _, it := range data.DeviceConfigurationKeyValueData {
		if it.KeyId == nil || seen[*it.KeyId] {
			return unsupportedConfig
		}
		seen[*it.KeyId] = true
	}
	if msg.FilterPartial != nil {
		sel := msg.FilterPartial.DeviceConfigurationKeyValueListDataSelectors
		if sel != nil && (sel.KeyId == nil || len(seen) != 1 || !seen[*sel.KeyId]) {
			return unsupportedConfig
		}
	}
	return nil
}

// namesLimit reports whether an entry or a filter's selector names limit id;
// the selector of a delete filter counts only for a write without entries.
func namesLimit(msg *spineapi.Message, id model.LoadControlLimitIdType) bool {
	if _, _, _, ok := limitItem(msg, id); ok {
		return true
	}
	selects := func(f *model.FilterType) bool {
		if f == nil || f.LoadControlLimitListDataSelectors == nil {
			return false
		}
		sel := f.LoadControlLimitListDataSelectors.LimitId
		return sel != nil && *sel == id
	}
	data := msg.Cmd.LoadControlLimitListData
	return selects(msg.FilterPartial) || selects(msg.FilterDelete) && (data == nil || len(data.LoadControlLimitData) == 0)
}

// writtenLimit is what a refused write carries for the log: its entry for
// limit id, else its first one.
func writtenLimit(k cs.Kind, msg *spineapi.Message, id model.LoadControlLimitIdType) cs.Limit {
	item, _, _, ok := limitItem(msg, id)
	if data := msg.Cmd.LoadControlLimitListData; !ok && data != nil && len(data.LoadControlLimitData) > 0 {
		item = data.LoadControlLimitData[0]
	}
	return pendingLimit(k, item, false, false, cs.Limit{})
}

// mergesValues reports whether the library merges a written value into the stored
// one. It does so in a partial write without a selector; the value of the entry a
// selector names is replaced as a whole (spine-go: model/update.go,
// copyToSelectedData).
func mergesValues(msg *spineapi.Message) bool {
	if msg.FilterPartial == nil {
		return msg.FilterDelete != nil
	}
	return msg.FilterPartial.LoadControlLimitListDataSelectors == nil &&
		msg.FilterPartial.DeviceConfigurationKeyValueListDataSelectors == nil
}

// mergeNumber is the scaled number a partial write leaves stored: an element
// it omits keeps the stored one, so a number without scale has the stored
// scale (EEBus SPINE Test Specification V1.1.0 §4.8.5, our reading in
// notes/transport-ids.md §7.1). The library merges the same way when it
// applies the write (spine-go v0.8.0:
// model/collection_operations.go:115-150).
func mergeNumber(written, stored *model.ScaledNumberType) *model.ScaledNumberType {
	if written == nil || stored == nil {
		return written
	}
	merged := *written
	if merged.Number == nil {
		merged.Number = stored.Number
	}
	if merged.Scale == nil {
		merged.Scale = stored.Scale
	}
	return &merged
}

// pendingLimit is the limit a pending write will leave stored: in a partial
// write only the elements present are overwritten (LPC TS §3.4.1.4,
// notes/lpc-lpp-facts.md §2), a full write replaces the list (spine-go:
// spine/function_data.go:59-63). A full write that leaves an active limit
// without value gets NaN, which cs NACKs as invalid — a design decision, such
// a write is outside the specification (notes/fork-diff-facts.md §3). stored
// is the limit stored now, as readLimit reads it.
func pendingLimit(k cs.Kind, item model.LoadControlLimitDataType, partial, deletesPeriod bool, stored cs.Limit) cs.Limit {
	var l cs.Limit

	switch {
	case item.IsLimitActive != nil:
		l.Active = *item.IsLimitActive
	case partial:
		l.Active = stored.Active
	}

	switch {
	case item.Value != nil:
		l.Value = magnitude(k, item.Value.GetValue())
	case partial:
		l.Value = stored.Value
	case l.Active:
		l.Value = math.NaN()
	}

	switch {
	case item.TimePeriod != nil && item.TimePeriod.EndTime != nil:
		l.Duration, l.HasDuration, _ = remaining(item.TimePeriod)
	case partial && !deletesPeriod:
		l.Duration, l.HasDuration = stored.Duration, stored.HasDuration
	}
	return l
}

// fallbackLimit is the limit from the upstream pending getter, used when
// the raw message did not arrive in time: absent fields are defaulted
// there, so an explicit duration 0 cannot be told from none.
func fallbackLimit(k cs.Kind, value float64, active bool, d time.Duration) cs.Limit {
	return cs.Limit{Value: magnitude(k, value), Active: active, Duration: d, HasDuration: d > 0}
}
