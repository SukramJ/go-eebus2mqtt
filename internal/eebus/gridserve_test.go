// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/client"
	mamgcp "github.com/enbility/eebus-go/usecases/ma/mgcp"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
)

// The grid meter the bridge serves to the box (notes/s9b-guard-spec.md §8):
// the bridge's real Controller with serving on, the fake box as Monitoring
// Appliance on the pipe link. The input is Controller.FeedGridMeter in wire
// unit and sign (the coordinator's conversions are tested in package
// coordinator), the clock is the rig's, and Controller.StepGrid is called by
// the test, so no timer is involved. "Arrives" is the MA getter of the box
// returning the value, "invalid" is it returning ErrDataInvalid. Every
// number is test data we chose.

// totalPhases is the phase the library states for the total power
// (measured: the box's view of the served description).
const totalPhases model.ElectricalConnectionPhaseNameType = "abc"

const (
	serveTimeout  = 90 * time.Second
	serveInterval = 10 * time.Second
)

// serveOptions serves every phase.
func serveOptions() *eebus.GridServeOptions {
	return &eebus.GridServeOptions{
		Currents: [3]bool{true, true, true}, Voltages: [3]bool{true, true, true},
		Timeout: serveTimeout, UpdateInterval: serveInterval,
	}
}

// newServeRig is a rig that serves with serve to a box that reads it as
// Monitoring Appliance. The box's first read of the served entity waits for
// the library's handlers, which race under -race (skipLibraryRace).
func newServeRig(t *testing.T, serve *eebus.GridServeOptions, ro rigOptions) *rig {
	t.Helper()
	skipLibraryRace(t)
	ro.serve = serve
	ro.box.Reader = true
	r := newRig(t, ro)
	r.waitServed()
	return r
}

// waitServed waits until the box knows the descriptions of the served
// entity.
func (r *rig) waitServed() {
	r.t.Helper()
	eventually(r.t, 5*time.Second, "box knows the served descriptions", func() bool {
		items, err := r.box.ServedItems()
		return err == nil && len(items) > 0
	})
}

// step evaluates the served input at the rig's clock.
func (r *rig) step() { r.ctl.StepGrid(r.clock.Now()) }

// tick moves the clock by d and steps.
func (r *rig) tick(d time.Duration) {
	r.clock.Advance(d)
	r.step()
}

func (r *rig) feed(key string, v float64) { r.ctl.FeedGridMeter(key, v, true) }

// feedBasics feeds the three values every serving needs.
func (r *rig) feedBasics(power, consumed, feedIn float64) {
	r.feed(eebus.MeterPower, power)
	r.feed(eebus.MeterEnergyConsumed, consumed)
	r.feed(eebus.MeterEnergyFeedIn, feedIn)
}

// item is the served item of the scope and phase ("" none) at the box.
func (r *rig) item(scope model.ScopeTypeType, phase model.ElectricalConnectionPhaseNameType) (eebustest.ServedItem, bool) {
	items, err := r.box.ServedItems()
	if err != nil {
		return eebustest.ServedItem{}, false
	}
	for _, it := range items {
		if it.Scope == scope && it.Phase == phase {
			return it, true
		}
	}
	return eebustest.ServedItem{}, false
}

