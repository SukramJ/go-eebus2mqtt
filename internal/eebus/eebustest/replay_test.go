// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

func datagram(classifier string, counter, reference int, cmd string) string {
	ref := ""
	if reference != 0 {
		ref = fmt.Sprintf(`"msgCounterReference":%d,`, reference)
	}
	return fmt.Sprintf(`{"datagram":{"header":{"addressSource":{"device":"d:_i:a","entity":[1],"feature":1},`+
		`"addressDestination":{"device":"d:_i:b","entity":[1],"feature":2},"msgCounter":%d,%s"cmdClassifier":%q},`+
		`"payload":{"cmd":[%s]}}}`, counter, ref, classifier, cmd)
}

func message(kind, msg string) trace.Record {
	return trace.Record{K: kind, SKI: "00", Spine: msg}
}

func payloadsOf(t *testing.T, records []trace.Record) [][]byte {
	t.Helper()
	p, err := replayable(records)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A recorded answer is given the counter the bridge used in this run, by
// the request's kind and occurrence, and keeps what the model does not know.
// Bite: rewrite through model.Datagram.
func TestReplay_ReferenceMap(t *testing.T) {
	t.Parallel()
	limits, heartbeat := `{"loadControlLimitListData":{}}`, `{"deviceDiagnosisHeartbeatData":{}}`
	records := []trace.Record{
		message(trace.KindSend, datagram("write", 10, 0, limits)),
		message(trace.KindSend, datagram("read", 11, 0, heartbeat)),
		message(trace.KindSend, datagram("write", 12, 0, limits)),
	}
	refs, err := newReferenceMap(records, payloadsOf(t, records))
	if err != nil {
		t.Fatal(err)
	}
	w := &liveWriter{refs: refs, signal: make(chan struct{}, 1)}
	// this run numbers differently and sends the read last
	for _, m := range []string{datagram("write", 21, 0, limits), datagram("write", 22, 0, limits), datagram("read", 23, 0, heartbeat)} {
		w.WriteShipMessageWithPayload([]byte(m))
	}
	for recorded, want := range map[int]string{10: "21", 11: "23", 12: "22"} {
		got, err := w.rewrite([]byte(datagram("result", 99, recorded, `{"resultData":{"errorNumber":0},"vendorElement":{"x":1.50}}`)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), `"msgCounterReference":`+want+`}`) && !strings.Contains(string(got), `"msgCounterReference":`+want+`,`) {
			t.Errorf("answer to %d: %s, want reference %s", recorded, got, want)
		}
		if !strings.Contains(string(got), `"vendorElement":{"x":1.50}`) {
			t.Errorf("an element the model does not know is lost: %s", got)
		}
	}
	if _, err := w.rewrite([]byte(datagram("result", 99, 77, ""))); err == nil || !strings.Contains(err.Error(), "message 77") {
		t.Errorf("an answer to a message the trace lacks: %v", err)
	}
}

// A result error the recording did not have ends the replay.
func TestReplay_RefusalIsAnError(t *testing.T) {
	t.Parallel()
	write := datagram("write", 5, 0, `{"loadControlLimitListData":{}}`)
	records := []trace.Record{message(trace.KindSend, datagram("result", 1, 5, `{"resultData":{"errorNumber":0}}`))}
	refs, err := newReferenceMap(records, payloadsOf(t, records))
	if err != nil {
		t.Fatal(err)
	}
	for number, wantErr := range map[int]bool{0: false, 7: true} {
		w := &liveWriter{refs: refs, signal: make(chan struct{}, 1)}
		w.WriteShipMessageWithPayload([]byte(datagram("result", 2, 5, fmt.Sprintf(`{"resultData":{"errorNumber":%d}}`, number))))
		if err := w.answered([]byte(write)); (err != nil) != wantErr {
			t.Errorf("error number %d: %v", number, err)
		}
	}
}

// A trace that lacks a message is not replayed at all.
// Bite: drop the refusal in replayable.
func TestReplay_RefusesGapAndRedacted(t *testing.T) {
	t.Parallel()
	good := message(trace.KindRecv, datagram("notify", 1, 0, `{"deviceDiagnosisHeartbeatData":{}}`))
	redacted := trace.Record{K: trace.KindRecv, SKI: "00", Redacted: "pin"}
	for name, tc := range map[string]struct {
		records []trace.Record
		want    string
	}{
		"gap":      {[]trace.Record{good, {K: trace.KindGap, Lost: 3}, good}, "record 2 is a gap of 3"},
		"redacted": {[]trace.Record{good, redacted}, "record 2 was withheld"},
		"empty":    {nil, "empty trace"},
	} {
		err := Replay(ReplayOptions{Records: tc.records, Clock: NewClock(time.Time{})})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}
