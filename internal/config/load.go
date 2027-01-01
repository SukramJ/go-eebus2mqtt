// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Env abstracts process environment access so tests can inject a
// hermetic env without touching os.Environ.
type Env interface {
	// LookupEnv mirrors os.LookupEnv.
	LookupEnv(key string) (string, bool)
	// Environ returns all KEY=VALUE pairs the daemon should consider
	// when applying EEBUS_* overrides. Implementations may filter.
	Environ() []string
}

// OSEnv is the real-process implementation of [Env].
type OSEnv struct{}

// LookupEnv implements Env.
func (OSEnv) LookupEnv(key string) (string, bool) { return os.LookupEnv(key) }

// Environ implements Env.
func (OSEnv) Environ() []string { return os.Environ() }

// Load reads a config from r, applies EEBUS_* overrides from env, fills
// defaults, and validates the result. Returns a fully usable Config or
// the first error encountered (parse errors short-circuit; validation
// errors are aggregated — see [ValidationError]).
func Load(r io.Reader, env Env) (*Config, error) {
	var raw map[string]any
	if err := yaml.NewDecoder(r).Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			raw = map[string]any{} // empty file is allowed; defaults kick in
		} else {
			return nil, fmt.Errorf("config: parse yaml: %w", err)
		}
	}
	if raw == nil {
		raw = map[string]any{}
	}

	raw, err := canonicalKeys(raw)
	if err != nil {
		return nil, err
	}
	var appliedEnv []string
	if env != nil {
		appliedEnv = applyEnvOverrides(raw, env)
	}
	if err := checkDurations(raw); err != nil {
		return nil, err
	}

	// Round-trip through yaml.v3 so the typed Config sees the merged
	// view (file + env). Marshal cannot fail on a sanitised dict.
	bs, err := yaml.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("config: re-marshal merged config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(bs, &cfg); err != nil {
		// A decode failure here often means an EEBUS_* env override that
		// the target field can't accept (e.g. a non-numeric
		// EEBUS_SHIP_PORT). Name the applied overrides so the operator
		// does not have to guess which one.
		if len(appliedEnv) > 0 {
			return nil, fmt.Errorf("config: decode merged config (env overrides applied: %s): %w",
				strings.Join(appliedEnv, ", "), err)
		}
		return nil, fmt.Errorf("config: decode merged config: %w", err)
	}

	applyDefaults(&cfg, raw)
	if err := Validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// canonicalKeys returns raw with every key upper-cased. yaml.v3 matches
// a mapping key against the yaml tag exactly (gopkg.in/yaml.v3 v3.0.1
// decode.go:921, sinfo.FieldsMap[sname]), so "ship_port: 4713" would
// otherwise be dropped silently while still counting as present for the
// defaults. A key spelled twice in different case is refused, since
// either choice would be a guess.
func canonicalKeys(raw map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(raw))
	var issues []string
	for k, v := range raw {
		key := strings.ToUpper(k)
		if _, dup := out[key]; dup {
			issues = append(issues, fmt.Sprintf("%s is set more than once (keys differ only in case)", key))
			continue
		}
		out[key] = v
	}
	if len(issues) > 0 {
		sort.Strings(issues)
		return nil, &ValidationError{Issues: issues}
	}
	return out, nil
}

