// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import "github.com/SukramJ/go-bridgeui/diagreport"

// The codes of this bridge's stored reports, beside go-bridgeui's common
// ones. A code once published keeps its meaning.
const (
	// CodeIdentityLost: the certificate or the key of an existing identity
	// is missing.
	CodeIdentityLost diagreport.Code = "identity-lost"
	// CodeDataDir: a file in DATA_DIR could not be read or written.
	CodeDataDir diagreport.Code = "data-dir-unusable"
	// CodeShipPortInUse: another program listens on SHIP_PORT.
	CodeShipPortInUse diagreport.Code = "ship-port-in-use"
	// CodeBoxNeverConnected: a control box is trusted and has not connected
	// since the start or the pairing.
	CodeBoxNeverConnected diagreport.Code = "box-never-connected"
	// CodeBoxOffline: a control box that was connected no longer is.
	CodeBoxOffline diagreport.Code = "box-offline"
	// CodeBoxNoHeartbeat: the control box is connected and sends no
	// heartbeat.
	CodeBoxNoHeartbeat diagreport.Code = "box-no-heartbeat"
)

// The ids of the steps this bridge's codes guide to.
const (
	GuideRestoreIdentity = "restore-identity"
	GuideCheckDataDir    = "check-data-dir"
	GuideFreeShipPort    = "free-ship-port"
	GuideCheckTrust      = "check-box-trust"
	GuideCheckBoxNetwork = "check-box-network"
	GuideCheckBoxPower   = "check-box-power"
	GuideRecordTrace     = "record-trace"
	GuideAskOperator     = "ask-operator"
)

// Catalog returns this bridge's codes; they extend the common catalog.
func Catalog() diagreport.Catalog {
	var (
		issue    = diagreport.Guide{ID: diagreport.GuideReportIssue, Text: "Open an issue and include this report."}
		restore  = diagreport.Guide{ID: GuideRestoreIdentity, Text: "Restore the certificate and the key from a backup of DATA_DIR. A new identity has a new SKI, which the grid operator would have to register again."}
		dataDir  = diagreport.Guide{ID: GuideCheckDataDir, Text: "Check that DATA_DIR exists, that the bridge may write to it and that the disk is not full."}
		freePort = diagreport.Guide{ID: GuideFreeShipPort, Text: "Stop the other program on SHIP_PORT (for example evcc with its own eeBUS, or a second bridge), or set another SHIP_PORT."}
		trust    = diagreport.Guide{ID: GuideCheckTrust, Text: "Compare the SKIs on the pairing page: the bridge must trust the box, and the box must know the SKI of the bridge."}
		network  = diagreport.Guide{ID: GuideCheckBoxNetwork, Text: "Check that the box and the bridge are in the same network, that multicast (mDNS) passes between them and that SHIP_PORT is reachable. If the box is not found, set REMOTE_IP."}
		power    = diagreport.Guide{ID: GuideCheckBoxPower, Text: "Check the power and the network connection of the control box. The bridge reconnects on its own."}
		trace    = diagreport.Guide{ID: GuideRecordTrace, Text: "Switch the trace on (commissioning page) and let it run for a few minutes."}
		operator = diagreport.Guide{ID: GuideAskOperator, Text: "Ask the installer or the metering point operator about the state of the box."}
	)
	c := diagreport.Catalog{}
	for _, e := range []diagreport.Entry{
		{Code: CodeIdentityLost, Responsibility: diagreport.ResponsibilityUser, Summary: "The certificate or the key of the bridge is missing.", Steps: []diagreport.Guide{restore}},
		{Code: CodeDataDir, Responsibility: diagreport.ResponsibilityEnvironment, Summary: "A file in the data directory could not be read or written.", Steps: []diagreport.Guide{dataDir}},
		{Code: CodeShipPortInUse, Responsibility: diagreport.ResponsibilityUser, Summary: "Another program uses the SHIP port.", Steps: []diagreport.Guide{freePort}},
		{Code: CodeBoxNeverConnected, Responsibility: diagreport.ResponsibilityEnvironment, Summary: "The control box has not connected.", Steps: []diagreport.Guide{trust, network, trace}},
		{Code: CodeBoxOffline, Responsibility: diagreport.ResponsibilityEnvironment, Summary: "The connection to the control box is lost.", Steps: []diagreport.Guide{power, network, operator}},
		{Code: CodeBoxNoHeartbeat, Responsibility: diagreport.ResponsibilityDevice, Summary: "The control box is connected but sends no heartbeat.", Steps: []diagreport.Guide{operator, trace, issue}},
	} {
		c[e.Code] = e
	}
	return c
}
