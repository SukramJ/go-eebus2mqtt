// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
)

// Tests of the SHIP Pairing Service Test Specification V1.0.0 (TS-SPS,
// © EEBus Initiative e.V., not included here, obtainable from eebus.org);
// what is said about it is our reading.
//
// DUT is the pinned ship-go hub, not the bridge service: the bridge offers
// no way to hand it an mDNS record (see eebustest/sps.go). The tests find a
// defect that comes with a library update, not one in our code.
//
// Shortened in all of them: where the test case monitors for 5 minutes, the
// hub's decision is read directly and the connection is watched for
// spsQuiet. A box whose attempt is not accepted is not refused, it waits in
// the SHIP hello phase; "rejected" is read as: no data exchange.

// spsQuiet is how long a rejected box is watched after its connection
// attempt reached the listener.
const spsQuiet = 5 * time.Second

// spsPort is the SRV port of a pairing record where the test does not look
// at it; nothing connects to it (TC_SPS_PARA_004).
const spsPort = 4799

// spsEventually is eventually within shipWithin; if cond does not come true,
// it prints what ship-go logged about the two.
func spsEventually(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester, what string, cond func() bool) {
	t.Helper()
	missed := true
	defer func() {
		if missed {
			t.Log("\n" + l.ShipTrace(z))
		}
	}()
	eventually(t, shipWithin, what, cond)
	missed = false
}

// spsConnected waits for data exchange on both sides and checks that the
// connected peer is the one the request named.
func spsConnected(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester) {
	t.Helper()
	spsEventually(t, l, z, "SHIP connection with the box", func() bool {
		return l.Connected(z.SKI()) && z.Connected(l.SKI())
	})
	id, _ := l.Peer(z)
	if !strings.EqualFold(id.Fingerprint, z.Fingerprint()) || id.ShipID != z.ShipID() {
		t.Fatalf("connected to %s %s, the request named %s %s", id.ShipID, id.Fingerprint, z.ShipID(), z.Fingerprint())
	}
}

// spsNotConnected lets the box dial and watches that no connection comes up
// once its attempt has reached the listener.
func spsNotConnected(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester, quiet time.Duration) {
	t.Helper()
	up := func() bool { return l.Connected(z.SKI()) || z.Connected(l.SKI()) }
	z.Connect(l)
	spsEventually(t, l, z, "the box's connection attempt", func() bool { return l.Attempted(z) || up() })
	never(t, quiet, "a box without an accepted request is connected", up)
}

// spsAccepted announces a request and requires that it is trusted at once.
func spsAccepted(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester, instance string, port int, rec map[string]string) {
	t.Helper()
	before := len(l.Trusted())
	l.Announce(instance, port, rec)
	if got := l.Trusted(); len(got) != before+1 || got[before].ShipID != z.ShipID() || !l.Trusts(rec) {
		t.Fatalf("request %s: trusted %v, want %s; rejected %v", instance, got[before:], z.ShipID(), l.Rejected())
	}
}

// spsControl proves that the rejections before it are the records' doing: a
// valid request to the same listener is accepted and leads to a connection.
func spsControl(t *testing.T, l *eebustest.SpsListener) {
	t.Helper()
	z := eebustest.NewSpsRequester(t, l)
	l.AnnounceShip(z)
	spsAccepted(t, l, z, "control", spsPort, l.Request(t, z))
	spsConnected(t, l, z)
}

// spsRefuses announces a request that must not be trusted and returns the
// reason the hub reported, nil if it dropped the request without one. A
// valid request after it is accepted: the listener was evaluating.
func spsRefuses(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester, what string, rec map[string]string) (reason error) {
	t.Helper()
	trusted, rejected := len(l.Trusted()), len(l.Rejected())
	l.Announce(what, spsPort, rec)
	for _, r := range l.Rejected()[rejected:] {
		if r.ID.ShipID == rec["trustId"] {
			reason = r.Reason
		}
	}
	if len(l.Trusted()) != trusted || l.ControlUnit() != nil {
		t.Errorf("%s: the request was accepted", what)
		if u := l.ControlUnit(); u != nil && u.ShipID() != z.ShipID() {
			t.Fatalf("%s: %s is trusted, the next requests would not be evaluated", what, u.ShipID())
		}
		l.Untrust(t, z)
	}
	after := what + ", then valid"
	spsAccepted(t, l, z, after, spsPort, l.Request(t, z))
	l.Withdraw(after)
	l.Untrust(t, z)
	return reason
}

