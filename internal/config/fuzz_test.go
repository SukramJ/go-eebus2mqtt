// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"bytes"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

// FuzzLoad: any file with any one EEBUS_* override gives a config or an
// error, never both, neither or a panic; a config it gives passes Validate
// and has no NaN or infinity, which no comparison there would refuse.
func FuzzLoad(f *testing.F) {
	template, err := os.ReadFile("../../config-template.yaml")
	if err != nil {
		f.Fatal(err)
	}
	var keys []string
	for field := range reflect.TypeFor[Config]().Fields() {
		if tag, _, _ := strings.Cut(field.Tag.Get("yaml"), ","); tag != "" && tag != "-" {
			keys = append(keys, tag)
		}
	}
	const minimum = "MQTT_SERVER: broker\nCONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n"
	f.Add(template, byte(0), "broker")
	for _, s := range []string{
		minimum, "", "[1, 2]", "text", strings.ToLower(minimum), minimum + "mqtt_server: other\n",
		"a: &x 1\nMQTT_PORT: *x\n", minimum + "PRODUCTION_NOMINAL_MAX: .nan\n", minimum + "PRODUCTION_NOMINAL_MAX: .inf\n",
		minimum + "FAILSAFE_DURATION_MINIMUM: 7200\n",
	} {
		f.Add([]byte(s), byte(1), "")
		f.Add([]byte(s), byte(12), ".nan")
	}
	f.Fuzz(func(t *testing.T, file []byte, key byte, value string) {
		env := fakeEnv{vars: map[string]string{"EEBUS_" + keys[int(key)%len(keys)]: value}}
		c, err := Load(bytes.NewReader(file), env)
		if (c == nil) == (err == nil) {
			t.Fatalf("config %v and error %v", c != nil, err)
		}
		if err != nil {
			return
		}
		if err := Validate(c); err != nil {
			t.Fatalf("a loaded config does not validate: %v", err)
		}
		v := reflect.ValueOf(c).Elem()
		for i := range v.NumField() {
			field := reflect.Indirect(v.Field(i))
			if field.IsValid() && field.CanFloat() && (math.IsNaN(field.Float()) || math.IsInf(field.Float(), 0)) {
				t.Fatalf("%s is %v", v.Type().Field(i).Name, field.Float())
			}
		}
	})
}