// waitValue waits until the item holds want with the value state state
// ("absent" for none).
func (r *rig) waitValue(what string, scope model.ScopeTypeType, phase model.ElectricalConnectionPhaseNameType, want float64, state string) {
	r.t.Helper()
	var it eebustest.ServedItem
	var ok bool
	deadline := time.Now().Add(5 * time.Second)
	for {
		it, ok = r.item(scope, phase)
		if v, has := it.Number(); ok && has && near(v, want) && it.State() == state {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s: item = %v (found %t), want %v with state %s", what, it, ok, want, state)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// reads is the box's MA getter result for the served entity.
func (r *rig) reads(get func(*mamgcp.MGCP, spineapi.EntityRemoteInterface) (float64, error)) (float64, error) {
	e := r.box.Served()
	if e == nil {
		return 0, errors.New("no served entity")
	}
	return get(r.box.Reader(), e)
}

func (r *rig) power() (float64, error) { return r.reads((*mamgcp.MGCP).Power) }

// waitErr waits until the getter fails with target.
func (r *rig) waitErr(what string, get func() (float64, error), target error) {
	r.t.Helper()
	var v float64
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, err = get(); errors.Is(err, target) {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s = %v, %v; want %v", what, v, err, target)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// quiet is the time a negative check waits for a message that must not
// come.
const quiet = 300 * time.Millisecond

// events counts what the box's MA raised for ev.
func (r *rig) events(ev eebusapi.EventType) int { return r.box.ReaderEvents(ev) }

func TestServeGrid_Descriptions(t *testing.T) {
	t.Parallel()
	type phase = model.ElectricalConnectionPhaseNameType
	type want struct {
		typ   model.MeasurementTypeType
		scope model.ScopeTypeType
		unit  model.UnitOfMeasurementType
		phase phase
	}
	full := []want{
		{model.MeasurementTypeTypePower, model.ScopeTypeTypeACPowerTotal, model.UnitOfMeasurementTypeW, totalPhases},
		{model.MeasurementTypeTypeEnergy, model.ScopeTypeTypeGridFeedIn, model.UnitOfMeasurementTypeWh, ""},
		{model.MeasurementTypeTypeEnergy, model.ScopeTypeTypeGridConsumption, model.UnitOfMeasurementTypeWh, ""},
		{model.MeasurementTypeTypeCurrent, model.ScopeTypeTypeACCurrent, model.UnitOfMeasurementTypeA, "a"},
		{model.MeasurementTypeTypeCurrent, model.ScopeTypeTypeACCurrent, model.UnitOfMeasurementTypeA, "b"},
		{model.MeasurementTypeTypeCurrent, model.ScopeTypeTypeACCurrent, model.UnitOfMeasurementTypeA, "c"},
		{model.MeasurementTypeTypeVoltage, model.ScopeTypeTypeACVoltage, model.UnitOfMeasurementTypeV, "a"},
		{model.MeasurementTypeTypeVoltage, model.ScopeTypeTypeACVoltage, model.UnitOfMeasurementTypeV, "b"},
		{model.MeasurementTypeTypeVoltage, model.ScopeTypeTypeACVoltage, model.UnitOfMeasurementTypeV, "c"},
	}
	oneEach := slices.DeleteFunc(slices.Clone(full), func(w want) bool {
		return (w.scope == model.ScopeTypeTypeACCurrent && w.phase != "a") ||
			(w.scope == model.ScopeTypeTypeACVoltage && w.phase != "b")
	})
	noPhases := slices.DeleteFunc(slices.Clone(full), func(w want) bool {
		return w.scope == model.ScopeTypeTypeACCurrent || w.scope == model.ScopeTypeTypeACVoltage
	})

	for _, tc := range []struct {
		name  string
		serve *eebus.GridServeOptions
		want  []want
	}{
		{"every phase", serveOptions(), full},
		{"one current and one voltage", &eebus.GridServeOptions{
			Currents: [3]bool{true, false, false}, Voltages: [3]bool{false, true, false},
			Timeout: serveTimeout, UpdateInterval: serveInterval,
		}, oneEach},
		{"power and energies only", &eebus.GridServeOptions{Timeout: serveTimeout, UpdateInterval: serveInterval}, noPhases},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newServeRig(t, tc.serve, rigOptions{})
			items, err := r.box.ServedItems()
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				it, ok := r.item(w.scope, w.phase)
				switch {
				case !ok:
					t.Errorf("no description for %s phase %q", w.scope, w.phase)
				case it.Type != w.typ || it.Unit == nil || *it.Unit != w.unit:
					t.Errorf("%s phase %q: type %s unit %v, want %s %s", w.scope, w.phase, it.Type, it.Unit, w.typ, w.unit)
				case it.Direction == nil || *it.Direction != model.EnergyDirectionTypeConsume:
					t.Errorf("%s phase %q: positive direction %v, want consume", w.scope, w.phase, it.Direction)
				}
			}
			if len(items) != len(tc.want) {
				t.Errorf("%d descriptions, want exactly %d: %v", len(items), len(tc.want), items)
			}
		})
	}
}

func TestServeGrid_NeverReceived(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, serveOptions(), rigOptions{})
	r.feed(eebus.MeterPower, 4200)
	r.step()
	r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")

	for _, scope := range []model.ScopeTypeType{model.ScopeTypeTypeGridFeedIn, model.ScopeTypeTypeGridConsumption} {
		it, ok := r.item(scope, "")
		if !ok {
			t.Fatalf("no description for %s", scope)
		}
		if it.Data != nil {
			t.Errorf("%s has a data entry %v, want none: nothing is sent as 0", scope, it)
		}
	}
	for what, get := range map[string]func(*mamgcp.MGCP, spineapi.EntityRemoteInterface) (float64, error){
		"EnergyFeedIn": (*mamgcp.MGCP).EnergyFeedIn, "EnergyConsumed": (*mamgcp.MGCP).EnergyConsumed,
	} {
		if v, err := r.reads(get); !errors.Is(err, eebusapi.ErrDataNotAvailable) {
			t.Errorf("%s = %v, %v; want ErrDataNotAvailable", what, v, err)
		}
	}
	if got := r.ctl.GridServe().State; got != eebus.GridServeLive {
		t.Errorf("state = %s, want live: the fed power is live", got)
	}
}

func TestServeGrid_Off(t *testing.T) {
	t.Parallel()
	skipLibraryRace(t)
	r := newRig(t, rigOptions{box: eebustest.Options{Reader: true}})
	if r.svc.GridEntity() != nil {
		t.Error("serving off: the service has a grid connection point entity")
	}
	entities := r.svc.LocalDevice().Entities()
	types := make([]model.EntityTypeType, 0, len(entities))
	for _, e := range entities {
		types = append(types, e.EntityType())
	}
	if want := []model.EntityTypeType{model.EntityTypeTypeDeviceInformation, model.EntityTypeTypeCEM}; !slices.Equal(types, want) {
		t.Errorf("entities = %v, want %v", types, want)
	}
	if st := r.ctl.GridServe(); st.State != eebus.GridServeOff || st.Reader {
		t.Errorf("GridServe() = %+v, want off", st)
	}
	r.ctl.FeedGridMeter(eebus.MeterPower, 4200, true) // ignored without serving
	r.ctl.StepGrid(r.clock.Now())

	// What the box learned of the bridge: no grid connection point anywhere,
	// no entity of that type, no use case in that actor.
	eventually(t, 5*time.Second, "box knows the bridge's use cases", func() bool {
		dev := r.box.Device().RemoteDeviceForSki(r.svc.SKI())
		return dev != nil && len(dev.UseCases()) > 0
	})
	r.settle()
	dev := r.box.Device().RemoteDeviceForSki(r.svc.SKI())
	for _, uc := range dev.UseCases() {
		if uc.Actor != nil && *uc.Actor == model.UseCaseActorTypeGridConnectionPoint {
			t.Errorf("serving off: the bridge announces %v", *uc.Actor)
		}
	}
	if r.box.Served() != nil {
		t.Error("serving off: the box sees a grid connection point entity")
	}
}

// featureList is the sorted "type/role" list of a local entity.
func featureList(e spineapi.EntityLocalInterface) []string {
	features := e.Features()
	out := make([]string, 0, len(features))
	for _, f := range features {
		out = append(out, string(f.Type())+"/"+string(f.Role()))
	}
	slices.Sort(out)
	return out
}

// TestServeGrid_EntityLayout: measured first, then asserted per E1 (an own
// entity, the CEM as S5 proved it).
func TestServeGrid_EntityLayout(t *testing.T) {
	t.Parallel()
	skipLibraryRace(t)
	plain := newRig(t, rigOptions{noLink: true})
	r := newRig(t, rigOptions{serve: serveOptions()})

	cem, gcp := r.svc.Entity(), r.svc.GridEntity()
	if gcp == nil {
		t.Fatal("no grid connection point entity")
	}
	t.Logf("measured: CEM address %v type %s, features %v", cem.Address().Entity, cem.EntityType(), featureList(cem))
	t.Logf("measured: GCP address %v type %s, features %v", gcp.Address().Entity, gcp.EntityType(), featureList(gcp))
	t.Logf("measured: CEM without serving, features %v", featureList(plain.svc.Entity()))

	if gcp.EntityType() != model.EntityTypeTypeGridConnectionPointOfPremises {
		t.Errorf("GCP entity type = %s", gcp.EntityType())
	}
	if slices.Equal(gcp.Address().Entity, cem.Address().Entity) {
		t.Errorf("GCP and CEM share the address %v", cem.Address().Entity)
	}
	if got, want := featureList(cem), featureList(plain.svc.Entity()); !slices.Equal(got, want) {
		t.Errorf("CEM features changed by serving:\n got  %v\n want %v", got, want)
	}
	// the measurement server is the GCP's alone: the limit descriptions
	// of LPC and LPP look at the entity's one acPowerTotal description
	// (notes/s9b-guard-spec.md §2 rule 7)
	for _, f := range []string{"Measurement/server", "ElectricalConnection/server", "DeviceConfiguration/server"} {
		if !slices.Contains(featureList(gcp), f) {
			t.Errorf("GCP entity lacks %s: %v", f, featureList(gcp))
		}
	}
	if slices.Contains(featureList(cem), "Measurement/server") {
		t.Errorf("CEM carries a Measurement server: %v", featureList(cem))
	}

	// the limit descriptions and the nominal max, as the box reads them
	ids := func(p *rig) []uint {
		remote := p.box.Remote()
		lc, err := client.NewLoadControl(p.box.GuardEntity(0), remote)
		if err != nil {
			t.Fatal(err)
		}
		descs, err := lc.GetLimitDescriptionsForFilter(model.LoadControlLimitDescriptionDataType{})
		if err != nil {
			t.Fatal(err)
		}
		var out []uint
		for _, d := range descs {
			if d.MeasurementId != nil {
				out = append(out, uint(*d.MeasurementId))
			}
		}
		ec, err := client.NewElectricalConnection(p.box.GuardEntity(0), remote)
		if err != nil {
			t.Fatal(err)
		}
		chars, err := ec.GetCharacteristicsForFilter(model.ElectricalConnectionCharacteristicDataType{})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range chars {
			if c.ElectricalConnectionId != nil && c.ParameterId != nil {
				out = append(out, uint(*c.ElectricalConnectionId), uint(*c.ParameterId))
			}
		}
		return out
	}
	base := newRig(t, rigOptions{})
	got, want := ids(r), ids(base)
	t.Logf("measured: limit measurementIds, then nominal max connection and parameter ids: serving %v, plain %v", got, want)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("limit and nominal max ids with serving = %v, without %v", got, want)
	}
}