// TS-SPS §4.2.3: a request that lacks one of the eleven keys is rejected,
// although its digest was calculated with all of them. DUT is the pinned
// ship-go hub, not the bridge service. The eleven requests stay announced
// together for one quiet window of 5 s instead of 5 minutes each.
func TestATC_TC_SPS_TXT_003_MissingKey(t *testing.T) {
	t.Parallel()
	l := eebustest.NewSpsListener(t)
	z := eebustest.NewSpsRequester(t, l)
	for _, key := range eebustest.SpsKeys {
		rec := l.Request(t, z)
		delete(rec, key)
		// Dropped by the manager (ship-go: mdns/mdns.go:992-998), which
		// reports no failure.
		_ = spsRefuses(t, l, z, "without-"+key, rec)
	}
	spsNotConnected(t, l, z, spsQuiet)
	for _, key := range eebustest.SpsKeys {
		l.Withdraw("without-" + key)
	}
	spsControl(t, l)
}

// spsError is one malformed request: an error type of TS-SPS §2.8.9,
// Table 1, applied to a key.
type spsError struct {
	typ, key, value string // the changed key and value
}

// spsErrorsPerKey is TS-SPS §4.2.4, Table 4.
var spsErrorsPerKey = map[string][]string{
	"txtvers":    {"E01", "E02", "E03", "E12"},
	"parType":    {"E01", "E02", "E04", "E12"},
	"forId":      {"E01", "E02", "E13"},
	"forPar":     {"E01", "E02", "E05", "E07", "E08"},
	"trustId":    {"E01", "E02", "E13"},
	"trustPar":   {"E01", "E02", "E05", "E07", "E08"},
	"trustCurve": {"E01", "E02", "E09", "E12"},
	"type":       {"E01", "E02", "E10", "E12"},
	"trustNonce": {"E01", "E02", "E06", "E07", "E08"},
	"alg":        {"E01", "E02", "E11", "E12"},
	"digest":     {"E01", "E02", "E05", "E07", "E08"},
}

