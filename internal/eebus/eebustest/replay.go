// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/enbility/ship-go/ship"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// Recorder keeps the messages of a pipe as spine records of the trace
// format (notes/s11-guard-spec.md §6.2): recv for box → bridge, send for
// bridge → box, both under the box's SKI.
type Recorder struct {
	now func() time.Time
	ski string

	mu      sync.Mutex
	records []trace.Record
}

// NewRecorder returns a recorder that holds its header record. now is the
// rig's clock, boxSKI the SKI of the peer.
func NewRecorder(now func() time.Time, boxSKI string) *Recorder {
	return &Recorder{now: now, ski: boxSKI, records: []trace.Record{{
		T: now(), N: 1, K: trace.KindHeader, V: trace.FormatVersion, App: "eebustest",
	}}}
}

func (r *Recorder) add(kind string, msg []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, trace.Record{
		T: r.now(), N: uint64(len(r.records) + 1), K: kind, SKI: r.ski, Spine: string(msg),
	})
}

// Records are the records so far.
func (r *Recorder) Records() []trace.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.records)
}

// ReplayWait bounds every wait of a replay for the bridge.
const ReplayWait = 5 * time.Second

// repeatWait is how long a replay waits for a repetition of a request the
// bridge has already sent. How often an identical read or call repeats
// depends on timing: the library sends no read while the same one is
// unanswered (spine-go v0.8.0: spine/send.go:156-168), and LPC and LPP both
// ask for the heartbeat subscription unless one finds the other's. The
// answer is then handed over for the last one sent.
const repeatWait = 200 * time.Millisecond

// ReplayOptions configure Replay.
type ReplayOptions struct {
	Local   spineapi.DeviceLocalInterface // the bridge
	Clock   *Clock                        // the controller's clock
	Records []trace.Record                // of one connection

	// NextDeadline and Step drive the timer rules between two records (the
	// machine's NextDeadline and Controller.Step); nil: none.
	NextDeadline func(now time.Time) (time.Time, bool)
	Step         func(now time.Time)

	// AfterDeadline is called after a timer step at at, AfterRecord after
	// the n-th record (counted from 1) was fed and answered; both may be nil.
	AfterDeadline func(at time.Time) error
	AfterRecord   func(n int) error
}

// Replay feeds the recv records of one connection to the bridge as SHIP
// would (notes/s11-guard-spec.md §6): it sets the clock to the record's
// time, stepping the timer rules on the way, waits for the request a
// recorded answer refers to and rewrites the reference to this run's
// message counter. It refuses a trace with a gap or a withheld message, and
// fails when the bridge refuses what it accepted in the recording.
func Replay(o ReplayOptions) error {
	payloads, err := replayable(o.Records)
	if err != nil {
		return err
	}
	m, err := newReferenceMap(o.Records, payloads)
	if err != nil {
		return err
	}
	ski := ""
	for i := range o.Records {
		if payloads[i] != nil && ski == "" {
			ski = o.Records[i].SKI
		}
	}
	if ski == "" {
		return errors.New("replay: no message in the trace")
	}
	o.Clock.Set(o.Records[0].T)
	live := &liveWriter{refs: m, signal: make(chan struct{}, 1)}
	reader := o.Local.SetupRemoteDevice(ski, live)
	defer o.Local.RemoveRemoteDeviceConnection(ski)

	for i := range o.Records {
		rec := &o.Records[i]
		if payloads[i] == nil || rec.K != trace.KindRecv {
			continue
		}
		if err := o.advance(rec.T); err != nil {
			return err
		}
		msg, err := live.rewrite(payloads[i])
		if err != nil {
			return fmt.Errorf("replay: record %d: %w", i+1, err)
		}
		reader.HandleShipPayloadMessage(msg)
		if err := live.answered(payloads[i]); err != nil {
			return fmt.Errorf("replay: record %d: %w", i+1, err)
		}
		if err := settle(); err != nil {
			return fmt.Errorf("replay: record %d: %w", i+1, err)
		}
		if o.AfterRecord != nil {
			if err := o.AfterRecord(i + 1); err != nil {
				return err
			}
		}
	}
	return nil
}

