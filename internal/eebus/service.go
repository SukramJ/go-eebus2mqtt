// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

// Package eebus owns the bridge's eeBUS (SHIP/SPINE) service: the local
// device, its entity and, in later slices, the use cases the bridge takes
// part in (CS LPC, CS LPP, MA MGCP, MA MPC). It is the only package that
// imports the enbility libraries.
package eebus

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/service"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	"github.com/enbility/ship-go/mdns"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
)

// DefaultPort is the SHIP port evcc uses by default
// (evcc f8b532c8a: server/eebus/eebus.go:185-187, cmd/setup.go:82-84).
const DefaultPort = 4712

// HeartbeatTimeout is the default of the local device's heartbeat timeout,
// the value evcc configures for its EMS device (evcc f8b532c8a:
// server/eebus/eebus.go:216); decision D5 of notes/2026-12-21-plan.md.
// Options.HeartbeatTimeout (config HEARTBEAT_TIMEOUT) overrides it.
const HeartbeatTimeout = 4 * time.Second

// Identity is what the local device announces about itself.
type Identity struct {
	Vendor string
	Brand  string
	Model  string
	Serial string
}

// Options configure the eeBUS service.
type Options struct {
	Identity    Identity
	Port        int
	Certificate tls.Certificate
	Interfaces  []string
	// Mdns selects the mDNS provider; the zero value is
	// mdns.MdnsProviderSelectionAll (avahi if available, else zeroconf).
	Mdns mdns.MdnsProviderSelection
	// HeartbeatTimeout is the local heartbeat timeout; 0 means
	// HeartbeatTimeout.
	HeartbeatTimeout time.Duration
	// ShipID is the SHIP identifier announced by mDNS; empty leaves the
	// library's default (evcc sets it, server/eebus/eebus.go:228).
	ShipID string
}

// Service is the bridge's eeBUS service.
type Service struct {
	svc *service.Service
	ski string
}

// New configures the eeBUS service as an Energy Management System with one
// CEM entity, as evcc does for its §14a role (evcc f8b532c8a:
// server/eebus/eebus.go:210-218). It does not start the service.
func New(opts Options, reader eebusapi.ServiceReaderInterface) (*Service, error) {
	if reader == nil {
		return nil, errors.New("eebus: nil service reader")
	}
	if opts.Port == 0 {
		opts.Port = DefaultPort
	}
	if opts.HeartbeatTimeout == 0 {
		opts.HeartbeatTimeout = HeartbeatTimeout
	}
	ski, err := SKI(opts.Certificate)
	if err != nil {
		return nil, err
	}

	cfg, err := eebusapi.NewConfiguration(
		opts.Identity.Vendor, opts.Identity.Brand, opts.Identity.Model, opts.Identity.Serial,
		[]shipapi.DeviceCategoryType{shipapi.DeviceCategoryTypeEnergyManagementSystem},
		model.DeviceTypeTypeEnergyManagementSystem,
		[]model.EntityTypeType{model.EntityTypeTypeCEM},
		opts.Port, opts.Certificate, opts.HeartbeatTimeout,
		nil, nil,
	)
	if err != nil {
		return nil, fmt.Errorf("eebus: configuration: %w", err)
	}
	cfg.SetMdnsProviderSelection(opts.Mdns)
	if len(opts.Interfaces) > 0 {
		cfg.SetInterfaces(opts.Interfaces)
	}
	if opts.ShipID != "" {
		cfg.SetAlternateIdentifier(opts.ShipID)
	}

	svc := service.NewService(cfg, reader)
	if err := svc.Setup(); err != nil {
		return nil, fmt.Errorf("eebus: setup: %w", err)
	}
	return &Service{svc: svc, ski: ski}, nil
}

// SKI is the local Subject Key Identifier, the identity the control box trusts.
func (s *Service) SKI() string { return s.ski }

// Start starts the SHIP listener and the mDNS announcement.
func (s *Service) Start() error { return s.svc.Start() }

// Shutdown stops the service.
func (s *Service) Shutdown() { s.svc.Shutdown() }

// LocalDevice is the local SPINE device. Outside this package it is meant
// for internal/eebus/eebustest only, which links devices without SHIP.
func (s *Service) LocalDevice() spineapi.DeviceLocalInterface { return s.svc.LocalDevice() }

// Entity is the CEM entity the use cases live on (pattern of evcc
// f8b532c8a: server/eebus/test/controlbox.go:85).
func (s *Service) Entity() spineapi.EntityLocalInterface {
	return s.svc.LocalDevice().EntityForType(model.EntityTypeTypeCEM)
}

// AddUseCase adds a use case to the service.
func (s *Service) AddUseCase(uc eebusapi.UseCaseInterface) error { return s.svc.AddUseCase(uc) }

// RegisterRemote trusts the control box with the given SKI; a non-empty
// ipv4 is attached to its identity (evcc f8b532c8a: server/eebus/eebus.go:517-521).
func (s *Service) RegisterRemote(ski, ipv4 string) {
	identity := shipapi.NewServiceIdentity(ski, "", "")
	if ipv4 != "" {
		identity.IPv4 = ipv4
	}
	s.svc.RegisterRemoteService(identity)
}

// SKI derives the Subject Key Identifier from a certificate's leaf.
func SKI(c tls.Certificate) (string, error) {
	if len(c.Certificate) == 0 {
		return "", errors.New("eebus: missing certificate")
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return "", fmt.Errorf("eebus: certificate: %w", err)
	}
	ski, err := cert.SkiFromCertificate(leaf)
	if err != nil {
		return "", fmt.Errorf("eebus: certificate: %w", err)
	}
	return ski, nil
}

// NewCertificate creates a fresh self-signed SHIP certificate. Persisting it,
// and never regenerating it, is internal/identity's job (slice S3).
func NewCertificate(brand, deviceCode string) (tls.Certificate, error) {
	return cert.CreateCertificate("", brand, "DE", deviceCode)
}
