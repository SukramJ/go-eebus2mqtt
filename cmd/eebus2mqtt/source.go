// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package main

import (
	"context"
	"fmt"
	"log/slog"

	eebusapi "github.com/enbility/eebus-go/api"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/mdns"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/coordinator"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

// mdnsProviders maps MDNS_PROVIDER onto ship-go's selection
// (ship-go v0.7.0: mdns/mdns.go:30-32).
var mdnsProviders = map[string]mdns.MdnsProviderSelection{
	config.MDNSProviderAuto:     mdns.MdnsProviderSelectionAll,
	config.MDNSProviderAvahi:    mdns.MdnsProviderSelectionAvahiOnly,
	config.MDNSProviderZeroconf: mdns.MdnsProviderSelectionGoZeroConfOnly,
}

// newSource composes the Controllable System: the identity (certificate,
// key and SHIP id, created once and never regenerated), the eeBUS service,
// the configured trust in REMOTE_SKI and the controller over the failsafe
// store. The service is started before the controller is returned; the
// returned stop shuts both down.
func newSource(_ context.Context, cfg *config.Config, logger *slog.Logger) (coordinator.Source, func(), error) {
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
		return nil, nil, fmt.Errorf("eebus2mqtt: identity: %w", err)
	}
	if id.Created {
		logger.Warn("eebus2mqtt.identity_created", slog.String("ski", id.SKI),
			slog.String("hint", "give this SKI to the grid operator; it must never change"))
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
	}, serviceLog{logger})
	if err != nil {
		return nil, nil, err
	}

	ctrl, err := eebus.NewController(eebus.ControllerOptions{
		Service: svc,
		Store:   failsafe.NewStore(cfg.DataDir),
		Preset: failsafe.Values{
			ConsumptionLimit: cfg.FailsafeConsumptionActivePowerLimit,
			ProductionLimit:  cfg.FailsafeProductionActivePowerLimit,
			DurationMinimum:  cfg.FailsafeDurationMinimum,
		},
		ConsumptionNominalMax: cfg.ContractualConsumptionNominalMax,
		ProductionNominalMax:  cfg.ProductionNominalMax,
		ExitAfterDuration:     cfg.FailsafeExitAfterDuration,
		StateInterval:         cfg.StateInterval,
		Log:                   logger,
	})
	if err != nil {
		svc.Shutdown()
		return nil, nil, err
	}
	// Trust by configuration (pairing UI and Pairing Service: S8).
	if cfg.RemoteSKI != "" {
		svc.RegisterRemote(cfg.RemoteSKI, cfg.RemoteIP)
	} else {
		logger.Warn("eebus2mqtt.no_remote_ski", slog.String("hint", "set REMOTE_SKI to the control box's SKI"))
	}
	if err := svc.Start(); err != nil {
		ctrl.Close()
		svc.Shutdown()
		return nil, nil, fmt.Errorf("eebus2mqtt: start eeBUS service: %w", err)
	}
	stop := func() {
		ctrl.Close()
		svc.Shutdown()
	}
	return ctrl, stop, nil
}

// serviceLog is the service reader: it only logs. The connection state the
// coordinator publishes comes from the controller (eebus.Controller.Box);
// trust decisions are S8's.
type serviceLog struct{ log *slog.Logger }

var _ eebusapi.ServiceReaderInterface = serviceLog{}

func (r serviceLog) RemoteServiceConnected(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity) {
	r.log.Info("eebus.remote_connected", slog.String("ski", id.SKI), slog.String("ship_id", id.ShipID))
}

func (r serviceLog) RemoteServiceDisconnected(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity) {
	r.log.Info("eebus.remote_disconnected", slog.String("ski", id.SKI))
}

func (r serviceLog) VisibleRemoteMdnsServicesUpdated(_ eebusapi.ServiceInterface, entries []shipapi.RemoteMdnsService) {
	r.log.Debug("eebus.mdns_visible", slog.Int("services", len(entries)))
}

func (r serviceLog) ServiceUpdated(id shipapi.ServiceIdentity) {
	r.log.Debug("eebus.service_updated", slog.String("ski", id.SKI), slog.String("ship_id", id.ShipID))
}

func (r serviceLog) ServicePairingDetailUpdate(id shipapi.ServiceIdentity, detail *shipapi.ConnectionStateDetail) {
	if detail == nil {
		return
	}
	r.log.Info("eebus.pairing_state", slog.String("ski", id.SKI), slog.Int("state", int(detail.State())))
}

func (r serviceLog) ServiceAutoTrusted(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity) {
	r.log.Info("eebus.auto_trusted", slog.String("ski", id.SKI))
}

func (r serviceLog) ServiceAutoTrustFailed(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity, reason error) {
	r.log.Warn("eebus.auto_trust_failed", slog.String("ski", id.SKI), slog.String("err", fmt.Sprint(reason)))
}

func (r serviceLog) ServiceAutoTrustRemoved(_ eebusapi.ServiceInterface, id shipapi.ServiceIdentity, reason string) {
	r.log.Info("eebus.auto_trust_removed", slog.String("ski", id.SKI), slog.String("reason", reason))
}
