// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"sync"
	"time"

	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/util"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// A whole write replaces a stored list as it is. What it leaves out, an entry
// or the server's own element isLimitChangeable or isValueChangeable, is then
// gone: the box can't read it any more, and every later partial write is
// refused. The specification has the server provide all of it (LPC TS V1.0.0
// §3.1.3.3, §3.1.3.5, §3.2.1.3.1.1; LPP TS V1.0.0 the same), so the bridge puts
// it back.
//
// The entries come from the list as it was right before the write. It then
// equals what the machine has in force: answerLimit flushes the machine's own
// deactivations first, and stateMu is held from there until the write is stored
// and the list complete. An omitted limit so keeps its value and its end, is
// neither switched on nor off, and does not count as received.

// lists are the entries of the two writable lists when they were last complete;
// guarded by Controller.stateMu.
type lists struct {
	limits  []model.LoadControlLimitDataType
	configs []model.DeviceConfigurationKeyValueDataType
}

// completed is stored with every entry of known, all of them changeable, and
// whether that differs from stored. The box can't add entries, so one that is
// not known is dropped. An explicit false is not the box's to write (LPC TS
// §3.1.3.5) and counts as left out, as in a partial write.
func completed[T any, K comparable](stored, known []T, fields func(*T) (id *K, changeable **bool)) ([]T, bool) {
	out := make([]T, 0, len(known))
	changed := len(stored) != len(known)
	for _, entry := range known {
		id, _ := fields(&entry)
		found := false
		for i := range stored {
			if sid, _ := fields(&stored[i]); sid != nil && id != nil && *sid == *id {
				entry, found = stored[i], true
				break
			}
		}
		_, changeable := fields(&entry)
		if !found || *changeable == nil || !**changeable {
			*changeable = util.Ptr(true)
			changed = true
		}
		out = append(out, entry)
	}
	return out, changed
}

func limitFields(d *model.LoadControlLimitDataType) (id *model.LoadControlLimitIdType, changeable **bool) {
	return d.LimitId, &d.IsLimitChangeable
}

func configFields(d *model.DeviceConfigurationKeyValueDataType) (id *model.DeviceConfigurationKeyIdType, changeable **bool) {
	return d.KeyId, &d.IsValueChangeable
}

func (c *Controller) storedLimits() []model.LoadControlLimitDataType {
	f := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
	if d, ok := f.DataCopy(model.FunctionTypeLoadControlLimitListData).(*model.LoadControlLimitListDataType); ok && d != nil {
		return d.LoadControlLimitData
	}
	return nil
}

func (c *Controller) storedConfigs() []model.DeviceConfigurationKeyValueDataType {
	f := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceConfiguration, model.RoleTypeServer)
	if d, ok := f.DataCopy(model.FunctionTypeDeviceConfigurationKeyValueListData).(*model.DeviceConfigurationKeyValueListDataType); ok && d != nil {
		return d.DeviceConfigurationKeyValueData
	}
	return nil
}

// complete makes both lists complete and remembers them; caller holds stateMu.
// A list that changes is replaced by a new one, because the library hands the
// written one to its event handlers; subscribers get one more notify with the
// complete list.
func (c *Controller) complete() {
	limits, changed := completed(c.storedLimits(), c.known.limits, limitFields)
	if changed {
		c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer).
			SetData(model.FunctionTypeLoadControlLimitListData, &model.LoadControlLimitListDataType{LoadControlLimitData: limits})
	}
	c.known.limits = limits

	configs, changed := completed(c.storedConfigs(), c.known.configs, configFields)
	if changed {
		c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceConfiguration, model.RoleTypeServer).
			SetData(model.FunctionTypeDeviceConfigurationKeyValueListData, &model.DeviceConfigurationKeyValueListDataType{DeviceConfigurationKeyValueData: configs})
	}
	c.known.configs = configs
}

// storeWait bounds the wait for the library to store an approved write. The
// last approval stores it, and that is ours or the one a use case gives at once
// for a write that is not its own. Well inside the library's 10 s write timeout.
const storeWait = 2 * time.Second

// stores tells when the library has stored a write, by the written list, which
// it passes on in its event.
type stores struct {
	mu sync.Mutex
	m  map[any]chan struct{}
}

func (s *stores) expect(data any) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[any]chan struct{}{}
	}
	ch := make(chan struct{})
	s.m[data] = ch
	return ch
}

func (s *stores) forget(data any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, data)
}

func (s *stores) stored(data any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, ok := s.m[data]; ok {
		close(ch)
		delete(s.m, data)
	}
}

// approveStored approves msg and reports whether the library has stored it;
// caller holds stateMu. A write that is not stored in time is denied, so that it
// can't be stored later.
func (c *Controller) approveStored(f spineapi.FeatureLocalInterface, msg *spineapi.Message, data any, approve func()) bool {
	done := c.stores.expect(data)
	defer c.stores.forget(data)
	approve()
	wait := func() bool {
		t := time.NewTimer(storeWait)
		defer t.Stop()
		select {
		case <-done:
			return true
		case <-c.done:
		case <-t.C:
		}
		return false
	}
	if wait() {
		return true
	}
	f.ApproveOrDenyWrite(msg, *model.NewErrorType(model.ErrorNumberTypeCommandRejected, cs.ReasonNotStored))
	// it may have been stored just before the denial
	return wait()
}

// writeWatcher hears of every remote write the library has stored.
type writeWatcher struct{ c *Controller }

var _ spineapi.EventHandlerInterface = writeWatcher{}

func (w writeWatcher) HandleEvent(p spineapi.EventPayload) {
	c := w.c
	if p.EventType != spineapi.EventTypeDataChange || p.CmdClassifier == nil || *p.CmdClassifier != model.CmdClassifierTypeWrite ||
		p.LocalFeature == nil || p.LocalFeature.Entity() != c.entity ||
		p.Function != model.FunctionTypeLoadControlLimitListData && p.Function != model.FunctionTypeDeviceConfigurationKeyValueListData {
		return
	}
	c.stores.stored(p.Data)
	if !c.enter() {
		return
	}
	defer c.inflight.Done()
	// also for a write nobody waits for, as one of unknown keys only; the lock
	// is free when the row of the write is recorded
	c.stateMu.Lock()
	c.complete()
	configs, ok := p.Data.(*model.DeviceConfigurationKeyValueListDataType)
	if ok && configs != nil {
		c.failsafeWritten(configs)
		delete(c.untaken, p.Data)
	}
	c.stateMu.Unlock()
	if ok {
		c.flush()
		c.kick()
		c.notify()
	}
}