// eventHandler marks, in a stack dump, a goroutine the library started for
// an event handler (spine-go v0.8.0: spine/events.go, Publish).
var eventHandler = []byte("created by github.com/enbility/spine-go/spine.(*events).Publish")

// settle waits until no event handler of the library runs. LPC and LPP both
// handle one heartbeat, each on its own goroutine and with the clock's time:
// moved on too early, the clock would date the second one wrong.
func settle() error { return ended(eventHandler) }

// sendsRequest marks a goroutine that sends a request; see latency.
var sendsRequest = []byte("spine.(*Sender).Request(")

// ended waits until no goroutine's stack holds mark.
func ended(mark []byte) error {
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(ReplayWait); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		n := runtime.Stack(buf, true)
		for n == len(buf) {
			buf = make([]byte, 2*len(buf))
			n = runtime.Stack(buf, true)
		}
		if !bytes.Contains(buf[:n], mark) {
			return nil
		}
	}
	return fmt.Errorf("%q did not end within %s", mark, ReplayWait)
}

// advance moves the clock to t and steps every deadline on the way.
func (o *ReplayOptions) advance(t time.Time) error {
	for o.NextDeadline != nil && o.Step != nil {
		now := o.Clock.Now()
		at, ok := o.NextDeadline(now)
		if !ok || at.After(t) {
			break
		}
		if at.After(now) {
			o.Clock.Set(at)
		}
		o.Step(o.Clock.Now())
		if o.AfterDeadline != nil {
			if err := o.AfterDeadline(at); err != nil {
				return err
			}
		}
		if next, ok := o.NextDeadline(o.Clock.Now()); ok && !next.After(at) {
			return fmt.Errorf("replay: the deadline %s does not pass", at.Format(time.RFC3339))
		}
	}
	if t.After(o.Clock.Now()) {
		o.Clock.Set(t)
	}
	return nil
}

// replayable is the SPINE payload per record, nil for a record without one.
// A gap and a withheld message end the replay before it starts.
func replayable(records []trace.Record) ([][]byte, error) {
	if len(records) == 0 {
		return nil, errors.New("replay: empty trace")
	}
	out := make([][]byte, len(records))
	for i := range records {
		rec := &records[i]
		switch {
		case rec.K == trace.KindGap:
			return nil, fmt.Errorf("replay: record %d is a gap of %d lost records", i+1, rec.Lost)
		case rec.K != trace.KindRecv && rec.K != trace.KindSend:
			continue
		case rec.Redacted != "":
			return nil, fmt.Errorf("replay: record %d was withheld (%s)", i+1, rec.Redacted)
		}
		b, spine, ok := rec.Payload()
		if !ok {
			return nil, fmt.Errorf("replay: record %d has no content", i+1)
		}
		if !spine {
			if b, ok = shipPayload(b); !ok {
				continue // a SHIP message without SPINE data
			}
		}
		out[i] = b
	}
	return out, nil
}

// shipPayload is the SPINE payload of a SHIP data message without its type
// byte (ship-go v0.7.0: ship/connection_messaging.go:26-42).
func shipPayload(msg []byte) ([]byte, bool) {
	var d struct {
		Data struct {
			Payload json.RawMessage `json:"payload"`
		} `json:"data"`
	}
	if json.Unmarshal(ship.JsonFromEEBUSJson(bytes.Clone(msg)), &d) != nil || len(d.Data.Payload) == 0 {
		return nil, false
	}
	return d.Data.Payload, true
}

