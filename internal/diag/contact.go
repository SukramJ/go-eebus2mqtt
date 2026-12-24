// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

const (
	// contactGrace is how long the box may be away before a report is cut:
	// as long as the state machine waits for a heartbeat.
	contactGrace = cs.HeartbeatTimeout
	// contactHistory is the log before the trouble began that a report
	// starts with.
	contactHistory = time.Minute
	contactEvery   = 5 * time.Second
)

// Contact cuts the connection reports: one when the box is first in
// contact, and one per outage for each kind of trouble that lasts
// contactGrace. It only reads.
type Contact struct {
	Store    *diagreport.Store
	Source   Source
	Trust    Trust
	Cfg      *config.Config
	Identity *identity.Identity
	Now      func() time.Time

	paired    bool
	connected bool
	since     time.Time // of the pairing, connect or disconnect
	seen      bool      // the box was connected since the pairing
	greeted   bool      // the first contact is reported
	reported  map[error]bool
}

// Run watches until ctx ends.
func (c *Contact) Run(ctx context.Context) {
	t := time.NewTicker(contactEvery)
	defer t.Stop()
	for {
		c.step(c.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Contact) step(now time.Time) {
	if !c.Trust.Paired() {
		c.paired, c.connected, c.seen, c.greeted, c.reported = false, false, false, false, nil
		return
	}
	box, st := c.Source.Box(), c.Source.Status(cs.LPC)
	if !c.paired || box.Connected != c.connected {
		c.paired, c.connected, c.since = true, box.Connected, now
	}
	c.seen = c.seen || box.Connected

	quiet := c.since // since when the box says nothing
	trouble := ErrNeverConnected
	switch {
	case box.Connected:
		trouble = ErrNoHeartbeat
		if st.Heartbeat.After(quiet) {
			quiet = st.Heartbeat
			if now.Sub(quiet) < contactGrace {
				c.reported = nil
				if !c.greeted {
					c.greeted = true
					c.report(now, now, "start", box, nil)
				}
				return
			}
		}
	case c.seen:
		trouble = ErrOffline
	}
	if now.Sub(quiet) < contactGrace || c.reported[trouble] {
		return
	}
	if c.reported == nil {
		c.reported = map[error]bool{}
	}
	c.reported[trouble] = true
	trigger := "offline"
	if !c.greeted {
		trigger = "start"
	}
	c.report(now, quiet, trigger, box, fmt.Errorf("%w since %s", trouble, quiet.UTC().Format(time.RFC3339)))
}

func (c *Contact) report(now, since time.Time, trigger string, box eebus.BoxState, err error) {
	subject := box.SKI
	if t := c.Trust.Trusted(); subject == "" && len(t) == 1 {
		subject = t[0].SKI
	}
	rec := c.Store.Begin(diagreport.KindConnection, diagreport.Begin{
		Subject: subject, Model: strings.TrimSpace(box.Brand + " " + box.Model), Trigger: trigger,
		// The libraries' records do not name the box: take every record.
		Global: true, History: now.Sub(since) + contactHistory,
	})
	IdentifyConfig(rec, c.Cfg)
	IdentifyPeers(rec, c.Identity, c.Trust)
	rec.Identify("device", box.SKI, box.ShipID, box.Serial)
	rec.Section(c.section(now))
	rec.Finish(err)
}

// section is the state of the box and of both use cases.
func (c *Contact) section(now time.Time) diagreport.Section {
	v := NewView(now, Inputs{Source: c.Source})
	s := diagreport.Section{Source: "bridge", Title: "Control box and use cases"}
	add := func(k, val string) { s.Attrs = append(s.Attrs, diagreport.Attr{Key: k, Value: val}) }
	add("connected", strconv.FormatBool(v.Box.Connected))
	add("trusted_boxes", strconv.Itoa(len(c.Trust.Trusted())))
	add("pending_boxes", strconv.Itoa(len(c.Trust.Pending())))
	for _, uc := range v.Box.UseCases {
		add("box.capability", uc)
	}
	if !v.Heartbeat.Last.IsZero() {
		add("heartbeat_age", now.Sub(v.Heartbeat.Last).Round(time.Second).String())
	}
	for i := range v.UseCases {
		uc := &v.UseCases[i]
		add(uc.Kind+".state", uc.State)
		if uc.EffectiveW != nil {
			add(uc.Kind+".effective_w", strconv.FormatFloat(float64(*uc.EffectiveW), 'f', -1, 64))
		}
	}
	return s
}
