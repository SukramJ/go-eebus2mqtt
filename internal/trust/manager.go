// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trust

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	shipapi "github.com/enbility/ship-go/api"
)

// Service is the part of the eeBUS service the manager drives
// (eebus-go v0.8.0: api/api.go:82-94).
type Service interface {
	RegisterRemoteService(id shipapi.ServiceIdentity)
	UnregisterRemoteService(id shipapi.ServiceIdentity)
	CancelPairing(id shipapi.ServiceIdentity)
	// PairingDetailFor is the hub's current pairing state of a service
	// (eebus-go v0.8.0: api/api.go:52; ship-go: hub/hub_pairing.go:35-53).
	PairingDetailFor(id shipapi.ServiceIdentity) *shipapi.ConnectionStateDetail
}

// Trusted is one trusted box as the pairing page lists it.
type Trusted struct {
	SKI, ShipID, IPv4 string
	Source            string
	Added             time.Time // zero for the configured one
	Removable         bool      // false for REMOTE_SKI
}

// Pending is a pairing request waiting for accept or deny.
type Pending struct {
	Identity  shipapi.ServiceIdentity
	FirstSeen time.Time
	Brand     string
	Model     string
}

// ErrUnknown is returned for an action on a SKI that is not pending or
// not stored.
var ErrUnknown = errors.New("trust: unknown identity")

// Manager keeps the trust store and the running service in step and is the
// eeBUS service reader. Every action of a user persists first and then acts; a
// failed save fails the action. What the library has already done stays in
// force and is saved again (saveFailed). No pending request is ever trusted without Accept.
type Manager struct {
	store      *Store
	configured shipapi.ServiceIdentity // REMOTE_SKI; SKI "" when unset
	log        *slog.Logger
	now        func() time.Time
	mu         sync.Mutex
	svc        Service
	pending    map[string]Pending
	mdns       map[string]shipapi.RemoteMdnsService // by SKI
	onChange   []func()
	retry      *time.Timer // the next attempt to save, nil when none is due
	retryEvery time.Duration
	unsaved    time.Time // since when a save is owed
}

var _ eebusapi.ServiceReaderInterface = (*Manager)(nil)

// saveRetry is the pause between two attempts to save what the library has
// already done, as the failsafe values' saver keeps.
const saveRetry = 30 * time.Second

// NewManager builds the manager over an opened store. remoteSKI/remoteIP
// are REMOTE_SKI/REMOTE_IP: trusted by configuration, never stored.
func NewManager(store *Store, remoteSKI, remoteIP string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	m := &Manager{store: store, log: log, now: time.Now, retryEvery: saveRetry, pending: map[string]Pending{}, mdns: map[string]shipapi.RemoteMdnsService{}}
	if remoteSKI != "" {
		m.configured = shipapi.ServiceIdentity{SKI: strings.ToLower(remoteSKI), IPv4: remoteIP}
	}
	return m
}

// Attach connects the service and registers every trusted identity — call
// it after the service's Setup and before Start (evcc f8b532c8a:
// server/eebus/eebus.go:345-355).
func (m *Manager) Attach(svc Service) {
	m.mu.Lock()
	m.svc = svc
	m.mu.Unlock()
	if m.configured.SKI != "" {
		svc.RegisterRemoteService(m.configured)
	}
	for _, e := range m.store.Identities() {
		svc.RegisterRemoteService(e.ServiceIdentity)
	}
}

// OnChange registers a callback run after trust or pending changed.
func (m *Manager) OnChange(f func()) {
	m.mu.Lock()
	m.onChange = append(m.onChange, f)
	m.mu.Unlock()
}