func TestServeGrid_Stale(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, serveOptions(), rigOptions{})
	r.feedBasics(4200, 12500, -3250)
	r.step()
	r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
	r.waitValue("consumed", model.ScopeTypeTypeGridConsumption, "", 12500, "normal")
	r.waitEvents(mamgcp.DataUpdatePower, 1)
	if got := r.ctl.GridServe().State; got != eebus.GridServeLive {
		t.Errorf("state = %s, want live", got)
	}

	r.tick(serveTimeout)
	r.waitValue("power stale", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "error")
	r.waitValue("consumed stale", model.ScopeTypeTypeGridConsumption, "", 12500, "error")
	r.waitValue("feed-in stale", model.ScopeTypeTypeGridFeedIn, "", -3250, "error")
	r.waitErr("Power", r.power, eebusapi.ErrDataInvalid)
	if got := r.ctl.GridServe().State; got != eebus.GridServeStale {
		t.Errorf("state = %s, want stale", got)
	}

	// restated once: later ticks send nothing more
	r.waitEvents(mamgcp.DataUpdatePower, 2)
	n := r.events(mamgcp.DataUpdatePower)
	r.tick(serveInterval)
	r.tick(serveInterval)
	time.Sleep(quiet)
	if got := r.events(mamgcp.DataUpdatePower); got != n {
		t.Errorf("power notifies after the stale one: %d, want %d", got, n)
	}
}