// spsErrors lists every variant of an error type for a key and its value.
func spsErrors(t *testing.T, typ, key, value string) []spsError {
	t.Helper()
	values := func(vs ...string) []spsError {
		out := make([]spsError, 0, len(vs))
		for _, v := range vs {
			out = append(out, spsError{typ, key, v})
		}
		return out
	}
	switch typ {
	case "E01":
		return []spsError{{typ, key[:len(key)-1], value}}
	case "E02":
		var out []spsError
		for c := 'a'; c <= 'z'; c++ {
			out = append(out, spsError{typ, key + string(c), value})
		}
		return out
	case "E03":
		return values("0", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11")
	case "E04":
		return values("fpsha256", "fpSha2560", "fpSha25", "fpSha512")
	case "E05", "E06":
		if want := map[string]int{"E05": 64, "E06": 32}[typ]; len(value) != want {
			t.Fatalf("%s has %d characters, want %d", key, len(value), want)
		}
		var out []spsError
		for n := range len(value) {
			out = append(out, spsError{typ, key, value[:n]})
		}
		return out
	case "E07":
		return values(value+"G", value+"+", value+"A", value+"9B")
	case "E08":
		if v := strings.ToLower(value); v != value {
			return values(v)
		}
		t.Fatalf("%s has no letter", key)
	case "E09":
		return values("secp256R1", "secp256r11", "P-256", "NIST P-256")
	case "E10":
		return values("addcu", "addC", "addCuj")
	case "E11":
		return values("hmacsha256", "hmacSha2561", "hmacSha25", "hmacSha512")
	case "E12":
		return values("")
	case "E13":
		var out []spsError
		for i, c := range value {
			swapped := strings.ToUpper(string(c))
			if swapped == string(c) {
				swapped = strings.ToLower(string(c))
			}
			if swapped != string(c) {
				out = append(out, spsError{typ, key, value[:i] + swapped + value[i+1:]})
			}
		}
		return out
	}
	t.Fatalf("unknown error type %s", typ)
	return nil
}

// TS-SPS §4.2.4: a request with one malformed key or value is rejected; the
// digest is the one of the correct record. DUT is the pinned ship-go hub,
// not the bridge service. All requests stay announced together for one
// quiet window of 5 s instead of 5 minutes each.
//
// "beyond_TS" is ours: the digest is calculated over the malformed record,
// so only the rule for the value's form can reject it.
func TestATC_TC_SPS_TXT_004_MalformedKeyOrValue(t *testing.T) {
	t.Parallel()
	t.Run("digest_of_the_correct_record", func(t *testing.T) {
		t.Parallel()
		l := eebustest.NewSpsListener(t)
		z := eebustest.NewSpsRequester(t, l)
		var instances []string
		for _, key := range eebustest.SpsKeys {
			for _, typ := range spsErrorsPerKey[key] {
				for i := range spsErrors(t, typ, key, l.Request(t, z)[key]) {
					rec := l.Request(t, z)
					e := spsErrors(t, typ, key, rec[key])[i]
					delete(rec, key)
					rec[e.key] = e.value
					name := fmt.Sprintf("%s %s=%q", typ, e.key, e.value)
					instances = append(instances, name)
					reason := spsRefuses(t, l, z, name, rec)
					// A changed trustId is well-formed: only the digest
					// tells, and the hub reports it. The other records are
					// dropped without a report.
					if key == "trustId" && typ == "E13" && !errors.Is(reason, shipapi.ErrInvalidHMACDigest) {
						t.Errorf("%s: reason %v, want %v", name, reason, shipapi.ErrInvalidHMACDigest)
					}
				}
			}
		}
		spsNotConnected(t, l, z, spsQuiet)
		for _, name := range instances {
			l.Withdraw(name)
		}
		spsControl(t, l)
	})
	t.Run("beyond_TS", func(t *testing.T) {
		t.Parallel()
		l := eebustest.NewSpsListener(t)
		z := eebustest.NewSpsRequester(t, l)
		for _, key := range eebustest.SpsKeys {
			for _, typ := range spsErrorsPerKey[key] {
				if typ == "E01" || typ == "E02" || key == "digest" || key == "trustId" {
					continue // no value to sign, or another valid request
				}
				for _, e := range spsErrors(t, typ, key, l.Request(t, z)[key]) {
					rec := l.Request(t, z)
					rec[e.key] = e.value
					if _, err := hex.DecodeString(rec["trustNonce"]); err != nil {
						continue // no bytes to calculate a digest with
					}
					l.Sign(t, rec)
					_ = spsRefuses(t, l, z, fmt.Sprintf("signed %s %s=%q", typ, e.key, e.value), rec)
				}
			}
		}
		spsControl(t, l)
	})
}

// TS-SPS §4.2.5: two unknown keys do not keep a valid request from leading
// to a connection. DUT is the pinned ship-go hub, not the bridge service.
// The positions of the keys, behind txtvers and at the end, cannot be
// presented: the provider hands the manager a map (ship-go: api/mdns.go:184).
func TestATC_TC_SPS_TXT_005_UnknownKeys(t *testing.T) {
	t.Parallel()
	l := eebustest.NewSpsListener(t)
	z := eebustest.NewSpsRequester(t, l)
	rec := l.Request(t, z)
	rec["futurekey1"], rec["futurekey2"] = "123", "456"
	l.AnnounceShip(z)
	spsAccepted(t, l, z, "extra", spsPort, rec)
	spsConnected(t, l, z)
}

// TS-SPS §4.3.1: of ten boxes, five with a wrong but well-formed digest,
// exactly those with the right one get a connection. DUT is the pinned
// ship-go hub, not the bridge service. A rejected box is watched for 5 s
// instead of 5 minutes; between the boxes the trust is removed, which the
// test case allows instead of the wait of 18 minutes.
func TestATC_TC_SPS_DIGEST_001_ValidAndInvalidDigest(t *testing.T) {
	t.Parallel()
	l := eebustest.NewSpsListener(t)
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 0))
	valid := []bool{true, true, true, true, true, false, false, false, false, false}
	rnd.Shuffle(len(valid), func(i, j int) { valid[i], valid[j] = valid[j], valid[i] })
	for i, ok := range valid {
		z := eebustest.NewSpsRequester(t, l)
		rec := l.Request(t, z)
		name := fmt.Sprintf("devZ_%d", i+1)
		if ok {
			spsAccepted(t, l, z, name, spsPort, rec)
			z.Connect(l)
			spsConnected(t, l, z)
		} else {
			const digits = "0123456789ABCDEF"
			d := []byte(rec["digest"])
			at := rnd.IntN(len(d))
			d[at] = digits[(strings.IndexByte(digits, d[at])+1+rnd.IntN(15))%16]
			rec["digest"] = string(d)
			if reason := spsRefuses(t, l, z, name, rec); !errors.Is(reason, shipapi.ErrInvalidHMACDigest) {
				t.Errorf("%s: reason %v, want %v", name, reason, shipapi.ErrInvalidHMACDigest)
			}
			spsNotConnected(t, l, z, spsQuiet)
		}
		// Before the trust goes: the hub evaluates what is still announced.
		l.Withdraw(name)
		if ok {
			l.Untrust(t, z)
		}
		z.Stop()
	}
}

