// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package hass

import (
	"fmt"
	"strings"

	hacatalog "sukramj.dev/go-ha-catalog"
	"sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"
	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// The Home Assistant discovery documents of plan §6 and
// notes/s7-s8-guard-spec.md §1: one retained device document for the
// bridge and, once a box SKI is known, one for the box, `via_device` the
// bridge. The constructs are go-keba2mqtt's internal/hass/hass.go; the
// citations name that file.

// Identity constants. Home Assistant has no migration path for any of
// these strings, so they are compile-time constants (go-keba2mqtt:
// hass.go:30-55).
const (
	// OriginName and OriginURL identify this bridge in the `origin` block.
	OriginName = "go-eebus2mqtt"
	OriginURL  = "https://github.com/SukramJ/go-eebus2mqtt"

	// IdentifierNamespace is the go-hamqtt context namespace. The device
	// identifiers carry none: the UID is the bare SKI, which is also the
	// address level of the device's topics (go-keba2mqtt: hass.go:38-43).
	IdentifierNamespace = "eebus"
	// uniqueIDPrefix starts every unique_id: "eebus_<ski>_<key>".
	uniqueIDPrefix = "eebus_"
	// bridgeSlug and boxSlug seed the entity ids ("sensor.eebus_lpc_state",
	// "binary_sensor.eebus_box_device_connected"), spec §1.
	bridgeSlug = "eebus"
	boxSlug    = "eebus_box"

	// DefaultBoxName names the box device while it announced no brand or
	// model (spec §1).
	DefaultBoxName = "EEBus control box"
)

// Units of spec §1.
const (
	unitW       = "W"
	unitSeconds = "s"
	unitPercent = "%"
	unitA       = "A"
	unitV       = "V"
	unitHz      = "Hz"
	unitWh      = "Wh"
)

// Device classes of spec §1, per platform (go-ha-catalog v0.6.1:
// gen_vocab.go).
var (
	classEnum         = hamodel.DeviceClass(hacatalog.SensorDeviceClassEnum)
	classPower        = hamodel.DeviceClass(hacatalog.SensorDeviceClassPower)
	classTimestamp    = hamodel.DeviceClass(hacatalog.SensorDeviceClassTimestamp)
	classDuration     = hamodel.DeviceClass(hacatalog.SensorDeviceClassDuration)
	classConnectivity = hamodel.DeviceClass(hacatalog.BinarySensorDeviceClassConnectivity)
	classProblem      = hamodel.DeviceClass(hacatalog.BinarySensorDeviceClassProblem)
	classNumberPower  = hamodel.DeviceClass(hacatalog.NumberDeviceClassPower)
	classCurrent      = hamodel.DeviceClass(hacatalog.SensorDeviceClassCurrent)
	classVoltage      = hamodel.DeviceClass(hacatalog.SensorDeviceClassVoltage)
	classFrequency    = hamodel.DeviceClass(hacatalog.SensorDeviceClassFrequency)
	classEnergy       = hamodel.DeviceClass(hacatalog.SensorDeviceClassEnergy)
)

const (
	platformSensor       = hacatalog.PlatformSensor
	platformBinarySensor = hacatalog.PlatformBinarySensor
	platformSwitch       = hacatalog.PlatformSwitch
	platformNumber       = hacatalog.PlatformNumber
	stateMeasurement     = hacatalog.StateClassMeasurement
	stateTotalIncreasing = hacatalog.StateClassTotalIncreasing
	stateTotal           = hacatalog.StateClassTotal
	categoryDiagnostic   = hacatalog.EntityCategoryDiagnostic
	categoryConfig       = hacatalog.EntityCategoryConfig
)

// TimestampValueTemplate reads a timestamp status object and renders the
// literal None — Home Assistant's clean "unknown" — for the empty string
// the coordinator publishes for "none" (spec §1: core
// homeassistant/components/mqtt/sensor.py:320-322 for None, :346-352 for
// the "Invalid state message" an empty string causes).
const TimestampValueTemplate = `{% if value_json is defined and value_json.val %}{{ value_json.val }}{% else %}None{% endif %}`

// BridgeInfo is what the bridge's device document states.
type BridgeInfo struct {
	SKI    string // own SKI, 40 hex
	Vendor string // DEVICE_VENDOR
	Brand  string // DEVICE_BRAND
	Model  string // DEVICE_MODEL
	Serial string // the SHIP id (spec §1)
	SW     string // build version
	// ConsumptionNominalMax / ProductionNominalMax are the bounds of the
	// two test-limit numbers; ProductionNominalMax > 0 also declares
	// lpp_curtailed_percent (coordinator/publish.go: evcc.Derive).
	ConsumptionNominalMax float64
	ProductionNominalMax  float64
	// GridServing adds the two entities of the served grid meter.
	GridServing bool
}

// BoxInfo is what is known about the box.
type BoxInfo struct {
	SKI    string
	Brand  string
	Model  string
	Serial string
	// Grid lists the grid keys the box offers, sorted and comma-joined, so
	// BoxInfo stays comparable and a changed offer rebuilds the document.
	Grid string
}

// Entity is a go-hamqtt entity plus the platform-specific keys that have
// no typed home on discovery.Component (go-keba2mqtt: hass.go:157-169).
type Entity struct {
	hamodel.Basic
	// PlatformFields carries payload_on/off and mode.
	PlatformFields any
}

// BuildDiscovery implements discovery.Builder.
func (e *Entity) BuildDiscovery(_ discovery.Context, comp *discovery.Component) error {
	if e.PlatformFields != nil {
		comp.Fields = e.PlatformFields
	}
	return nil
}

// RenderContext pins this bridge's identity strings (go-keba2mqtt:
// hass.go:172-209) and its availability threshold.
type RenderContext struct {
	discovery.StdContext
	SKI  string
	Slug string
}

var _ discovery.Context = RenderContext{}

// UniqueID implements discovery.Context: "eebus_<ski>_<key>".
func (c RenderContext) UniqueID(_ *hamodel.Device, e hamodel.Entity) string {
	return uniqueIDPrefix + c.SKI + "_" + e.Key()
}

// ObjectID implements discovery.Context: "<slug>_<key>".
func (c RenderContext) ObjectID(_ *hamodel.Device, e hamodel.Entity) string {
	return c.Slug + "_" + e.Key()
}

// Availability implements discovery.Context. StdContext renders the
// bridge level as `<name>/connected` available at 2
// (go-hamqtt v0.45.0: discovery/context.go:213-215, :284, :290-291); here 1 is
// enough, because `connected` is 1 whenever no box is linked — exactly
// when the failsafe state must be readable (owner decision D1;
// ConnectedBroker, context.go:392-415). Every other level is left as the
// library renders it, so an entity that names one is caught by
// CheckBundleAvailability instead of being dropped here (override
// pattern: go-unifi2mqtt internal/hass/hamqtt.go:327-345).
func (c RenderContext) Availability(dev *hamodel.Device, e hamodel.Entity) []discovery.AvailabilityEntry {
	out := c.StdContext.Availability(dev, e)
	bridge := c.Layout.Bridge()
	// The grid values follow the box: they keep the library's level 2
	// (notes/s9-guard-spec.md §1; S7 D1, "box entities follow the box").
	if strings.HasPrefix(e.Key(), EntityKey(GroupGrid, "")) {
		return out
	}
	for i := range out {
		if out[i].Topic == bridge {
			out[i] = discovery.ConnectedAvailability(bridge, discovery.ConnectedBroker)
		}
	}
	return out
}

func newRenderContext(root, lang, ski, slug string) RenderContext {
	return RenderContext{
		StdContext: discovery.StdContext{
			Layout:    NewLayout(root),
			Namespace: IdentifierNamespace,
			Lang:      lang,
			Enc:       discovery.StatusObjectEncoding,
		},
		SKI:  ski,
		Slug: slug,
	}
}

// PublishesAvailabilityTopic is the one availability topic this daemon
// writes, `<name>/connected`, for discovery.CheckBundleAvailability
// (go-keba2mqtt: hass.go:109-118; spec §1).
func PublishesAvailabilityTopic(root string) func(string) bool {
	connected := ConnectedTopic(root)
	return func(t string) bool { return t == connected }
}

// Origin is the `origin` block; sw is this bridge's build version.
func Origin(sw string) discovery.Origin {
	return discovery.Origin{Name: OriginName, SW: sw, URL: OriginURL}
}

// BridgeDevice is the bridge's Home Assistant device.
func BridgeDevice(info BridgeInfo) *hamodel.Device {
	return &hamodel.Device{
		Identity:     hamodel.Identity{IDs: []hamodel.Identifier{{Value: info.SKI}}},
		Name:         hamodel.L(strings.TrimSpace(info.Brand + " " + info.Model)),
		Manufacturer: info.Vendor,
		Model:        info.Model,
		SerialNumber: info.Serial,
		SWVersion:    info.SW,
	}
}

// BoxDevice is the box's Home Assistant device, behind the bridge
// (go-hamqtt v0.45.0: model/device.go:202-203).
func BoxDevice(bridge *hamodel.Device, box BoxInfo) *hamodel.Device {
	name := strings.TrimSpace(box.Brand + " " + box.Model)
	if name == "" {
		name = DefaultBoxName
	}
	via := bridge.Identity
	return &hamodel.Device{
		Identity:     hamodel.Identity{IDs: []hamodel.Identifier{{Value: box.SKI}}},
		Name:         hamodel.L(name),
		Manufacturer: box.Brand,
		Model:        box.Model,
		SerialNumber: box.Serial,
		Via:          &via,
	}
}

// BundleConfigTopic is where a device's document is retained:
// "<prefix>/device/<node id>/config" (go-keba2mqtt: hass.go:265-267).
func BundleConfigTopic(prefix string, dev *hamodel.Device) string {
	return publisher.BundleConfigTopic(prefix, discovery.NodeID(dev))
}

// RenderBridge renders the bridge's device document.
func RenderBridge(root, lang string, info BridgeInfo, origin discovery.Origin) (*discovery.Bundle, error) {
	return render(root, newRenderContext(root, lang, info.SKI, bridgeSlug), BridgeDevice(info), BridgeEntities(info), origin)
}

// RenderBox renders the box's device document.
func RenderBox(root, lang string, bridge BridgeInfo, box BoxInfo, origin discovery.Origin) (*discovery.Bundle, error) {
	var offered []string
	if box.Grid != "" {
		offered = strings.Split(box.Grid, ",")
	}
	return render(root, newRenderContext(root, lang, box.SKI, boxSlug), BoxDevice(BridgeDevice(bridge), box), BoxEntities(box.SKI, offered), origin)
}

// render is discovery.Render then discovery.CheckBundleAvailability
// (go-keba2mqtt: hass.go:251-261).
func render(root string, ctx RenderContext, dev *hamodel.Device, entities []hamodel.Entity, origin discovery.Origin) (*discovery.Bundle, error) {
	b, err := discovery.Render(ctx, dev, entities, origin)
	if err != nil {
		return nil, err
	}
	if err := discovery.CheckBundleAvailability(b, PublishesAvailabilityTopic(root)); err != nil {
		return nil, fmt.Errorf("hass: %w", err)
	}
	return b, nil
}

// --- entities ------------------------------------------------------------

var (
	boolSensorFields = discovery.BinarySensorFields{PayloadOn: discovery.PayloadTrue, PayloadOff: discovery.PayloadFalse}
	// for a value that is true while all is well, shown as a problem
	invertedSensorFields = discovery.BinarySensorFields{PayloadOn: discovery.PayloadFalse, PayloadOff: discovery.PayloadTrue}
	boolSwitchFields     = discovery.SwitchFields{PayloadOn: discovery.PayloadTrue, PayloadOff: discovery.PayloadFalse}
)

// States are the options of the two `state` enum sensors: the five states
// of plan §4, in the order internal/cs/cs.go:63-67 declares them.
func States() []string {
	return []string{
		string(cs.Init), string(cs.Limited), string(cs.UnlimitedControlled),
		string(cs.Failsafe), string(cs.UnlimitedAutonomous),
	}
}

// gridServeStates are the options of the grid meter's state sensor
// (internal/eebus/gridserve.go GridServeStates; a test compares them).
func gridServeStates() []string { return []string{"waiting", "live", "stale"} }

// EnumValueTemplate maps the wire token to the option Home Assistant
// lists and renders None (unknown) for anything else (go-keba2mqtt:
// hass.go:310-322).
func EnumValueTemplate(e *hamodel.Enum, lang string) string {
	var b strings.Builder
	b.WriteString(`{% set m = {`)
	for i, token := range e.Codes {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(discovery.JinjaQuote(token) + ": " + discovery.JinjaQuote(e.Label(token, lang)))
	}
	b.WriteString(`} %}{% if value_json is defined and value_json.val is string %}` +
		`{{ m.get(value_json.val, 'None') }}{% else %}None{% endif %}`)
	return b.String()
}

// EntityKey is the per-device entity key: "<group>_<key>" (spec §1).
func EntityKey(group []string, key string) string {
	return strings.Join(group, "_") + "_" + key
}

// spec is one row of spec §1's entity table.
type spec struct {
	group    []string
	key      string
	platform hacatalog.Platform
	class    hamodel.DeviceClass
	unit     hamodel.Unit
	state    hacatalog.StateClass
	category hacatalog.EntityCategory
	en, de   string
	template string
	options  []string
	writable bool
	max      float64 // number only
	inverted bool    // binary sensor only: "on" is false on the wire
}

func entityFor(ski string, s *spec) *Entity {
	sl := slot(ski, s.group, s.key)
	desc := hamodel.Description{
		Name:         localized(s.en, s.de),
		DeviceClass:  s.class,
		StateClass:   s.state,
		Unit:         s.unit,
		Category:     s.category,
		Availability: hamodel.BridgeOnly(),
	}
	if s.template != "" {
		desc.ValueTemplate = s.template
	}
	if s.options != nil {
		desc.Options = &hamodel.Enum{Codes: s.options}
		// The options are the wire tokens, so every language lists the same.
		desc.ValueTemplate = EnumValueTemplate(desc.Options, "")
	}
	e := &Entity{Basic: hamodel.Basic{EntityKey: EntityKey(s.group, s.key), EntityPlatform: s.platform}}
	read := hamodel.Binding{Role: hamodel.RoleState, Slot: sl, Mode: hamodel.Read}
	write := hamodel.Binding{Role: hamodel.RoleCommand, Slot: sl, Mode: hamodel.Write}
	e.Binds = []hamodel.Binding{read}
	if s.writable {
		e.Binds = append(e.Binds, write)
	}
	switch s.platform {
	case platformBinarySensor:
		e.PlatformFields = boolSensorFields
		if s.inverted {
			e.PlatformFields = invertedSensorFields
		}
	case platformSwitch:
		e.PlatformFields = boolSwitchFields
	case platformNumber:
		// go-keba2mqtt: hass.go:353-357 — bounds, box mode, no state class.
		desc.StateClass = ""
		desc.Min, desc.Max, desc.Step = new(0.0), new(s.max), new(1.0)
		e.PlatformFields = discovery.NumberFields{Mode: "box"}
	default:
		// A sensor needs no platform keys; no other platform is used.
	}
	e.Description = desc
	return e
}

// BridgeEntities are the bridge's entities of spec §1.
func BridgeEntities(info BridgeInfo) []hamodel.Entity {
	rows := []spec{
		{group: GroupCS, key: KeyPaired, platform: platformBinarySensor, category: categoryDiagnostic, en: "Paired", de: "Gekoppelt"},
		{group: GroupCS, key: KeyHeartbeatOK, platform: platformBinarySensor, class: classConnectivity, category: categoryDiagnostic, en: "Heartbeat OK", de: "Heartbeat OK"},
		{group: GroupCS, key: KeyHeartbeatLast, platform: platformSensor, class: classTimestamp, template: TimestampValueTemplate, en: "Last heartbeat", de: "Letzter Heartbeat"},
		{group: GroupCS, key: KeyFailsafeDurationMinimum, platform: platformSensor, class: classDuration, unit: unitSeconds, category: categoryDiagnostic, en: "Failsafe duration minimum", de: "Failsafe-Mindestdauer"},
		{group: GroupCS, key: KeyTestLimitActive, platform: platformBinarySensor, en: "Test limit active", de: "Testlimit aktiv"},
		{group: GroupCS, key: KeyTrace, platform: platformSwitch, category: categoryConfig, writable: true, en: "Trace", de: "Trace"},
		{group: GroupCS, key: KeyLimitLogOK, platform: platformBinarySensor, class: classProblem, category: categoryDiagnostic, inverted: true, en: "Limitation log", de: "Limitierungsprotokoll"},
		{group: GroupCS, key: KeyTestLimit, platform: platformNumber, class: classNumberPower, unit: unitW, category: categoryConfig, writable: true, max: info.ConsumptionNominalMax, en: "Test limit LPC", de: "Testlimit LPC"},
		{group: GroupCS, key: KeyTestLimitLPP, platform: platformNumber, class: classNumberPower, unit: unitW, category: categoryConfig, writable: true, max: info.ProductionNominalMax, en: "Test limit LPP", de: "Testlimit LPP"},
	}
	for _, uc := range []struct {
		group []string
		name  string
	}{{GroupLPC, "LPC"}, {GroupLPP, "LPP"}} {
		n := uc.name
		rows = append(rows,
			spec{group: uc.group, key: KeyState, platform: platformSensor, class: classEnum, options: States(), en: n + " state", de: n + "-Zustand"},
			spec{group: uc.group, key: KeyEffectiveLimit, platform: platformSensor, class: classPower, unit: unitW, state: stateMeasurement, en: n + " effective limit", de: n + " wirksames Limit"},
			spec{group: uc.group, key: KeyLimit, platform: platformSensor, class: classPower, unit: unitW, state: stateMeasurement, en: n + " limit", de: n + "-Limit"},
			spec{group: uc.group, key: KeyLimitActive, platform: platformBinarySensor, en: n + " limit active", de: n + "-Limit aktiv"},
			spec{group: uc.group, key: KeyLimitUntil, platform: platformSensor, class: classTimestamp, template: TimestampValueTemplate, en: n + " limit until", de: n + "-Limit bis"},
			spec{group: uc.group, key: KeyFailsafeLimit, platform: platformSensor, class: classPower, unit: unitW, category: categoryDiagnostic, en: n + " failsafe limit", de: n + "-Failsafe-Limit"},
			spec{group: uc.group, key: KeyNominalMax, platform: platformSensor, class: classPower, unit: unitW, category: categoryDiagnostic, en: n + " nominal max", de: n + "-Nennleistung max."},
			spec{group: uc.group, key: KeyLastVerdict, platform: platformSensor, category: categoryDiagnostic, en: "Last verdict " + n, de: "Letzte Antwort " + n},
		)
	}
	if info.ProductionNominalMax > 0 {
		rows = append(rows, spec{group: GroupLPP, key: KeyCurtailedPercent, platform: platformSensor, unit: unitPercent, state: stateMeasurement, en: "Curtailed percent", de: "Abregelung"})
	}
	if info.GridServing {
		rows = append(rows,
			spec{group: GroupGCP, key: KeyState, platform: platformSensor, class: classEnum, options: gridServeStates(), category: categoryDiagnostic, en: "Grid meter for the box", de: "Netzzähler für die Box"},
			spec{group: GroupGCP, key: KeyReader, platform: platformBinarySensor, category: categoryDiagnostic, en: "Box reads the grid meter", de: "Box liest den Netzzähler"},
		)
	}
	out := make([]hamodel.Entity, 0, len(rows))
	for i := range rows {
		out = append(out, entityFor(info.SKI, &rows[i]))
	}
	return out
}

// BoxEntities are the box's entities: `connected` (S7 spec §1) and one
// sensor per offered grid key (plan §6; notes/s9-guard-spec.md §6).
func BoxEntities(ski string, offered []string) []hamodel.Entity {
	out := []hamodel.Entity{
		entityFor(ski, &spec{group: GroupDevice, key: KeyConnected, platform: platformBinarySensor, class: classConnectivity, en: "Connected", de: "Verbunden"}),
	}
	for _, k := range offered {
		if s, ok := gridSpec(k); ok {
			out = append(out, entityFor(ski, &s))
		}
	}
	return out
}

// gridSpec is the entity of one raw grid key; an unknown key has none.
func gridSpec(key string) (spec, bool) {
	s := spec{group: GroupGrid, key: key, platform: platformSensor, state: stateMeasurement}
	phase := func(base, en, de string) bool {
		for _, p := range []struct{ suffix, name string }{
			{"_l1", "L1"},
			{"_l2", "L2"},
			{"_l3", "L3"},
			{"_l1_l2", "L1–L2"},
			{"_l2_l3", "L2–L3"},
			{"_l3_l1", "L3–L1"},
		} {
			if key == base+p.suffix {
				s.en, s.de = en+" "+p.name, de+" "+p.name
				return true
			}
		}
		return false
	}
	switch {
	case key == "power":
		s.class, s.unit, s.en, s.de = classPower, unitW, "Grid power", "Netzleistung"
	case key == "power_limitation_factor":
		// pct on the wire, 0…100 (MGCP TS V1.0.0 Table 14, our reading; D9)
		s.unit, s.en, s.de = unitPercent, "PV feed-in limitation factor", "PV-Einspeisebegrenzungsfaktor"
	case key == "frequency":
		s.class, s.unit, s.en, s.de = classFrequency, unitHz, "Grid frequency", "Netzfrequenz"
	case key == "energy_consumed":
		s.class, s.unit, s.state, s.en, s.de = classEnergy, unitWh, stateTotalIncreasing, "Grid energy consumed", "Netzbezug Energie"
	case key == "energy_feed_in":
		// Negative on the wire and published as sent ([MGCP-001]); it falls
		// as feed-in grows, which total_increasing would read as a meter
		// reset, so it is a plain total.
		s.class, s.unit, s.state, s.en, s.de = classEnergy, unitWh, stateTotal, "Grid energy fed in", "Netzeinspeisung Energie"
	case phase("current", "Grid current", "Netzstrom"):
		s.class, s.unit = classCurrent, unitA
	case phase("voltage", "Grid voltage", "Netzspannung"):
		s.class, s.unit = classVoltage, unitV
	default:
		return spec{}, false
	}
	return s, true
}

func localized(en, de string) hamodel.Localized {
	l := hamodel.Localized{Default: en}
	if de != "" {
		l.Lang = map[string]string{"de": de}
	}
	return l
}