// header is what the replayer reads of a datagram.
type header struct {
	Datagram struct {
		Header struct {
			Source     json.RawMessage `json:"addressSource"`
			Dest       json.RawMessage `json:"addressDestination"`
			Counter    *uint64         `json:"msgCounter"`
			Reference  *uint64         `json:"msgCounterReference"`
			Classifier string          `json:"cmdClassifier"`
		} `json:"header"`
		Payload struct {
			Cmd []map[string]json.RawMessage `json:"cmd"`
		} `json:"payload"`
	} `json:"datagram"`
}

func parseHeader(msg []byte) (header, error) {
	var h header
	if err := json.Unmarshal(msg, &h); err != nil {
		return h, fmt.Errorf("no datagram: %w", err)
	}
	return h, nil
}

// requestKey names a request independently of its counter: classifier,
// entity and feature of both ends, the functions; for a read and a call the
// content too, without device addresses, so that two calls of the same
// function are told apart.
func (h *header) requestKey() string {
	address := func(raw json.RawMessage) string {
		var a struct {
			Entity  []uint `json:"entity"`
			Feature *uint  `json:"feature"`
		}
		if json.Unmarshal(raw, &a) != nil || a.Feature == nil {
			return "?"
		}
		return fmt.Sprintf("%v:%d", a.Entity, *a.Feature)
	}
	hd := &h.Datagram.Header
	var cmds []string
	for _, cmd := range h.Datagram.Payload.Cmd {
		for name, raw := range cmd {
			if hd.Classifier == "read" || hd.Classifier == "call" {
				name += " " + withoutDevice(raw)
			}
			cmds = append(cmds, name)
		}
	}
	sort.Strings(cmds)
	return hd.Classifier + " " + address(hd.Source) + " → " + address(hd.Dest) + " " + strings.Join(cmds, ", ")
}

func withoutDevice(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	var strip func(any)
	strip = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			delete(v, "device")
			for _, e := range v {
				strip(e)
			}
		case []any:
			for _, e := range v {
				strip(e)
			}
		}
	}
	strip(v)
	b, err := json.Marshal(v)
	if err != nil {
		return string(raw)
	}
	return string(b)
}

// request is a request by its key and its occurrence, from 1.
type request struct {
	key string
	n   int
}

// answer is what the bridge sent with a reference: the error number of a
// result, 0 for a reply.
type answer struct{ errorNumber uint64 }

func answerOf(h *header) answer {
	for _, cmd := range h.Datagram.Payload.Cmd {
		var r struct {
			ErrorNumber uint64 `json:"errorNumber"`
		}
		if raw, ok := cmd["resultData"]; ok && json.Unmarshal(raw, &r) == nil {
			return answer{r.ErrorNumber}
		}
	}
	return answer{}
}

// referenceMap is what the send records say: which request a counter named,
// and how each message of the peer was answered.
type referenceMap struct {
	requests map[uint64]request
	answers  map[uint64]answer
}

func newReferenceMap(records []trace.Record, payloads [][]byte) (*referenceMap, error) {
	m := &referenceMap{requests: map[uint64]request{}, answers: map[uint64]answer{}}
	seen := map[string]int{}
	for i := range records {
		if records[i].K != trace.KindSend || payloads[i] == nil {
			continue
		}
		h, err := parseHeader(payloads[i])
		if err != nil {
			return nil, fmt.Errorf("replay: record %d: %w", i+1, err)
		}
		hd := &h.Datagram.Header
		if hd.Reference != nil {
			m.answers[*hd.Reference] = answerOf(&h)
		}
		if hd.Counter != nil {
			key := h.requestKey()
			seen[key]++
			m.requests[*hd.Counter] = request{key, seen[key]}
		}
	}
	return m, nil
}

// liveWriter takes what the replayed bridge sends.
type liveWriter struct {
	refs   *referenceMap
	signal chan struct{}

	mu       sync.Mutex
	counters map[string][]uint64
	answers  map[uint64]answer
}