func (m *Manager) changed() {
	m.mu.Lock()
	fs := slices.Clone(m.onChange)
	m.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

func (m *Manager) service() Service {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.svc
}

// Paired reports whether at least one box is trusted (cs/paired).
func (m *Manager) Paired() bool {
	return m.configured.SKI != "" || len(m.store.Identities()) > 0
}

// Trusted lists the configured and the stored boxes.
func (m *Manager) Trusted() []Trusted {
	var out []Trusted
	if m.configured.SKI != "" {
		out = append(out, Trusted{SKI: m.configured.SKI, IPv4: m.configured.IPv4, Source: SourceConfigured})
	}
	for _, e := range m.store.Identities() {
		out = append(out, Trusted{SKI: e.SKI, ShipID: e.ShipID, IPv4: e.IPv4, Source: e.Source, Added: e.Added, Removable: true})
	}
	return out
}

// TrustedSKIs lists the SKIs of every trusted box with a known SKI.
func (m *Manager) TrustedSKIs() []string {
	var out []string
	for _, t := range m.Trusted() {
		if t.SKI != "" && !slices.Contains(out, t.SKI) {
			out = append(out, t.SKI)
		}
	}
	return out
}

// Pending lists the waiting pairing requests, oldest first.
func (m *Manager) Pending() []Pending {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Pending, 0, len(m.pending))
	for k := range m.pending {
		out = append(out, m.pending[k])
	}
	slices.SortFunc(out, func(a, b Pending) int { return a.FirstSeen.Compare(b.FirstSeen) })
	return out
}

// Add trusts a SKI typed on the pairing page.
func (m *Manager) Add(ski, ipv4 string) error {
	ski = strings.ToLower(strings.TrimSpace(ski))
	if !validSKI(ski) {
		return fmt.Errorf("trust: %q is not a SKI (40 hex digits)", ski)
	}
	id := shipapi.ServiceIdentity{SKI: ski, IPv4: strings.TrimSpace(ipv4)}
	if err := m.store.Upsert(Entry{ServiceIdentity: id, Source: SourceManual, Added: m.now()}); err != nil {
		return err
	}
	m.dropPending(ski)
	if svc := m.service(); svc != nil {
		svc.RegisterRemoteService(id) // also approves a pending handshake (ship-go: hub/hub_pairing.go:117-170)
	}
	m.changed()
	return nil
}

// Accept trusts a pending request.
func (m *Manager) Accept(ski string) error {
	p, ok := m.takePending(ski, false)
	if !ok {
		return ErrUnknown
	}
	if err := m.store.Upsert(Entry{ServiceIdentity: p.Identity, Source: SourceAccepted, Added: m.now()}); err != nil {
		return err
	}
	m.dropPending(p.Identity.SKI)
	if svc := m.service(); svc != nil {
		svc.RegisterRemoteService(p.Identity)
	}
	m.changed()
	return nil
}

// Deny aborts a pending request (ship-go: hub/hub_pairing.go:232-247).
func (m *Manager) Deny(ski string) error {
	p, ok := m.takePending(ski, true)
	if !ok {
		return ErrUnknown
	}
	if svc := m.service(); svc != nil {
		svc.CancelPairing(p.Identity)
	}
	m.changed()
	return nil
}

// Remove untrusts a stored box and closes its connection
// (ship-go: hub/hub_pairing.go:188-216). shipID names a box that has no SKI
// yet; either may be empty. REMOTE_SKI cannot be removed here.
func (m *Manager) Remove(ski, shipID string) error {
	ski = strings.ToLower(strings.TrimSpace(ski))
	if ski != "" && ski == m.configured.SKI {
		return errors.New("trust: REMOTE_SKI is configuration; remove it from the configuration")
	}
	removed, err := m.store.Remove(shipapi.ServiceIdentity{SKI: ski, ShipID: shipID})
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		return ErrUnknown
	}
	if svc := m.service(); svc != nil {
		for _, e := range removed {
			svc.UnregisterRemoteService(e.ServiceIdentity)
		}
	}
	m.changed()
	return nil
}

func (m *Manager) takePending(ski string, remove bool) (Pending, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ski = strings.ToLower(strings.TrimSpace(ski))
	p, ok := m.pending[ski]
	if ok && remove {
		delete(m.pending, ski)
	}
	return p, ok
}

