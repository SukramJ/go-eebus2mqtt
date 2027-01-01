// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package hass renders this bridge's topic schema through
// sukramj.dev/go-hamqtt (and its Home Assistant discovery document). It owns
// no I/O: one function per topic, so the publisher, the command router and the
// discovery document cannot disagree.
//
// The grammar is mqtt-smarthome 2.0 (openccu-loom ADR 0083), as in
// go-keba2mqtt's internal/hass:
//
//	<name>/status/<ski>/<group…>/<key>   value, a {"val","ts","lc"} object
//	<name>/status/<ski>/online           the bridge publishes this device
//	<name>/set/<ski>/<group>/<key>       command
//	<name>/connected                     bridge: 0 (Will) / 1 / 2
//
// <ski> is the bridge's own SKI for the bridge's items and the box's SKI
// for what the box announces.
package hass

import (
	"strings"

	hamodel "sukramj.dev/go-hamqtt/model"
	"sukramj.dev/go-hamqtt/topic"
)

// Item groups. evcc's are two levels deep.
var (
	GroupCS       = []string{"cs"}
	GroupLPC      = []string{"lpc"}
	GroupLPP      = []string{"lpp"}
	GroupEVCCHEMS = []string{"evcc", "hems"}
	GroupEVCCGrid = []string{"evcc", "grid"}
	GroupDevice   = []string{"device"}
	GroupGrid     = []string{"grid"}
	GroupGCP      = []string{"gcp"}
)

// Layout is the mqtt-smarthome 2.0 grammar under the instance name
// (MQTT_TOPIC, "eebus" by default).
type Layout struct {
	topic.SmartHome
}

var _ topic.SmartHomeLayout = Layout{}

// NewLayout returns the layout for an instance name. The name was
// validated by config.Validate; a name that fails anyway yields the zero
// layout, which renders no topic at all.
func NewLayout(name string) Layout {
	sh, err := topic.NewSmartHomeMultiLevel(name)
	if err != nil {
		return Layout{}
	}
	return Layout{SmartHome: sh}
}

func slot(ski string, group []string, key string) hamodel.Slot {
	path := make([]string, 0, len(group)+1)
	path = append(path, group...)
	return hamodel.Slot{Address: ski, Path: append(path, key)}
}

// StateTopic is "<name>/status/<ski>/<group…>/<key>".
func StateTopic(root, ski string, group []string, key string) string {
	return NewLayout(root).State(slot(ski, group, key))
}

// CommandTopic is "<name>/set/<ski>/<group…>/<key>".
func CommandTopic(root, ski string, group []string, key string) string {
	return NewLayout(root).Command(slot(ski, group, key))
}

// CommandFilter is the subscription for every command this daemon takes:
// "<name>/set/+/+/+" (ski, group, key). Every command is one level deep
// in its group (cs/trace, cs/test_limit).
func CommandFilter(root string) string {
	return NewLayout(root).Name() + "/" + topic.FunctionSet + "/+/+/+"
}

// ConnectedTopic is "<name>/connected": 0 from the Last Will and on a
// graceful stop, 1 while the broker is reachable and no box is
// connected, 2 while a box is.
func ConnectedTopic(root string) string { return NewLayout(root).Connected() }

// OnlineTopic is "<name>/status/<ski>/online".
func OnlineTopic(root, ski string) string { return StateTopic(root, ski, nil, KeyOnline) }

// OnlineFilter is OnlineTopic of every SKI.
func OnlineFilter(root string) string {
	return NewLayout(root).Name() + "/" + topic.FunctionStatus + "/+/" + KeyOnline
}

// OnlineSKI is the SKI of an OnlineTopic.
func OnlineSKI(root, t string) (string, bool) {
	rest, ok := strings.CutPrefix(t, NewLayout(root).Name()+"/"+topic.FunctionStatus+"/")
	if !ok {
		return "", false
	}
	ski, ok := strings.CutSuffix(rest, "/"+KeyOnline)
	return ski, ok && ski != "" && !strings.Contains(ski, "/")
}

// StatusPrefix is "<name>/status/<ski>", the root of every status item of
// one device, for StatePublisher.EvictPrefix when a box's document is
// retracted.
func StatusPrefix(root, ski string) string {
	return NewLayout(root).State(hamodel.Slot{Address: ski})
}
