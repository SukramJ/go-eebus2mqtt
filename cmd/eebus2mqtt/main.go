// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Command eebus2mqtt bridges an eeBUS control box (§14a EnWG) to an MQTT
// broker.
//
// It loads its configuration (--config, the standard search order, or
// EEBUS_* variables alone), builds the MQTT side — the main connection
// with its Last Will on `<name>/connected`, the state plane, the evcc
// guard connections — and runs the coordinator over the controllable
// system adapter. The composition follows go-keba2mqtt's
// cmd/keba2mqtt/main.go; the citations name that file.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"
	"golang.org/x/sync/errgroup"
	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"
	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/coordinator"
	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
	"github.com/SukramJ/go-eebus2mqtt/internal/version"
	"github.com/SukramJ/go-eebus2mqtt/internal/web"
)

const clientIDBase = "eebus2mqtt-"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	cancel()
	if fatalErr(err) {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "eebus2mqtt:", err)
		os.Exit(1)
	}
}

// fatalErr reports whether err is a genuine failure rather than the
// outcome of a cancelled run context.
func fatalErr(err error) bool {
	return err != nil && !errors.Is(err, context.Canceled)
}

// run is main without the process exit and the signals, so tests can drive it.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	fs := flag.NewFlagSet("eebus2mqtt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print the build banner and exit")
	configPath := fs.String("config", "", "explicit config.yaml path (defaults to the standard search order)")
	debug := fs.Bool("debug", envBool("EEBUS_DEBUG"), "enable debug logging (env EEBUS_DEBUG)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *showVersion {
		_, err := fmt.Fprintln(stdout, version.String())
		return err
	}

	level := &slog.LevelVar{}
	if *debug {
		level.Set(slog.LevelDebug)
	}
	logger, capture := newLogger(stderr, level)
	logger.Info("eebus2mqtt.boot", "version", version.Version, "commit", version.Commit, "built", version.BuildDate)

	cfg, err := loadConfig(*configPath, logger)
	if err != nil {
		return err
	}
	capture.Redactor().AddSecret(cfg.MQTTPassword, cfg.WebPassword)
	if cfg.Debug {
		level.Set(slog.LevelDebug)
	}

	// --- stored reports: the start is the first ---
	reports := diag.OpenStore(cfg, capture, logger)
	startup := reports.Begin(diagreport.KindStartup, diagreport.Begin{Trigger: "start", Global: true, History: time.Minute})
	diag.IdentifyConfig(startup, cfg)
	// Does nothing once the start is reported.
	defer func() { startup.Finish(err) }()

	step := startup.Step(diag.StepMQTTTLS)
	tlsConfig, err := cfg.MQTTTLSConfig()
	step.End(err)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	step = startup.Step(diag.StepIdentity)
	own, err := openIdentity(cfg, logger)
	step.End(err)
	if err != nil {
		return err
	}
	pairingSecret := own.store.Secret()
	capture.Redactor().AddSecret(hex.EncodeToString(pairingSecret), strings.ToUpper(hex.EncodeToString(pairingSecret)))

	// --- limitation log and trace: before the eeBUS service, whose set-up
	// the trace shows, and with or without the web server ---
	limits := limitlog.Open(limitlog.Options{Dir: cfg.DataDir, Retention: cfg.LimitLogRetention, Log: logger})
	recorder := trace.Open(trace.Options{
		Dir:      cfg.DataDir,
		MaxSize:  int64(cfg.TraceMaxSize) << 20,
		MaxFiles: cfg.TraceMaxFiles,
		Always:   cfg.TraceEnable,
		Header:   traceHeader(own.id.SKI),
		Withhold: eebus.Withhold(pairingSecret),
		Scrub:    capture.Redactor().Text,
		Log:      logger,
	})
	defer func() {
		// Bounded, so a hung disk cannot block shutdown; after the eeBUS
		// side, whose last changes belong in both.
		stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stopCancel()
		if err := errors.Join(limits.Close(stopCtx), recorder.Close(stopCtx)); err != nil {
			logger.Warn("eebus2mqtt.log_close", slog.String("err", err.Error()))
		}
	}()
	eebus.InstallLogging(recorder, logger)

	step = startup.Step(diag.StepEEBus)
	side, err := newEEBus(cfg, own, logger)
	step.End(err)
	if err != nil {
		return err
	}
	defer side.stop()
	src := side.ctrl
	diag.IdentifyPeers(startup, side.id, side.trust)
	contact := &diag.Contact{Store: reports, Source: src, Trust: side.trust, Cfg: cfg, Identity: side.id, Now: time.Now}
	go contact.Run(ctx)
	logger.Info("eebus2mqtt.identity", slog.String("ski", src.SKI()))

	// --- Home Assistant plane ---
	//
	// Built BEFORE the MQTT client, because the Last Will is part of
	// CONNECT and the will is this runtime's statement.
	haLink := &coordinator.DeferredTransport{}
	haConfig := coordinator.HARuntimeConfig(cfg, logger)
	newHARuntime := func() *publisher.Runtime { return publisher.New(haLink, haConfig) }
	bootRuntime := newHARuntime()
	defer bootRuntime.Close()
	will, err := bootRuntime.Will()
	if err != nil {
		return fmt.Errorf("eebus2mqtt: mqtt will: %w", err)
	}

	// --- mqtt ---
	base := mqtt.TCPConfig{
		BrokerURL: cfg.MQTTBrokerURL(),
		Username:  cfg.MQTTLogin,
		Password:  cfg.MQTTPassword,
		KeepAlive: 60 * time.Second,
		TLSConfig: tlsConfig,
		Logger:    logger,
	}
	clientID := clientIDBase + strings.ReplaceAll(cfg.MQTTTopic, "/", "-")
	mainCfg := base
	mainCfg.ClientID = clientID
	mainCfg.CleanStart = true
	mainCfg.Will = &mqtt.Will{
		Topic:   will.Topic,
		Payload: will.Payload,
		QoS:     mqtt.QoS(will.QoS),
		Retain:  will.Retain,
	}
	mqttClient := mqtt.NewTCPClient(mainCfg)
	mqttLifecycle := mqtt.NewLifecycle(mqtt.DefaultLifecycle(), mqttClient)
	breaker := mqtt.NewBreaker(mqttClient, mqtt.BreakerConfig{
		OnStateChange: func(from, to mqtt.BreakerState) {
			logger.Warn("eebus2mqtt.mqtt_breaker_state",
				slog.String("from", from.String()), slog.String("to", to.String()))
		},
	})
	// Close the breaker on every reconnect, registered before every other
	// OnConnect callback.
	mqttLifecycle.OnConnect(func(context.Context) { breaker.Reset() })
	haLink.Wire(hagomqtt.Split(breaker, mqttClient))

	// --- state plane: {"val","ts","lc"} status objects, retained, QoS 0 ---
	statePlane := publisher.StateFor(bootRuntime, coordinator.StateConfig(cfg, logger))

	// --- `<name>/info` and the maintenance topics ---
	instance := publisher.NewInstance(haLink, publisher.InstanceConfig{
		Layout:              hass.NewLayout(cfg.MQTTTopic),
		Name:                "go-eebus2mqtt",
		Version:             version.Version,
		MaintenanceDisabled: !cfg.MQTTMaintenance,
		SetLogLevel:         publisher.LevelVarSetter(level),
		Supervised:          publisher.DetectSupervised(config.EnvPrefix + "SUPERVISED"),
		Shutdown:            cancel,
		StatsInterval:       publisher.StatsInterval(cfg.MQTTStatsInterval),
		Logger:              logger,
	})

	// --- evcc guard connections: one per topic evcc reads ---
	var c *coordinator.Coordinator
	deps := coordinator.Deps{
		Cfg:          cfg,
		Source:       src,
		MQTT:         mqtt.SplitClient(breaker, mqttClient),
		Logger:       logger,
		NewHARuntime: newHARuntime,
		StatePlane:   statePlane,
		Instance:     instance,
		// Read-only views of the trust store: trust never changes over MQTT.
		TrustedBoxes: side.trust.TrustedSKIs,
		Paired:       side.trust.Paired,
		ShipID:       side.shipID,
		LimitLog:     limits,
		Trace:        recorder,
	}
	// The run's end must not end the guards: they hold evcc's failsafe values
	// until the stop has published them (coordinator.Guards).
	guards := coordinator.NewGuards(context.WithoutCancel(ctx), coordinator.GuardConfig{
		Base:           base,
		ClientIDPrefix: clientID + "-guard-",
		// The broker published this guard's Will when its previous
		// connection dropped: the current values go out again.
		OnConnect: func(ctx context.Context) { c.Republish(ctx) },
		Logger:    logger,
	})
	deps.Guards = guards
	c = coordinator.New(deps)
	// A pairing, accept or removal changes cs/paired and the box's HA device.
	side.trust.OnChange(c.Wake)

	// Registered before Start so the first connect announces too.
	mqttLifecycle.OnConnect(c.PublishOnline)
	mqttLifecycle.OnDisconnect(c.OnDisconnect)

	// The broker connects beside everything else: without one the box is
	// answered, the limitation log is written, and the page says what is
	// missing.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		defer stopMQTT(gctx, c, guards, mqttLifecycle, logger)
		return c.Run(gctx)
	})
	// The first failure ends the start report, the retries go on: a broker
	// that never answers leaves a report that says why.
	step = startup.Step(diag.StepMQTT)
	started := func(err error) {
		step.End(err)
		startup.Finish(err)
	}
	g.Go(func() error {
		err := startMQTT(gctx, mqttLifecycle, time.Second, 30*time.Second, logger, started)
		started(err)
		if err != nil {
			return fmt.Errorf("eebus2mqtt: mqtt start: %w", err)
		}
		_ = instance.RunStats(gctx)
		return nil
	})

	if !cfg.WebEnable {
		return g.Wait()
	}
	// --- web: dashboard and pairing page ---
	webSrv := web.New(web.Deps{
		Cfg:      cfg,
		Source:   src,
		Broker:   c,
		Trust:    side.trust,
		Identity: side.id,
		QRText:   side.svc.QRCodeText,
		Secret:   side.secret,
		// A certificate import takes effect only with a new service: the
		// certificate is fixed at NewConfiguration. Ending the run is the
		// restart; the supervisor starts the daemon again.
		Restart: func() {
			logger.Warn("eebus2mqtt.restart_required", slog.String("reason", "certificate imported"))
			cancel()
		},
		Version:  version.Version,
		Logger:   logger,
		LimitLog: limits,
		Trace:    recorder,
		Written:  src.FailsafeWritten,
		// the button of the commissioning page
		ResetFailsafe: src.ResetFailsafe,

		Events:  capture.Records,
		Reports: reports,
		Report: func(w io.Writer) error { //nolint:contextcheck // writes from memory and files, waits for nobody
			return diag.WriteReport(w, diag.ReportOptions{
				Inputs:    diag.Inputs{Source: src, LimitLog: limits, Trace: recorder, Written: src.FailsafeWritten},
				Cfg:       cfg,
				Identity:  side.id,
				TraceFile: recorder,
				Trust:     side.trust,
				GridServe: src.GridServe,
				Interfaces: func() any {
					return web.HostInterfaces(cfg.ShipInterfaces)()
				},
				Events: capture.Records,
				Now:    time.Now,
			})
		},
	})
	g.Go(func() error { return webSrv.Run(gctx) })
	return g.Wait()
}