func (m *Manager) dropPending(ski string) {
	m.mu.Lock()
	delete(m.pending, strings.ToLower(ski))
	m.mu.Unlock()
}

func validSKI(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// --- eebusapi.ServiceReaderInterface ---

// RemoteServiceConnected implements the service reader. The identity is the one
// the handshake has proven (ship-go: hub/hub_shipconnection.go,
// HandleShipHandshakeStateUpdate); a box of the Pairing Service gets its SKI
// here, as ServiceUpdated comes only for a SHIP id that was not known
// (ship/hs_access.go).
func (m *Manager) RemoteServiceConnected(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity) {
	m.log.Info("eebus.remote_connected", slog.String("ski", id.SKI), slog.String("ship_id", id.ShipID))
	m.learn(id)
}

func (m *Manager) learn(id shipapi.ServiceIdentity) {
	changed, err := m.store.Learn(id)
	if err != nil {
		m.saveFailed(err)
	}
	if changed {
		m.changed()
	}
}

// saveFailed reports the failed save of a change that is in force and has it
// tried again.
func (m *Manager) saveFailed(err error) {
	m.log.Error("trust.save_failed", slog.String("err", err.Error()),
		slog.String("hint", "the change is in force and is saved as soon as the disk takes it; a restart before that loses it"))
	m.scheduleRetry()
}

func (m *Manager) scheduleRetry() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unsaved.IsZero() {
		m.unsaved = m.now()
	}
	if m.retry == nil {
		m.retry = time.AfterFunc(m.retryEvery, m.retrySave)
	}
}

func (m *Manager) retrySave() {
	m.mu.Lock()
	m.retry = nil
	m.mu.Unlock()
	if m.store.Flush() != nil {
		m.scheduleRetry()
		return
	}
	m.mu.Lock()
	m.unsaved = time.Time{}
	m.mu.Unlock()
	m.log.Info("trust.saved")
	m.changed()
}

// Close makes the last attempt to save.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.retry != nil {
		m.retry.Stop()
	}
	m.mu.Unlock()
	if err := m.store.Flush(); err != nil {
		m.log.Error("trust.save_failed", slog.String("err", err.Error()),
			slog.String("hint", "the control box may have to be paired again after the next start"))
	}
}

// RemoteServiceDisconnected implements the service reader; a pending
// request of that SKI ends.
func (m *Manager) RemoteServiceDisconnected(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity) {
	m.log.Info("eebus.remote_disconnected", slog.String("ski", id.SKI))
	if _, ok := m.takePending(id.SKI, true); ok {
		m.changed()
	}
}

// VisibleRemoteMdnsServicesUpdated implements the service reader: brand
// and model for the pending list.
func (m *Manager) VisibleRemoteMdnsServicesUpdated(_ eebusapi.ServiceInterface, entries []shipapi.RemoteMdnsService) {
	m.mu.Lock()
	m.mdns = map[string]shipapi.RemoteMdnsService{}
	for i := range entries {
		m.mdns[strings.ToLower(entries[i].Ski)] = entries[i]
	}
	m.mu.Unlock()
	m.log.Debug("eebus.mdns_visible", slog.Int("services", len(entries)))
}

// ServiceUpdated implements the service reader: a stored identity learns
// its SHIP id or SKI after the handshake (evcc: server/eebus/eebus.go:665-672).
func (m *Manager) ServiceUpdated(id shipapi.ServiceIdentity) { m.learn(id) }

