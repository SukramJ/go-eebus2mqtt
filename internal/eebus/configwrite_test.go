// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"slices"
	"testing"

	"github.com/enbility/spine-go/model"
)

// A failsafe value that is named but can't be read is refused, not
// acknowledged without effect. Bite: leave the field of cs.ConfigWrite nil.
func TestConfigWrite_UnreadableFailsafeLimit_Refused(t *testing.T) {
	r, p, _ := commissioned(t)
	server := p.server(r, model.FeatureTypeTypeDeviceConfiguration)
	const describe, fn = "deviceConfigurationKeyValueDescriptionListData", "deviceConfigurationKeyValueListData"
	data, _ := p.reply(p.send("read", p.guard(), server, nil, obj{describe: obj{}}), describe).cmd[describe].(obj)
	list, _ := data["deviceConfigurationKeyValueDescriptionData"].([]any)
	i := slices.IndexFunc(list, func(e any) bool {
		m, _ := e.(obj)
		return m["keyName"] == "failsafeConsumptionActivePowerLimit"
	})
	if i < 0 {
		t.Fatalf("no failsafe consumption limit in %v", data)
	}
	key := list[i].(obj)["keyId"] //nolint:forcetypeassert // found above
	for _, value := range []obj{{"string": "4000"}, {}} {
		n := r.verdictCount()
		p.result("write", p.send("write", p.guard(), server, obj{"ackRequest": true}, obj{
			"function": fn, "filter": []obj{{"cmdControl": obj{"partial": obj{}}}},
			fn: obj{"deviceConfigurationKeyValueData": []obj{{"keyId": key, "value": value}}},
		}), 7)
		if v := r.verdictAfter(n); !v.Config || v.Verdict.Accept {
			t.Errorf("row %+v, want a refused configuration write", v)
		}
	}
	// out of range of a Go duration: refused before and after the library reports the range
	p.result("duration", p.writeDuration(r, "PT9999999999H"), 7)
}