// waitEvents waits until the box's MA raised ev at least n times.
func (r *rig) waitEvents(ev eebusapi.EventType, n int) {
	r.t.Helper()
	eventually(r.t, 5*time.Second, string(ev), func() bool { return r.events(ev) >= n })
}

// TestServeGrid_RecoversWithNormal: the library's merge keeps a stored
// error state when the next update carries none (measured on the box's
// own server, the S9 direction), so the bridge sends "normal" explicitly:
// after a sample the value arrives again.
func TestServeGrid_RecoversWithNormal(t *testing.T) {
	t.Parallel()
	t.Run("measure", func(t *testing.T) {
		t.Parallel()
		r := newGridRig(t, mgcpSide.opts, rigOptions{}, func(b *eebustest.Box) {
			b.SetGrid(eebustest.GridPower, 4300, t0, stError)
			b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
		})
		snap := func() eebus.Grid { return r.ctl.Grid() }
		r.waitGrid(snap, "power invalid", func(g eebus.Grid) bool { v, ok := g["power"]; return ok && !v.Valid })
		r.settle()
		r.box.SetGrid(eebustest.GridPower, 4400, t0, nil)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && snap()["power"].Valid {
			time.Sleep(10 * time.Millisecond)
		}
		v := snap()["power"]
		t.Logf("measured: after an update with value 4400 and no valueState on a stored error, the reader's power = %+v", v)
		if v.Valid {
			t.Errorf("the library no longer keeps a stored error state on a merge: the explicit normal of the bridge is not needed")
		}
	})
	t.Run("serve", func(t *testing.T) {
		t.Parallel()
		r := newServeRig(t, serveOptions(), rigOptions{})
		r.feedBasics(4200, 12500, -3250)
		r.step()
		r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
		r.tick(serveTimeout)
		r.waitErr("Power", r.power, eebusapi.ErrDataInvalid)

		r.feed(eebus.MeterPower, 4400)
		r.step()
		r.waitValue("power after the sample", model.ScopeTypeTypeACPowerTotal, totalPhases, 4400, "normal")
		if v, err := r.power(); err != nil || !near(v, 4400) {
			t.Errorf("Power = %v, %v; want 4400", v, err)
		}
		if got := r.ctl.GridServe().State; got != eebus.GridServeLive {
			t.Errorf("state = %s, want live", got)
		}
	})
}