// terminal reports whether a pairing state ends a waiting request.
// ship-go maps a hello that waits for trust to ReceivedPairingRequest
// (SmeHelloStatePendingListen) and, between prolongations, to InProgress
// (SmeHelloStatePendingTimeout) — hub/hub_pairing.go:65-69 — so InProgress
// is no end.
func terminal(s shipapi.ConnectionState) bool {
	switch s {
	case shipapi.ConnectionStateNone, shipapi.ConnectionStateTrusted, shipapi.ConnectionStateCompleted,
		shipapi.ConnectionStateRemoteDeniedTrust, shipapi.ConnectionStateError:
		return true
	case shipapi.ConnectionStateQueued, shipapi.ConnectionStateInitiated, shipapi.ConnectionStateReceivedPairingRequest,
		shipapi.ConnectionStateInProgress, shipapi.ConnectionStatePin:
		return false
	}
	return false
}

// ServicePairingDetailUpdate implements the service reader: a received
// pairing request of an untrusted SKI is held as pending until a terminal
// state or a disconnect ends it.
//
// ship-go sends every update from its own goroutine after 500 ms
// (hub/hub_shipconnection.go:160-168), so updates arrive in any order; the
// decision therefore rests on the hub's current state, and the update's own
// state only adds a request, never keeps a stale one.
func (m *Manager) ServicePairingDetailUpdate(id shipapi.ServiceIdentity, detail *shipapi.ConnectionStateDetail) {
	if detail == nil || id.SKI == "" {
		return
	}
	ski := strings.ToLower(id.SKI)
	state := detail.State()
	if svc := m.service(); svc != nil {
		// a device the hub no longer knows has left, and its request with it
		state = shipapi.ConnectionStateNone
		if cur := svc.PairingDetailFor(id); cur != nil {
			state = cur.State()
		}
	}
	trusted := slices.Contains(m.TrustedSKIs(), ski)
	m.mu.Lock()
	_, was := m.pending[ski]
	switch {
	case trusted || terminal(state):
		delete(m.pending, ski)
	case state == shipapi.ConnectionStateReceivedPairingRequest ||
		detail.State() == shipapi.ConnectionStateReceivedPairingRequest:
		if !was {
			p := Pending{Identity: id, FirstSeen: m.now()}
			if e, ok := m.mdns[ski]; ok {
				p.Brand, p.Model = e.Brand, e.Model
			}
			m.pending[ski] = p
		}
	}
	_, is := m.pending[ski]
	m.mu.Unlock()
	m.log.Info("eebus.pairing_state", slog.String("ski", ski), slog.Int("update", int(detail.State())), slog.Int("current", int(state)))
	if was != is {
		m.changed()
	}
}

// ServiceAutoTrusted implements the service reader: the Pairing Service
// trusted a box (the library trusts before calling, ship-go:
// hub/hub_pairing.go:584-608); store it (evcc: eebus.go:701-722).
func (m *Manager) ServiceAutoTrusted(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity) {
	if err := m.store.upsert(Entry{ServiceIdentity: id, Source: SourcePairingService, Added: m.now()}, true); err != nil {
		m.saveFailed(err)
	}
	m.dropPending(id.SKI)
	m.log.Info("eebus.auto_trusted", slog.String("ski", id.SKI), slog.String("ship_id", id.ShipID))
	m.changed()
}

// ServiceAutoTrustFailed implements the service reader.
func (m *Manager) ServiceAutoTrustFailed(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity, reason error) {
	m.log.Warn("eebus.auto_trust_failed", slog.String("ski", id.SKI), slog.String("err", fmt.Sprint(reason)))
}

// ServiceAutoTrustRemoved implements the service reader (evcc: eebus.go:728-738).
func (m *Manager) ServiceAutoTrustRemoved(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity, reason string) {
	removed, err := m.store.remove(id, true)
	if err != nil {
		m.saveFailed(err)
	}
	if len(removed) > 0 {
		m.changed()
	}
	m.log.Info("eebus.auto_trust_removed", slog.String("ski", id.SKI), slog.String("reason", reason))
}

// Unsaved is why the trusted boxes are not stored as they are in force, nil
// when they are, and since when.
func (m *Manager) Unsaved() (since time.Time, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unsaved, m.store.Unsaved()
}