// TS-SPS §4.4.6: of two boxes that announce a valid request one right after
// the other, exactly one gets a connection. DUT is the pinned ship-go hub,
// not the bridge service. The requests are delivered one at a time, as the
// providers' single loop does (ship-go: mdns/zeroconf.go:300-380); two at
// the same instant are the next test. The boxes are watched
// for 20 s instead of 5 minutes, and the loser does not dial again every
// 5 s: its attempt is held in the hello phase for the whole window.
func TestATC_TC_SPS_PROC_006_TwoRequestsInARow(t *testing.T) {
	t.Parallel()
	l := eebustest.NewSpsListener(t)
	z := []*eebustest.SpsRequester{eebustest.NewSpsRequester(t, l), eebustest.NewSpsRequester(t, l)}
	recs := []map[string]string{l.Request(t, z[0]), l.Request(t, z[1])}
	for i := range recs {
		l.Announce(fmt.Sprintf("devZ%d", i+1), spsPort, recs[i])
	}
	if got := l.Trusted(); len(got) != 1 || l.Trusts(recs[0]) == l.Trusts(recs[1]) {
		t.Fatalf("trusted %v, want exactly one", got)
	}
	winner, loser := z[0], z[1]
	if l.Trusts(recs[1]) {
		winner, loser = loser, winner
	}
	winner.Connect(l)
	spsNotConnected(t, l, loser, 20*time.Second)
	spsConnected(t, l, winner)
	if winner.Disconnects() != 0 || len(l.Trusted()) != 1 {
		t.Errorf("the accepted box was disconnected %d times, trusted %v", winner.Disconnects(), l.Trusted())
	}
}

// Two valid requests evaluated at the same instant: exactly one is accepted
// (TS-SPS §4.4.6). ship-go v0.7.0-sukramj.1 accepted both in some rounds; the
// fork evaluates one at a time since v0.7.0-sukramj.2 (notes/upstream-findings.md, B4).
//
// "two_deliveries" is a provider that delivers on two goroutines, which the
// pinned ones do not. "reactivated" is what the hub does itself: when the
// trusted unit is removed, StartListening evaluates the records still
// announced on its own goroutine (pairing/listener.go:95-105) while the
// provider delivers the next one.
func TestATC_TC_SPS_PROC_006_SameInstant(t *testing.T) {
	t.Parallel()
	const rounds = 50
	for _, tc := range []struct {
		name    string
		deliver func(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester, a, b map[string]string)
	}{
		{"two_deliveries", func(_ *testing.T, l *eebustest.SpsListener, _ *eebustest.SpsRequester, a, b map[string]string) {
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Go(func() { <-start; l.Announce("a", spsPort, a) })
			wg.Go(func() { <-start; l.Announce("b", spsPort, b) })
			close(start)
			wg.Wait()
		}},
		{"reactivated", func(t *testing.T, l *eebustest.SpsListener, z *eebustest.SpsRequester, a, b map[string]string) {
			t.Helper()
			spsAccepted(t, l, z, "old", spsPort, l.Request(t, z))
			l.Withdraw("old")
			l.Announce("a", spsPort, a) // not evaluated: a unit is trusted
			l.Remove(z)
			l.Announce("b", spsPort, b)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			accepted, trusted := 0, 0 // rounds with both requests
			for range rounds {
				l := eebustest.NewSpsListener(t)
				z := eebustest.NewSpsRequester(t, l)
				// Two boxes that only announce.
				a, b := l.Request(t, z), l.Request(t, z)
				for i, rec := range []map[string]string{a, b} {
					rec["trustId"] = fmt.Sprintf("Demo-devZ-%d", i)
					rec["trustPar"] = strings.Repeat(fmt.Sprint(i+1), 64)
					l.Sign(t, rec)
				}
				tc.deliver(t, l, z, a, b)
				eventually(t, shipWithin, "one of the two requests is accepted", func() bool { return l.Trusts(a) || l.Trusts(b) })
				time.Sleep(20 * time.Millisecond) // the other evaluation, if one runs
				n := 0
				for _, id := range l.Trusted() {
					if id.ShipID != z.ShipID() {
						n++
					}
				}
				if n > 1 {
					accepted++
				}
				if l.Trusts(a) && l.Trusts(b) {
					trusted++
				}
				l.Stop()
				z.Stop()
			}
			if accepted > 0 || trusted > 0 {
				t.Errorf("both requests accepted in %d of %d rounds, both units trusted afterwards in %d", accepted, rounds, trusted)
			}
		})
	}
}