// WriteShipMessageWithPayload notes the message's counter and reference.
func (w *liveWriter) WriteShipMessageWithPayload(msg []byte) {
	h, err := parseHeader(msg)
	if err != nil {
		return
	}
	w.mu.Lock()
	if w.counters == nil {
		w.counters, w.answers = map[string][]uint64{}, map[uint64]answer{}
	}
	if c := h.Datagram.Header.Counter; c != nil {
		key := h.requestKey()
		w.counters[key] = append(w.counters[key], *c)
	}
	if ref := h.Datagram.Header.Reference; ref != nil {
		w.answers[*ref] = answerOf(&h)
	}
	w.mu.Unlock()
	select {
	case w.signal <- struct{}{}:
	default:
	}
}

// wait returns once cond holds, or false after limit. cond runs under
// the lock.
func (w *liveWriter) wait(limit time.Duration, cond func() bool) bool {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		w.mu.Lock()
		ok := cond()
		w.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-w.signal:
		case <-deadline.C:
			return false
		}
	}
}

// rewrite replaces the reference of a recorded message by this run's
// counter of the same request, waiting for the bridge to send it.
func (w *liveWriter) rewrite(msg []byte) ([]byte, error) {
	h, err := parseHeader(msg)
	if err != nil {
		return nil, err
	}
	ref := h.Datagram.Header.Reference
	if ref == nil {
		return msg, nil
	}
	req, ok := w.refs.requests[*ref]
	if !ok {
		return nil, fmt.Errorf("it answers message %d, which the trace does not have", *ref)
	}
	var counter uint64
	sent := func(n int) func() bool {
		return func() bool {
			c := w.counters[req.key]
			if len(c) < n {
				return false
			}
			counter = c[min(len(c), req.n)-1]
			return true
		}
	}
	repeated := req.n > 1 && (strings.HasPrefix(req.key, "read ") || strings.HasPrefix(req.key, "call "))
	switch {
	case repeated && w.wait(repeatWait, sent(req.n)), repeated && w.wait(ReplayWait, sent(1)):
	case !repeated && w.wait(ReplayWait, sent(req.n)):
	default:
		return nil, fmt.Errorf("the bridge did not send request %d of %q within %s", req.n, req.key, ReplayWait)
	}
	if err := ended(sendsRequest); err != nil {
		return nil, err
	}
	return RewriteReference(msg, counter)
}

// answered waits until the bridge answers msg, if the recording has an
// answer, and compares the error number.
func (w *liveWriter) answered(msg []byte) error {
	h, err := parseHeader(msg)
	if err != nil || h.Datagram.Header.Counter == nil {
		return err
	}
	want, ok := w.refs.answers[*h.Datagram.Header.Counter]
	if !ok {
		return nil
	}
	var got answer
	if !w.wait(ReplayWait, func() bool {
		var ok bool
		got, ok = w.answers[*h.Datagram.Header.Counter]
		return ok
	}) {
		return fmt.Errorf("the bridge did not answer %q within %s", h.requestKey(), ReplayWait)
	}
	if got != want {
		return fmt.Errorf("the bridge answered %q with error number %d, in the recording %d", h.requestKey(), got.errorNumber, want.errorNumber)
	}
	return nil
}

// RewriteReference replaces the msgCounterReference of a datagram. It edits
// the JSON tree, not model.Datagram, so elements the model does not know
// survive.
func RewriteReference(msg []byte, counter uint64) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(msg))
	dec.UseNumber()
	var tree map[string]any
	if err := dec.Decode(&tree); err != nil {
		return nil, fmt.Errorf("no datagram: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data after the datagram")
	}
	datagram, _ := tree["datagram"].(map[string]any)
	hd, _ := datagram["header"].(map[string]any)
	if _, ok := hd["msgCounterReference"]; !ok {
		return nil, errors.New("no message counter reference")
	}
	hd["msgCounterReference"] = model.MsgCounterType(counter)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(tree); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
