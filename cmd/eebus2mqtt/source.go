// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"encoding/hex"
	"fmt"
	"log/slog"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/mdns"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// mdnsProviders maps MDNS_PROVIDER onto ship-go's selection
// (ship-go v0.7.0: mdns/mdns.go:30-32).
var mdnsProviders = map[string]mdns.MdnsProviderSelection{
	config.MDNSProviderAuto:     mdns.MdnsProviderSelectionAll,
	config.MDNSProviderAvahi:    mdns.MdnsProviderSelectionAvahiOnly,
	config.MDNSProviderZeroconf: mdns.MdnsProviderSelectionGoZeroConfOnly,
}

// eebusSide is what the eeBUS composition hands to the daemon: the
// controller (the coordinator's Source), the trust manager (pairing page,
// cs/paired, the box's HA device) and the service (QR text).
type eebusSide struct {
	ctrl  *eebus.Controller
	trust *trust.Manager
	svc   *eebus.Service
	// shipID is the bridge's SHIP id, configured or generated once.
	shipID string
	// id is the loaded identity, for the evcc export of the pairing page.
	id *identity.Identity
	// store is the trust store, read here for the Pairing Service secret.
	store *trust.Store
	// failsafe holds what the box wrote.
	failsafe *failsafe.Store
	stop     func()
}

// identityBase is what exists before the eeBUS service: who the bridge is
// and whom it trusts.
type identityBase struct {
	id    *identity.Identity
	store *trust.Store
}

// secret is the Pairing Service secret as hex, the form trust.json keeps
// it in; read-only.
func (s *eebusSide) secret() string { return hex.EncodeToString(s.store.Secret()) }

// openIdentity loads the identity (certificate, key and SHIP id, created
// once and never regenerated) and the trust store.
func openIdentity(cfg *config.Config, logger *slog.Logger) (*identityBase, error) {
	id, err := identity.LoadOrCreate(identity.Options{
		DataDir:  cfg.DataDir,
		CertPath: cfg.CertPath(),
		KeyPath:  cfg.KeyPath(),
		Brand:    cfg.DeviceBrand,
		// The certificate's common name; evcc uses its device code there
		// (server/eebus/types.go:37). Ours is the configured model.
		DeviceCode: cfg.DeviceModel,
		ShipID:     cfg.ShipID,
	})
	if err != nil {
		return nil, fmt.Errorf("eebus2mqtt: identity: %w", err)
	}
	if id.Created {
		logger.Warn("eebus2mqtt.identity_created", slog.String("ski", id.SKI),
			slog.String("hint", "give this SKI to the grid operator; it must never change"))
	}

	// The trust store only after the identity exists: trust.json without
	// the key is ErrIdentityLost on the next start (identity.go:195-203).
	store, err := trust.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	return &identityBase{id: id, store: store}, nil
}

// newEEBus composes the Controllable System: the eeBUS service with every
// trusted box registered, and the controller over the failsafe store. The
// service is started before it returns; stop shuts both down.
func newEEBus(cfg *config.Config, base *identityBase, logger *slog.Logger) (*eebusSide, error) {
	id, store := base.id, base.store
	mgr := trust.NewManager(store, cfg.RemoteSKI, cfg.RemoteIP, logger)
	var pairing *shipapi.PairingConfig
	var ring shipapi.RingBufferPersistence
	if cfg.PairingService {
		pairing = shipapi.NewPairingConfig(shipapi.PairingModeListener, store.Secret())
		ring = store
	}

	serial := cfg.DeviceSerial
	if serial == "" {
		serial = id.ShipID // evcc: server/eebus/types.go:32
	}
	svc, err := eebus.New(eebus.Options{
		Identity: eebus.Identity{
			Vendor: cfg.DeviceVendor, Brand: cfg.DeviceBrand,
			Model: cfg.DeviceModel, Serial: serial,
		},
		Port:             cfg.ShipPort,
		Certificate:      id.Certificate,
		Interfaces:       cfg.ShipInterfaces,
		Mdns:             mdnsProviders[cfg.MDNSProvider],
		HeartbeatTimeout: cfg.HeartbeatTimeout,
		ShipID:           id.ShipID,
		Pairing:          pairing,
		RingBuffer:       ring,

		GridConnectionPoint: cfg.GridServing(),
	}, mgr)
	if err != nil {
		return nil, err
	}

	written := failsafe.NewStore(cfg.DataDir)
	ctrl, err := eebus.NewController(eebus.ControllerOptions{
		Service: svc,
		Store:   written,
		Preset: failsafe.Values{
			ConsumptionLimit: cfg.FailsafeConsumptionActivePowerLimit,
			ProductionLimit:  cfg.FailsafeProductionActivePowerLimit,
			DurationMinimum:  cfg.FailsafeDurationMinimum,
		},
		ConsumptionNominalMax: cfg.ContractualConsumptionNominalMax,
		ProductionNominalMax:  cfg.ProductionNominalMax,
		ExitAfterDuration:     cfg.FailsafeExitAfterDuration,
		StateInterval:         cfg.StateInterval,
		GridServe:             gridServe(cfg),
		Log:                   logger,
	})
	if err != nil {
		svc.Shutdown()
		return nil, err
	}
	// Every trusted box — REMOTE_SKI and the stored ones — before Start.
	mgr.Attach(svc)
	if !mgr.Paired() {
		logger.Warn("eebus2mqtt.not_paired", slog.String("hint", "set REMOTE_SKI or pair the control box on the pairing page"))
	}
	if err := svc.Start(); err != nil {
		ctrl.Close()
		svc.Shutdown()
		return nil, fmt.Errorf("eebus2mqtt: start eeBUS service: %w", err)
	}
	stop := func() {
		ctrl.Close()
		svc.Shutdown()
	}
	return &eebusSide{ctrl: ctrl, trust: mgr, svc: svc, shipID: id.ShipID, id: id, store: store, failsafe: written, stop: stop}, nil
}

// gridServe is what the bridge serves to the box as its grid connection
// point; nil while GRID_POWER_TOPIC is empty.
func gridServe(cfg *config.Config) *eebus.GridServeOptions {
	if !cfg.GridServing() {
		return nil
	}
	return &eebus.GridServeOptions{
		Currents:       [3]bool{cfg.GridCurrentL1Topic != "", cfg.GridCurrentL2Topic != "", cfg.GridCurrentL3Topic != ""},
		Voltages:       [3]bool{cfg.GridVoltageL1Topic != "", cfg.GridVoltageL2Topic != "", cfg.GridVoltageL3Topic != ""},
		Timeout:        cfg.GridTimeout,
		UpdateInterval: cfg.GridUpdateInterval,
	}
}