// TS-SPS §4.5.1: after an accepted request the listener dials a box that
// does not dial itself (run 1) and accepts the dial of one that does (run
// 2). DUT is the pinned ship-go hub, not the bridge service. In run 2 the
// box's SHIP service is not announced, so the connection is the box's.
//
// Not covered: a SHIP service announced right after the request; a report
// of the older state may then cancel the dial (hub/hub_mdns.go:124-144),
// seen in 1 of 300 rounds. The box is announced first here.
//
// "ours_box_dials_first" goes beyond the test case: the box waits in the hello
// phase when its request is accepted. ship-go v0.7.0-sukramj.1 left it there
// (notes/upstream-findings.md, B3).
func TestATC_TC_SPS_TRUST_001_ConnectionAfterRequest(t *testing.T) {
	t.Parallel()
	t.Run("run1_listener_dials", func(t *testing.T) {
		t.Parallel()
		l := eebustest.NewSpsListener(t)
		z := eebustest.NewSpsRequester(t, l)
		l.AnnounceShip(z)
		spsAccepted(t, l, z, "devZ", spsPort, l.Request(t, z))
		spsConnected(t, l, z)
	})
	t.Run("run2_box_dials", func(t *testing.T) {
		t.Parallel()
		l := eebustest.NewSpsListener(t)
		z := eebustest.NewSpsRequester(t, l)
		spsAccepted(t, l, z, "devZ", spsPort, l.Request(t, z))
		z.Connect(l)
		spsConnected(t, l, z)
	})
	t.Run("ours_box_dials_first", func(t *testing.T) {
		t.Parallel()
		l := eebustest.NewSpsListener(t)
		z := eebustest.NewSpsRequester(t, l)
		z.Connect(l)
		spsEventually(t, l, z, "the box's connection attempt", func() bool { return l.Attempted(z) })
		spsAccepted(t, l, z, "devZ", spsPort, l.Request(t, z))
		spsConnected(t, l, z)
	})
}

// TS-SPS §5.1: the listener announces no pairing service, here over a whole
// pairing. DUT is the pinned ship-go hub, not the bridge service; that the
// bridge runs the hub as a listener is held in cmd/eebus2mqtt.
func TestATC_TC_SPS_PARA_001_AnnouncesNoPairingService(t *testing.T) {
	t.Parallel()
	l := eebustest.NewSpsListener(t)
	z := eebustest.NewSpsRequester(t, l)
	l.AnnounceShip(z)
	spsAccepted(t, l, z, "devZ", spsPort, l.Request(t, z))
	spsConnected(t, l, z)
	l.Untrust(t, z)
	ship := 0
	for _, a := range l.Announced() {
		if a.Type == eebustest.SpsShipService {
			ship++
			continue
		}
		t.Errorf("announced %+v", a)
	}
	if ship == 0 {
		t.Error("the SHIP service was not announced: the announcements were not recorded")
	}
}

// TS-SPS §5.4: nothing connects to the SRV port of the pairing record while
// the request is accepted, the box connected on its SHIP port, and for 5 s
// after. DUT is the pinned ship-go hub, not the bridge service.
func TestATC_TC_SPS_PARA_004_PairingPortUntouched(t *testing.T) {
	t.Parallel()
	var lc net.ListenConfig
	srv, err := lc.Listen(t.Context(), "tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	var hits atomic.Int32
	go func() {
		for {
			c, err := srv.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			_ = c.Close()
		}
	}()
	addr, ok := srv.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v", srv.Addr())
	}

	l := eebustest.NewSpsListener(t)
	z := eebustest.NewSpsRequester(t, l)
	l.AnnounceShip(z)
	spsAccepted(t, l, z, "devZ", addr.Port, l.Request(t, z))
	spsConnected(t, l, z)
	never(t, spsQuiet, "a connection to the pairing port", func() bool { return hits.Load() != 0 })

	// The port does count connections.
	c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", addr.Port))
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	eventually(t, shipWithin, "our own connection is counted", func() bool { return hits.Load() == 1 })
}