func TestServeGrid_LivenessIsInputWide(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, serveOptions(), rigOptions{})
	r.feedBasics(4200, 12500, -3250)
	r.step()
	r.waitValue("consumed", model.ScopeTypeTypeGridConsumption, "", 12500, "normal")
	for i := 1; i <= 6; i++ { // 180 s, twice the timeout; only the power is delivered
		r.clock.Advance(30 * time.Second)
		r.feed(eebus.MeterPower, 4200+float64(i))
		r.step()
	}
	r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4206, "normal")
	r.waitValue("consumed", model.ScopeTypeTypeGridConsumption, "", 12500, "normal")
	r.waitValue("feed-in", model.ScopeTypeTypeGridFeedIn, "", -3250, "normal")
	if got := r.ctl.GridServe().State; got != eebus.GridServeLive {
		t.Errorf("state = %s, want live", got)
	}
}

func TestServeGrid_NoNilDereference(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, &eebus.GridServeOptions{Timeout: serveTimeout, UpdateInterval: serveInterval}, rigOptions{})
	// groups that were not configured: the setters would dereference nil
	for _, k := range []string{
		eebus.MeterCurrentL1, eebus.MeterCurrentL2, eebus.MeterCurrentL3,
		eebus.MeterVoltageL1, eebus.MeterVoltageL2, eebus.MeterVoltageL3, "no_such_key",
	} {
		r.feed(k, 6.1)
	}
	r.feedBasics(4200, 12500, -3250)
	r.step()
	r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
	r.waitValue("consumed", model.ScopeTypeTypeGridConsumption, "", 12500, "normal")
	if _, ok := r.item(model.ScopeTypeTypeACCurrent, "a"); ok {
		t.Error("a current was announced without a configured phase")
	}
}

func TestServeGrid_NoSelfRead(t *testing.T) {
	t.Parallel()
	t.Run("box without a grid connection point", func(t *testing.T) {
		t.Parallel()
		r := newServeRig(t, serveOptions(), rigOptions{})
		r.feedBasics(4200, 12500, -3250)
		r.step()
		r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
		r.settle()
		if g := r.ctl.Grid(); len(g) != 0 {
			t.Errorf("Grid() = %+v, want empty: the bridge read what it serves", g)
		}
	})
	t.Run("box with one", func(t *testing.T) {
		t.Parallel()
		skipLibraryRace(t)
		r := newGridRig(t, eebustest.Options{Reader: true, Grid: &eebustest.GridOptions{}},
			rigOptions{serve: serveOptions()}, func(b *eebustest.Box) {
				b.SetGrid(eebustest.GridPower, 7777, t0, nil)
				b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
			})
		r.waitServed()
		r.feedBasics(4200, 12500, -3250)
		r.step()
		r.waitValue("power at the box", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
		g := r.waitGrid(func() eebus.Grid { return r.ctl.Grid() }, "the box's own power", validAt("power", 7777))
		if v := g["power"]; !near(v.Value, 7777) {
			t.Errorf("Grid()[power] = %+v, want the box's 7777", v)
		}
		if v, ok := g["energy_consumed"]; ok && v.Valid {
			t.Errorf("Grid()[energy_consumed] = %+v: the box offers no value, ours was read", v)
		}
	})
}

func TestServeGrid_Reconnect(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, serveOptions(), rigOptions{})
	r.feedBasics(4200, 12500, -3250)
	r.step()
	r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
	r.settle()

	r.link.Unlink()
	eventually(t, 5*time.Second, "box disconnected", func() bool { return !r.ctl.Box().Connected })
	r.clock.Advance(serveInterval)
	r.feed(eebus.MeterPower, 5000)
	r.step()

	r.linkBox()
	r.waitServed()
	r.waitValue("power after the relink", model.ScopeTypeTypeACPowerTotal, totalPhases, 5000, "normal")
}

