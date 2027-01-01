// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/go-bridgeui"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// The dashboard's groups and its one table.
const (
	groupLPC   = "lpc"
	groupLPP   = "lpp"
	groupCS    = "cs"
	tableBoxes = "boxes"
)

// Entry keys are the group and the key of the published topic, as the Home
// Assistant entity keys; the writable items read their value from the entry of
// the same key.
var (
	itemTestLimit    = groupCS + "_" + hass.CmdTestLimit
	itemTestLimitLPP = groupCS + "_" + hass.CmdTestLimitLPP
)

// adapter presents the controller and the trust manager as go-bridgeui's
// Backend: one device, the bridge.
type adapter struct {
	d        *Deps
	notifier bridgeui.Notifier
	started  time.Time
}

func newAdapter(d *Deps) *adapter {
	a := &adapter{d: d, started: d.Now()}
	d.Source.OnChange(a.notifier.Notify)
	d.Trust.OnChange(a.notifier.Notify)
	if d.LimitLog != nil {
		d.LimitLog.OnHealth(a.notifier.Notify)
	}
	if d.Broker != nil {
		d.Broker.OnBrokerChange(a.notifier.Notify)
	}
	return a
}

func key(group, k string) string { return group + "_" + k }

// Snapshot mirrors the status topics of coordinator/publish.go: the eight
// items per use case (plus curtailed_percent for LPP) and the cs items.
func (a *adapter) Snapshot() bridgeui.Snapshot {
	now := a.d.Now()
	src := a.d.Source
	lpc, lpp, box := src.Status(cs.LPC), src.Status(cs.LPP), src.Box()
	dev := bridgeui.Device{
		ID:        src.SKI(),
		Title:     "go-eebus2mqtt",
		Subtitle:  "SKI " + groupSKI(src.SKI()),
		UpdatedAt: now,
		Entries:   []bridgeui.Entry{},
	}
	add := func(group, k, unit string, v any, tone string) {
		dev.Entries = append(dev.Entries, bridgeui.Entry{Group: group, Key: key(group, k), Name: "entry." + key(group, k), Unit: unit, Value: v, Tone: tone})
	}
	for _, st := range []*cs.Status{&lpc, &lpp} {
		group, nominal := groupLPC, a.d.Cfg.ContractualConsumptionNominalMax
		if st.Kind == cs.LPP {
			group, nominal = groupLPP, a.d.Cfg.ProductionNominalMax
		}
		effective := 0.0
		if st.Effective.Active {
			effective = st.Effective.Value
		}
		dev.Entries = append(dev.Entries, bridgeui.Entry{
			Group: group, Key: key(group, hass.KeyState), Name: "entry." + key(group, hass.KeyState),
			Value: string(st.State), Text: stateText(st.State), Tone: stateTone(st.State),
		})
		add(group, hass.KeyEffectiveLimit, "W", effective, "")
		add(group, hass.KeyLimit, "W", st.Stored.Value, "")
		add(group, hass.KeyLimitActive, "", st.Stored.Active, "")
		add(group, hass.KeyLimitUntil, "", timestamp(st.Until), "")
		if st.Failsafe != nil {
			add(group, hass.KeyFailsafeLimit, "W", *st.Failsafe, "")
		}
		add(group, hass.KeyNominalMax, "W", nominal, "")
		if v := st.LastVerdict; v != nil {
			verdict, tone := "ack", "ok"
			if !v.Accept {
				verdict, tone = "nack: "+v.Reason, "warn"
			}
			add(group, hass.KeyLastVerdict, "", verdict, tone)
		}
		if st.Kind == cs.LPP {
			if p, ok := evcc.Derive(lpc.Effective, lpp.Effective, a.d.Cfg.ProductionNominalMax)[evcc.KeyCurtailedPercent]; ok {
				add(group, hass.KeyCurtailedPercent, "%", p, "")
			}
		}
	}
	hb := lpc.Heartbeat
	hbOK := !hb.IsZero() && now.Sub(hb) < cs.HeartbeatTimeout
	add(groupCS, hass.KeyPaired, "", a.d.Trust.Paired(), boolTone(a.d.Trust.Paired()))
	add(groupCS, hass.KeyConnected, "", box.Connected, boolTone(box.Connected))
	add(groupCS, hass.KeyHeartbeatOK, "", hbOK, boolTone(hbOK))
	add(groupCS, hass.KeyHeartbeatLast, "", timestamp(hb), "")
	add(groupCS, hass.KeyFailsafeDurationMinimum, "s", lpc.Duration.Seconds(), "")
	add(groupCS, hass.KeyTestLimitActive, "", lpc.TestLimit != nil || lpp.TestLimit != nil, "")
	add(groupCS, hass.KeyTestLimit, "W", testLimit(lpc), "")
	add(groupCS, hass.KeyTestLimitLPP, "W", testLimit(lpp), "")
	if a.d.LimitLog != nil {
		ok := a.d.LimitLog.Health().OK
		add(groupCS, hass.KeyLimitLogOK, "", ok, boolTone(ok))
	}
	dev.Tables = []bridgeui.Table{a.boxes(box.Connected, box.SKI)}
	return bridgeui.Snapshot{Devices: []bridgeui.Device{dev}}
}