// LoadFile is a convenience wrapper around [Load] that opens path
// itself.
func LoadFile(path string, env Env) (*Config, error) {
	f, err := os.Open(path) //nolint:gosec // operator-supplied config path
	if err != nil {
		return nil, fmt.Errorf("config: open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	return Load(f, env)
}

// UnknownKeys lists the keys of the file at path that no setting has. They
// have no effect, and no start fails on them: an older release must start with
// the file of a newer one.
func UnknownKeys(path string) []string {
	b, err := os.ReadFile(path) //nolint:gosec // operator-supplied config path
	if err != nil {
		return nil
	}
	var raw map[string]any
	if yaml.Unmarshal(b, &raw) != nil {
		return nil // LoadFile reports it
	}
	known := map[string]bool{}
	for f := range reflect.TypeFor[Config]().Fields() {
		known[f.Tag.Get("yaml")] = true
	}
	var out []string
	for k := range raw {
		if !known[strings.ToUpper(k)] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Locate walks the standard search order (CWD → XDG_CONFIG_HOME or
// APPDATA → ~/.config, the latter two under [AppDirName]) and returns
// the first config.yaml that exists. Returns (path, true) on hit,
// ("", false) when no candidate was found.
func Locate(env Env) (string, bool) {
	if env == nil {
		env = OSEnv{}
	}
	candidates := []string{}

	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, ConfigFile))
	}

	var bases []string
	switch runtime.GOOS {
	case "windows":
		if v, ok := env.LookupEnv("APPDATA"); ok && v != "" {
			bases = append(bases, v)
		}
	default:
		if v, ok := env.LookupEnv("XDG_CONFIG_HOME"); ok && v != "" {
			bases = append(bases, v)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		bases = append(bases, filepath.Join(home, ".config"))
	}
	for _, base := range bases {
		candidates = append(candidates, filepath.Join(base, AppDirName, ConfigFile))
	}

	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

// envKeyKind is how [applyEnvOverrides] turns an env value into a raw
// YAML value for a given key.
type envKeyKind int

const (
	envCoerce   envKeyKind = iota // bool → int → float → string ladder
	envString                     // verbatim
	envDuration                   // trimmed string, parsed by yaml.v3 as a Go duration
	envList                       // comma-separated list of trimmed strings
)

var durationType = reflect.TypeFor[time.Duration]()

// envKeyKinds maps every YAML key whose [Config] field must not run
// through the coercion ladder to its kind, built once via reflection over
// the struct's yaml tags. A password of "007" must not become "7", "True"
// must not become "true", a duration "10" must reach the decoder as the
// string it is (and be refused for its missing unit, not as a type
// mismatch), and a list must be split.
var envKeyKinds = sync.OnceValue(func() map[string]envKeyKind {
	kinds := make(map[string]envKeyKind)
	t := reflect.TypeFor[Config]()
	for f := range t.Fields() {
		tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if tag == "" || tag == "-" {
			continue
		}
		switch {
		case f.Type == durationType:
			kinds[tag] = envDuration
		case f.Type.Kind() == reflect.String:
			kinds[tag] = envString
		case f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.String:
			kinds[tag] = envList
		}
	}
	return kinds
})

// applyEnvOverrides walks every EEBUS_<KEY>=value pair in env and sets
// raw[KEY] = converted(value). The raw map is mutated in place. It
// returns the sorted list of EEBUS_* env-var names (with prefix) that
// were applied, so [Load] can name the culprit when the merged config
// subsequently fails to decode.
//
// String fields are stored verbatim, duration fields trimmed, list
// fields (SHIP_INTERFACES, WEB_ALLOWED_HOSTS, …) split on commas with every entry trimmed and
// empty entries dropped. All other keys go through the coercion ladder:
//
//  1. "true"/"false" (case-insensitive, surrounding whitespace ignored) → bool
//  2. parseable as int → int
//  3. parseable as float → float64
//  4. fallback → string
func applyEnvOverrides(raw map[string]any, env Env) []string {
	var applied []string
	for _, kv := range env.Environ() {
		key, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(key, EnvPrefix) {
			continue
		}
		cfgKey := strings.ToUpper(key[len(EnvPrefix):])
		if cfgKey == "" {
			continue
		}
		applied = append(applied, key)
		switch envKeyKinds()[cfgKey] {
		case envString:
			raw[cfgKey] = val
		case envDuration:
			raw[cfgKey] = strings.TrimSpace(val)
		case envList:
			raw[cfgKey] = splitEnvList(val)
		default:
			raw[cfgKey] = coerceEnvValue(val)
		}
	}
	sort.Strings(applied)
	return applied
}

// checkDurations refuses a duration key whose merged value is not a Go
// duration string. yaml.v3 would refuse it too, but its error names the
// line of the re-marshalled document, not the key; this one names the
// key, and refuses a bare number (which yaml.v3 decodes for "0" from a
// string but not from an int) uniformly, since a unit-less number is
// ambiguous.
func checkDurations(raw map[string]any) error {
	var issues []string
	for k, v := range raw {
		key := strings.ToUpper(k)
		if envKeyKinds()[key] != envDuration {
			continue
		}
		s, ok := v.(string)
		if !ok {
			issues = append(issues, fmt.Sprintf("%s must be a duration with a unit such as 2h, 4s or 15m, got %v", key, v))
			continue
		}
		s = strings.TrimSpace(s)
		if _, err := strconv.ParseFloat(s, 64); err == nil {
			issues = append(issues, fmt.Sprintf("%s must be a duration with a unit such as 2h, 4s or 15m, got %q", key, s))
			continue
		}
		if _, err := time.ParseDuration(s); err != nil {
			issues = append(issues, fmt.Sprintf("%s must be a duration with a unit such as 2h, 4s or 15m, got %q: %v", key, s, err))
			continue
		}
		raw[k] = s // yaml.v3 parses the value untrimmed
	}
	if len(issues) > 0 {
		sort.Strings(issues)
		return &ValidationError{Issues: issues}
	}
	return nil
}

// splitEnvList splits a comma-separated env value into its trimmed,
// non-empty entries. An empty or all-blank value is an empty list.
func splitEnvList(s string) []any {
	out := []any{}
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// coerceEnvValue applies the bool → int → float → string ladder. The
// input is trimmed once, up front, so a value with stray whitespace
// (" 4712") still parses as a number.
func coerceEnvValue(s string) any {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return int(i)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}