func TestServeGrid_Coalesced(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, serveOptions(), rigOptions{})
	r.feedBasics(100, 12500, -3250)
	r.step()
	r.waitEvents(mamgcp.DataUpdatePower, 1)
	r.waitValue("first", model.ScopeTypeTypeACPowerTotal, totalPhases, 100, "normal")

	for i := 1; i <= 10; i++ { // all inside one interval
		r.clock.Advance(500 * time.Millisecond)
		r.feed(eebus.MeterPower, 100+float64(i))
		r.step()
	}
	time.Sleep(quiet)
	if got := r.events(mamgcp.DataUpdatePower); got != 1 {
		t.Errorf("power notifies after ten samples inside one interval = %d, want still 1", got)
	}
	if v, err := r.power(); err != nil || !near(v, 100) {
		t.Errorf("Power = %v, %v; want the first value 100 until the interval ends", v, err)
	}

	r.tick(serveInterval)
	r.waitEvents(mamgcp.DataUpdatePower, 2)
	r.waitValue("last", model.ScopeTypeTypeACPowerTotal, totalPhases, 110, "normal")
	time.Sleep(quiet)
	if got := r.events(mamgcp.DataUpdatePower); got != 2 {
		t.Errorf("power notifies after the interval = %d, want exactly 2", got)
	}
	r.tick(serveInterval) // nothing new: nothing sent
	time.Sleep(quiet)
	if got := r.events(mamgcp.DataUpdatePower); got != 2 {
		t.Errorf("power notifies without a new sample = %d, want 2", got)
	}
}

func TestServeGrid_CSUnchanged(t *testing.T) {
	t.Parallel()
	r := newServeRig(t, serveOptions(), rigOptions{})
	d := time.Minute
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, &d))
	r.waitState(cs.LPC, cs.Limited)
	if res := r.box.WriteFailsafeLimit(cs.LPC, 3500); res.TimedOut || res.ErrorNumber != 0 {
		t.Fatalf("failsafe write: %s", res)
	}
	eventually(t, 5*time.Second, "failsafe stored", func() bool {
		f := r.ctl.Status(cs.LPC).Failsafe
		return f != nil && near(*f, 3500)
	})
	r.settle() // the write raises further events for a moment
	if l, err := r.box.ReadLimit(cs.LPC); err != nil || !l.Active || !near(l.Value, 6000) {
		t.Fatalf("box reads limit %+v, %v; want the active 6000 W", l, err)
	}
	verdicts, beat := r.verdictCount(), r.ctl.Status(cs.LPC).Heartbeat

	// The stored limit's minute is over after the stale timeout; only the
	// grid path is stepped, so nothing states the limit as deactivated
	// (flush follows the state machine's tick, not the grid's).
	r.feedBasics(4200, 12500, -3250)
	r.step()
	r.waitValue("power", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "normal")
	r.tick(serveTimeout)
	r.waitValue("power stale", model.ScopeTypeTypeACPowerTotal, totalPhases, 4200, "error")
	r.settle()

	if l, err := r.box.ReadLimit(cs.LPC); err != nil || !l.Active || !near(l.Value, 6000) {
		t.Errorf("box reads limit %+v, %v after the stale transition; want the active 6000 W still", l, err)
	}
	st := r.ctl.Status(cs.LPC)
	if st.Failsafe == nil || !near(*st.Failsafe, 3500) || !st.Heartbeat.Equal(beat) {
		t.Errorf("failsafe %v or heartbeat %v changed by the grid path", st.Failsafe, st.Heartbeat)
	}
	if r.verdictCount() != verdicts {
		t.Errorf("verdicts %d -> %d: the grid path answered a write", verdicts, r.verdictCount())
	}
}

