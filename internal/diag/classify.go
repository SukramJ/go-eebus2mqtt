// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strconv"
	"syscall"

	"github.com/SukramJ/go-bridgeui/diagreport"
	"sukramj.dev/go-mqtt"
	mqttprotocol "sukramj.dev/go-mqtt/protocol"

	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

// The steps of the start report; Classify reads which one failed.
const (
	StepMQTTTLS  = "mqtt-tls"
	StepIdentity = "identity"
	StepEEBus    = "eebus"
	StepMQTT     = "mqtt"
)

// The findings about the control box (Contact).
var (
	ErrNeverConnected = errors.New("the control box has not connected")
	ErrOffline        = errors.New("the control box is not connected")
	ErrNoHeartbeat    = errors.New("the control box sends no heartbeat")
)

// Classify reads a failure of this bridge into its code. What it does not
// recognise is left to go-bridgeui's built-in rules.
func Classify(r *diagreport.Report, err error) (diagreport.Code, []string, bool) {
	if err == nil || errors.Is(err, context.Canceled) {
		return "", nil, false
	}
	ev := []string{err.Error()}
	switch {
	case errors.Is(err, ErrNeverConnected):
		return CodeBoxNeverConnected, ev, true
	case errors.Is(err, ErrOffline):
		return CodeBoxOffline, ev, true
	case errors.Is(err, ErrNoHeartbeat):
		return CodeBoxNoHeartbeat, ev, true
	case errors.Is(err, identity.ErrIdentityLost):
		return CodeIdentityLost, ev, true
	}
	switch failedStep(r) {
	case StepMQTTTLS:
		return diagreport.CodeMQTTTLS, ev, true
	case StepMQTT:
		return mqttCode(err)
	case StepIdentity, StepEEBus:
		if errors.Is(err, syscall.EADDRINUSE) {
			return CodeShipPortInUse, ev, true
		}
		if _, ok := errors.AsType[*fs.PathError](err); ok {
			return CodeDataDir, ev, true
		}
	}
	return "", nil, false
}

func failedStep(r *diagreport.Report) string {
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if r.Steps[i].Result == diagreport.StepFailed {
			return r.Steps[i].Name
		}
	}
	return ""
}

// mqttCode classifies a failed connect to the broker (go-keba2mqtt:
// internal/diag/classify.go, mqttCode and isTLS).
func mqttCode(err error) (diagreport.Code, []string, bool) {
	if re, ok := errors.AsType[*mqtt.ReasonError](err); ok {
		ev := []string{"broker reason code 0x" + strconv.FormatUint(uint64(re.Code), 16) + " " + re.Code.String()}
		if re.Code == mqttprotocol.NotAuthorized || re.Code == mqttprotocol.BadUserNameOrPassword {
			return diagreport.CodeMQTTAuthRefused, ev, true
		}
		return diagreport.CodeInternal, ev, true
	}
	switch {
	case isTLS(err):
		return diagreport.CodeMQTTTLS, []string{err.Error()}, true
	case isNet(err):
		return diagreport.CodeMQTTUnreachable, []string{err.Error()}, true
	}
	return "", nil, false
}

func isTLS(err error) bool {
	if errors.Is(err, mqtt.ErrInvalidCAFile) {
		return true
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return true
	}
	if _, ok := errors.AsType[x509.HostnameError](err); ok {
		return true
	}
	if _, ok := errors.AsType[tls.AlertError](err); ok {
		return true
	}
	_, ok := errors.AsType[tls.RecordHeaderError](err)
	return ok
}

func isNet(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	_, ok := errors.AsType[*net.DNSError](err)
	return ok
}

// Describe adds the broker's reason code to a step's error.
func Describe(err error) *diagreport.StepError {
	if re, ok := errors.AsType[*mqtt.ReasonError](err); ok {
		return &diagreport.StepError{
			Class: "ReasonError", Status: fmt.Sprintf("0x%02x %s", byte(re.Code), re.Code), Code: re.Packet, Message: err.Error(),
		}
	}
	return nil
}