// boxes is the table of trusted boxes; more than one is allowed, the
// pairing page warns.
func (a *adapter) boxes(connected bool, connectedSKI string) bridgeui.Table {
	t := bridgeui.Table{
		ID: tableBoxes, Title: "table.boxes",
		Columns: []bridgeui.Column{
			{Label: "col.ski"},
			{Label: "col.source", Format: bridgeui.FormatI18n},
			{Label: "col.ship_id"},
			{Label: "col.ipv4"},
			{Label: "col.connected"},
		},
		Rows: []bridgeui.Row{},
	}
	for _, b := range a.d.Trust.Trusted() {
		up := connected && strings.EqualFold(b.SKI, connectedSKI)
		row := bridgeui.Row{Cells: []any{b.SKI, "source." + b.Source, nonEmpty(b.ShipID), nonEmpty(b.IPv4), up}}
		if up {
			row.Tone = "ok"
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// stateText is the i18n key of a use-case state, the commissioning page's.
func stateText(s cs.State) string { return "com.state_" + string(s) }

// stateTone colours the use-case state: controlled without a limit is
// green, a limit or a start in progress amber, the failsafe red.
func stateTone(s cs.State) string {
	switch s {
	case cs.UnlimitedControlled:
		return "ok"
	case cs.Failsafe:
		return "err"
	case cs.Limited, cs.Init, cs.UnlimitedAutonomous:
		return "warn"
	}
	return ""
}

func boolTone(ok bool) string {
	if ok {
		return "ok"
	}
	return "warn"
}

func (a *adapter) Health() bridgeui.Health {
	now := a.d.Now()
	box := a.d.Source.Box()
	hb := a.d.Source.Status(cs.LPC).Heartbeat
	hbOK := !hb.IsZero() && now.Sub(hb) < cs.HeartbeatTimeout
	status := "degraded"
	mqttTile := bridgeui.Tile{Label: "health.mqtt", Value: firstNonEmpty(a.d.Cfg.MQTTServer, "—"), Sub: a.d.Cfg.MQTTTopic}
	broker := true
	if a.d.Broker != nil {
		broker = a.d.Broker.BrokerConnected()
		mqttTile.Sub = firstNonEmpty(a.d.Cfg.MQTTServer, "—") + " · " + a.d.Cfg.MQTTTopic
		mqttTile.Value, mqttTile.Text, mqttTile.Tone = nil, "val.disconnected", "err"
		if broker {
			mqttTile.Text, mqttTile.Tone = "val.connected", "ok"
		}
	}
	if box.Connected && hbOK && broker {
		status = "ok"
	}
	boxTile := bridgeui.Tile{Label: "health.box", Text: "val.disconnected", Tone: "err"}
	if box.Connected {
		boxTile = bridgeui.Tile{Label: "health.box", Text: "val.connected", Tone: "ok", Sub: firstNonEmpty(box.Brand+" "+box.Model, box.SKI)}
	}
	hbTile := bridgeui.Tile{Label: "health.heartbeat", Text: "val.no", Tone: "warn"}
	if hbOK {
		hbTile.Text, hbTile.Tone = "val.yes", "ok"
	}
	paired := bridgeui.Tile{Label: "health.paired", Text: "val.no", Tone: "warn"}
	if a.d.Trust.Paired() {
		paired.Text, paired.Tone = "val.yes", "ok"
	}
	hassTile := bridgeui.Tile{Label: "health.hass", Text: "val.off"}
	if a.d.Cfg.HASSEnable {
		hassTile.Text, hassTile.Tone = "val.active", "ok"
	}
	return bridgeui.Health{
		Status:    status,
		Version:   a.d.Version,
		StartedAt: a.started,
		Tiles: []bridgeui.Tile{
			boxTile, hbTile, paired,
			{Label: "health.lpc", Text: stateText(a.d.Source.Status(cs.LPC).State), Tone: stateTone(a.d.Source.Status(cs.LPC).State)},
			{Label: "health.lpp", Text: stateText(a.d.Source.Status(cs.LPP).State), Tone: stateTone(a.d.Source.Status(cs.LPP).State)},
			mqttTile, hassTile,
		},
		Problems: a.problems(),
	}
}

// certificateWarning is how long before its end the certificate is a problem.
const certificateWarning = 90 * 24 * time.Hour

// problems reports a limitation log that cannot be written (it is the
// evidence of every limitation), trusted boxes that are not stored, and a
// certificate near its end.
func (a *adapter) problems() []bridgeui.Problem {
	out := []bridgeui.Problem{}
	if a.d.LimitLog != nil {
		if h := a.d.LimitLog.Health(); !h.OK {
			out = append(out, bridgeui.Problem{At: h.Since, Event: "problem.limit_log", Detail: h.Error})
		}
	}
	if since, err := a.d.Trust.Unsaved(); err != nil {
		out = append(out, bridgeui.Problem{At: since, Event: "problem.trust_store", Detail: err.Error()})
	}
	if end := a.d.Identity.NotAfter(); !end.IsZero() && a.d.Now().After(end.Add(-certificateWarning)) {
		out = append(out, bridgeui.Problem{At: end.Add(-certificateWarning), Event: "problem.certificate", Detail: end.Format(time.DateOnly)})
	}
	return out
}

// Config is the sanitised configuration: no password, no secret.
func (a *adapter) Config() []bridgeui.Tile {
	c := a.d.Cfg
	onOff := func(label string, on bool) bridgeui.Tile {
		if on {
			return bridgeui.Tile{Label: label, Text: "val.on"}
		}
		return bridgeui.Tile{Label: label, Text: "val.off"}
	}
	w := func(label string, v float64) bridgeui.Tile {
		return bridgeui.Tile{Label: label, Value: strconv.FormatFloat(v, 'f', -1, 64) + " W"}
	}
	tiles := []bridgeui.Tile{
		{Label: "cfg.ship_port", Value: strconv.Itoa(c.ShipPort)},
		{Label: "cfg.remote_ski", Value: firstNonEmpty(c.RemoteSKI, "—")},
		onOff("cfg.pairing_service", c.PairingService),
		w("cfg.consumption_nominal_max", c.ContractualConsumptionNominalMax),
		w("cfg.failsafe_consumption", c.FailsafeConsumptionActivePowerLimit),
		w("cfg.production_nominal_max", c.ProductionNominalMax),
		{Label: "cfg.failsafe_duration", Value: c.FailsafeDurationMinimum.String()},
		{Label: "cfg.heartbeat_timeout", Value: c.HeartbeatTimeout.String()},
		{Label: "cfg.test_limit_ttl", Value: c.TestLimitTTL.String()},
		{Label: "cfg.mqtt", Value: c.MQTTServer + ":" + strconv.Itoa(c.MQTTPort), Sub: c.MQTTTopic},
		onOff("cfg.hass", c.HASSEnable),
		{Label: "cfg.data_dir", Value: c.DataDir},
		onOff("cfg.debug", c.Debug),
	}
	if c.FailsafeProductionActivePowerLimit != nil {
		tiles = append(tiles, w("cfg.failsafe_production", *c.FailsafeProductionActivePowerLimit))
	}
	return tiles
}

// Items are the two test limits. The trace is switched on the
// commissioning page, behind the credential guard.
func (a *adapter) Items() []bridgeui.Item {
	zero, step := 0.0, 1.0
	lpcMax := a.d.Cfg.ContractualConsumptionNominalMax
	items := make([]bridgeui.Item, 0, 2)
	items = append(items, bridgeui.Item{Key: itemTestLimit, Name: "item.test_limit", Unit: "W", Component: "number", Min: &zero, Max: &lpcMax, Step: &step, Confirm: true})
	lpp := bridgeui.Item{Key: itemTestLimitLPP, Name: "item.test_limit_lpp", Unit: "W", Component: "number", Min: &zero, Step: &step, Confirm: true}
	if a.d.Cfg.ProductionNominalMax > 0 {
		lppMax := a.d.Cfg.ProductionNominalMax
		lpp.Max = &lppMax
	}
	return append(items, lpp)
}

// Write sets a test limit as the MQTT command does
// (internal/coordinator/command.go): W, 0 clears, negative is refused.
func (a *adapter) Write(_ context.Context, _, k, value string) error {
	var kind cs.Kind
	switch k {
	case itemTestLimit:
		kind = cs.LPC
	case itemTestLimitLPP:
		kind = cs.LPP
	default:
		return fmt.Errorf("%w: %q", bridgeui.ErrNotWritable, k)
	}
	w, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	switch {
	case err != nil || math.IsNaN(w) || math.IsInf(w, 0):
		return fmt.Errorf("%w: %q is not a power in W", bridgeui.ErrInvalidValue, value)
	case w < 0:
		return fmt.Errorf("%w: a test limit is a positive power in W, 0 clears it", bridgeui.ErrInvalidValue)
	case w == 0:
		a.d.Source.ClearTestLimit(kind)
	case !a.d.Source.SetTestLimit(kind, w, a.d.Cfg.TestLimitTTL):
		return fmt.Errorf("%w: test limit refused", bridgeui.ErrInvalidValue)
	}
	a.d.Logger.Info("web.test_limit", "key", k, "value", value)
	return nil
}

func (a *adapter) Changes() (events <-chan struct{}, cancel func()) { return a.notifier.Subscribe() }

// testLimit is the test limit in force, 0 without one (internal/coordinator/publish.go).
func testLimit(st cs.Status) float64 {
	if st.TestLimit == nil {
		return 0
	}
	return *st.TestLimit
}

// timestamp renders an instant as RFC 3339 in UTC, the zero time as ""
// (internal/coordinator/publish.go).
func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func nonEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// groupSKI writes a SKI in groups of four, the form our reading of the
// installation-process specification asks for in the QR text
// (notes/lpc-lpp-facts.md §6, SRIP-310); the pages show it the same way.
func groupSKI(ski string) string {
	var b strings.Builder
	for i, r := range ski {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}