// stopMQTT ends the MQTT side: the failsafe row and `connected` 0 first; then
// the guards and the main connection disconnect cleanly, which suppresses
// their Wills. When the row did not go out nobody disconnects, and the broker
// publishes the Wills once the process is gone. Bounded, so a hung broker
// cannot block the stop.
func stopMQTT(ctx context.Context, c *coordinator.Coordinator, guards *coordinator.Guards, lc *mqtt.Lifecycle, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := c.PublishOffline(ctx); err != nil {
		logger.Warn("eebus2mqtt.offline_not_sent", slog.String("err", err.Error()),
			slog.String("hint", "the broker publishes the failsafe values itself when it sees that the bridge is gone"))
		return
	}
	guards.Stop(ctx)
	_ = lc.Stop(ctx)
}

// startMQTT retries the first broker connect with bounded backoff, for as long
// as it takes; only settings no retry can help end it.
// firstFailure sees the first failed attempt.
func startMQTT(ctx context.Context, lc interface{ Start(context.Context) error }, backoff, maxBackoff time.Duration, logger *slog.Logger, firstFailure func(error)) error {
	for {
		err := lc.Start(ctx)
		if err == nil || errors.Is(err, mqtt.ErrBadBrokerURL) || errors.Is(err, mqtt.ErrInvalidConfig) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if firstFailure != nil {
			firstFailure(err)
			firstFailure = nil
		}
		logger.Warn("eebus2mqtt.mqtt_start_retry",
			slog.String("err", err.Error()),
			slog.Duration("retry_in", backoff))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, maxBackoff)
	}
}

// loadConfig finds and parses the config. Without a file the config is
// built from EEBUS_* variables and defaults alone.
func loadConfig(explicit string, logger *slog.Logger) (*config.Config, error) {
	env := config.OSEnv{}
	path := explicit
	if path == "" {
		if located, ok := config.Locate(env); ok {
			path = located
		}
	}
	if path == "" {
		cfg, err := config.Load(strings.NewReader(""), env)
		if err != nil {
			return nil, err
		}
		logger.Info("eebus2mqtt.config_loaded", slog.String("path", "(environment only)"))
		return cfg, nil
	}
	logger.Info("eebus2mqtt.config_loaded", slog.String("path", path))
	if keys := config.UnknownKeys(path); len(keys) > 0 {
		logger.Warn("eebus2mqtt.config_unknown_keys", slog.String("keys", strings.Join(keys, ", ")),
			slog.String("hint", "misspelled, or of another release; they have no effect"))
	}
	return config.LoadFile(path, env)
}

// envBool reads a boolean environment variable; unset or unparsable is false.
func envBool(key string) bool {
	v, err := strconv.ParseBool(os.Getenv(key))
	return err == nil && v
}