func TestServeGrid_ReaderFlag(t *testing.T) {
	t.Parallel()
	skipLibraryRace(t)
	t.Run("box with the MA", func(t *testing.T) {
		t.Parallel()
		// The observer is registered before the box is linked, and the box
		// announces the MA when it is linked already, so the announcement is
		// the only change the bridge hears of.
		r := newRig(t, rigOptions{serve: serveOptions(), noLink: true})
		var seen atomic.Bool
		r.ctl.OnChange(func() {
			if r.ctl.GridServe().Reader {
				seen.Store(true)
			}
		})
		r.box = eebustest.New(t, eebustest.Options{})
		r.linkBox()
		r.settle()
		if r.ctl.GridServe().Reader || seen.Load() {
			t.Fatal("reader flag set before the box announced the MA")
		}
		r.box.StartReader()
		eventually(t, 5*time.Second, "reader announced", func() bool { return r.ctl.GridServe().Reader })
		// a change is signalled after the announcement: the coordinator
		// publishes gcp/reader from it
		eventually(t, 5*time.Second, "change signalled with the flag set", seen.Load)
		r.link.Unlink()
		eventually(t, 5*time.Second, "reader gone after the unlink", func() bool { return !r.ctl.GridServe().Reader })
	})
	t.Run("box without", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, rigOptions{serve: serveOptions()})
		eventually(t, 5*time.Second, "box known", func() bool { return r.ctl.Box().SKI == r.box.SKI() })
		r.settle()
		if st := r.ctl.GridServe(); st.Reader {
			t.Errorf("GridServe() = %+v, want no reader", st)
		}
	})
}

// TestServeGrid_Concurrent runs the input, the step and the status read in
// parallel on a service without a link, for the race detector.
func TestServeGrid_Concurrent(t *testing.T) {
	t.Parallel()
	r := newRig(t, rigOptions{noLink: true, serve: serveOptions()})
	keys := []string{
		eebus.MeterPower, eebus.MeterEnergyConsumed, eebus.MeterEnergyFeedIn,
		eebus.MeterCurrentL1, eebus.MeterVoltageL3, "no_such_key",
	}
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() {
			for n := range 200 {
				r.ctl.FeedGridMeter(keys[(n+i)%len(keys)], float64(n), n%7 != 0)
			}
		})
	}
	wg.Go(func() {
		for range 200 {
			r.clock.Advance(time.Second)
			r.step()
		}
	})
	wg.Go(func() {
		for range 200 {
			_ = r.ctl.GridServe()
		}
	})
	wg.Wait()
	if st := r.ctl.GridServe().State; st == eebus.GridServeOff {
		t.Error("state off while serving")
	}
}

// TestServeGrid_States: the state follows the input without a box: waiting
// until a live value, live, stale after the timeout and live again; a
// retained value sets the value and does not make the input live (E8), and
// every transition is signalled at once, not at the update interval. No
// link, so it runs under the race detector.
func TestServeGrid_States(t *testing.T) {
	t.Parallel()
	r := newRig(t, rigOptions{noLink: true, serve: serveOptions()})
	state := func() eebus.GridServeState { return r.ctl.GridServe().State }
	signalled := func(what string, f func()) {
		t.Helper()
		before := r.changes.Load()
		f()
		eventually(t, 5*time.Second, what+" signalled", func() bool { return r.changes.Load() > before })
	}
	if got := state(); got != eebus.GridServeWaiting {
		t.Fatalf("state at the start = %s, want waiting", got)
	}

	// a retained value: known, not live
	r.ctl.FeedGridMeter(eebus.MeterPower, 4200, false)
	r.step()
	if got := state(); got != eebus.GridServeWaiting {
		t.Errorf("state with a retained value only = %s, want waiting", got)
	}
	// the timeout counts from the start; a value is known, so it is stale
	signalled("stale", func() { r.tick(serveTimeout) })
	if got := state(); got != eebus.GridServeStale {
		t.Errorf("state after the timeout = %s, want stale", got)
	}

	signalled("live", func() {
		r.ctl.FeedGridMeter(eebus.MeterPower, 4300, true)
		r.step()
	})
	if got := state(); got != eebus.GridServeLive {
		t.Errorf("state after a live value = %s, want live", got)
	}
	// a transition does not wait for the update interval
	signalled("stale again", func() { r.tick(serveTimeout) })
	if got := state(); got != eebus.GridServeStale {
		t.Errorf("state after the timeout = %s, want stale", got)
	}
}
