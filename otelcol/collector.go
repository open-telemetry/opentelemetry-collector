// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package otelcol handles the command-line, configuration, and runs the OpenTelemetry Collector.
// It contains the main [Collector] struct and its constructor [NewCollector].
// [Collector.Run] starts the Collector and then blocks until it shuts down.
package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"

	"go.uber.org/multierr"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/extension/extensioncapabilities"
	"go.opentelemetry.io/collector/otelcol/internal/grpclog"
	"go.opentelemetry.io/collector/service"
)

// State defines Collector's state.
type State int

const (
	StateStarting State = iota
	StateRunning
	StateClosing
	StateClosed
)

func (s State) String() string {
	switch s {
	case StateStarting:
		return "Starting"
	case StateRunning:
		return "Running"
	case StateClosing:
		return "Closing"
	case StateClosed:
		return "Closed"
	}
	return "UNKNOWN"
}

// CollectorSettings holds configuration for creating a new Collector.
type CollectorSettings struct {
	// Factories returns component factories for the collector.
	//
	// TODO(13263) This is a dangerous "bare" function value, should define an interface
	// following style guidelines.
	Factories func() (Factories, error)

	// BuildInfo provides collector start information.
	BuildInfo component.BuildInfo

	// DisableGracefulShutdown disables the automatic graceful shutdown
	// of the collector on SIGINT or SIGTERM.
	// Users who want to handle signals themselves can disable this behavior
	// and manually handle the signals to shutdown the collector.
	DisableGracefulShutdown bool

	// ConfigProviderSettings allows configuring the way the Collector retrieves its configuration
	// The Collector will reload based on configuration changes from the ConfigProvider if any
	// confmap.Providers watch for configuration changes.
	ConfigProviderSettings ConfigProviderSettings

	// ConfigSchema holds the build-time embedded combined configuration schema, when available.
	// Its format is opaque and may change at any time without notice.
	ConfigSchema []byte

	// ProviderModules maps provider schemes to their respective go modules.
	ProviderModules map[string]string

	// ConverterModules maps converter names to their respective go modules.
	ConverterModules []string

	// LoggingOptions provides a way to change behavior of zap logging.
	LoggingOptions []zap.Option

	// SkipSettingGRPCLogger avoids setting the grpc logger
	SkipSettingGRPCLogger bool

	// SecretReferencePatterns declares additional syntaxes for configuration values
	// that are a *reference* to a secret rather than the secret itself, such as a
	// distribution's own secret-backend handle (for example `ENC\[[^\]]*\]`), typically
	// resolved by a confmap.Converter. Each is a regular expression in the syntax of
	// the regexp package. The patterns only affect the configuration views reported to
	// extensions (see extensioncapabilities.ConfigSnapshot), never the configuration
	// that components receive.
	//
	// Experimental: this field may change or be removed without notice.
	//
	// The pre-expansion view masks every configopaque field, and every value in a
	// section that has no counterpart in the effective configuration (such as one
	// disabled with `enabled: false`), except where the authored value is a whole
	// ${...} provider reference: a reference names a secret without disclosing it, so
	// preserving it lets a management plane read back and rewrite the field without
	// ever holding its value. These patterns extend that exemption to reference
	// syntaxes the Collector does not resolve itself. A value is preserved only if a
	// pattern matches it in its entirety, so no pattern can expose an interpolated
	// value such as "Bearer ENC[token]".
	//
	// Conversely, a value resolved from such a reference is a secret whatever the
	// type of its field, so the effective view masks every value whose authored or
	// ${...}-expanded form contains a match of any pattern, including values of
	// fields that are not configopaque. A pattern for a provider scheme, such as
	// `\$\{vault:[^}]*\}`, therefore also masks the values that provider resolves.
	// Values that a converter or a component adds, moves or reorders cannot be traced
	// back to their source and are not covered, nor are references in map keys; such
	// values must be configopaque to be masked. A reference resolved before the
	// pre-expansion view is captured, for example by a provider or by whatever wrote
	// the configuration file, is indistinguishable from a literal and is not covered
	// either.
	//
	// A pattern must describe the reference token alone; NewCollector rejects a
	// pattern that does not compile, that is anchored, or that matches the empty
	// string.
	SecretReferencePatterns []string
}

// (Internal note) Collector Lifecycle:
// - New constructs a new Collector.
// - Run starts the collector.
// - Run calls setupConfigurationComponents to handle configuration.
//   If configuration parser fails, collector's config can be reloaded.
//   Collector can be shutdown if parser gets a shutdown error.
// - Run runs runAndWaitForShutdownEvent and waits for a shutdown event.
//   SIGINT and SIGTERM, errors, and (*Collector).Shutdown can trigger the shutdown events.
// - Upon shutdown, pipelines are notified, then pipelines and extensions are shut down.
// - Users can call (*Collector).Shutdown anytime to shut down the collector.

// Collector represents a server providing the OpenTelemetry Collector service.
type Collector struct {
	set            CollectorSettings
	buildZapLogger func(zap.Config, ...zap.Option) (*zap.Logger, error)

	configProvider *ConfigProvider

	// redactor masks the configuration views reported to extensions through
	// extensioncapabilities.ConfigSnapshot.
	redactor redactor
	// expandedConf captures the configuration after ${...} expansion and before
	// any other converter runs. It is nil unless SecretReferencePatterns is set.
	expandedConf *expandedConfCapture

	service *service.Service
	state   *atomic.Int64

	// shutdownChan is used to terminate the collector.
	shutdownChan chan struct{}
	shutdownOnce sync.Once

	// wg is used by Shutdown to wait for Run to complete all cleanup.
	wg sync.WaitGroup

	// signalsChannel is used to receive termination signals from the OS.
	signalsChannel chan os.Signal
	// asyncErrorChannel is used to signal a fatal error from any component.
	asyncErrorChannel          chan error
	bc                         *bufferedCore
	updateConfigProviderLogger func(core zapcore.Core)

	// currentFingerprint holds a fingerprint of the last successfully applied
	// configuration, derived from the raw (pre-decode) configuration map.
	currentFingerprint *configFingerprint
}

// NewCollector creates and returns a new instance of Collector.
func NewCollector(set CollectorSettings) (*Collector, error) {
	red, err := newRedactor(set.SecretReferencePatterns)
	if err != nil {
		return nil, err
	}
	var expandedConf *expandedConfCapture
	if len(set.SecretReferencePatterns) > 0 {
		// Converters run in order after ${...} expansion, so a capture installed
		// first sees the references a distribution's converters later resolve.
		expandedConf = &expandedConfCapture{}
		set.ConfigProviderSettings.ResolverSettings.ConverterFactories = append(
			[]confmap.ConverterFactory{expandedConf.factory()},
			set.ConfigProviderSettings.ResolverSettings.ConverterFactories...,
		)
	}

	bc := newBufferedCore(zapcore.DebugLevel)
	cc := newCollectorCore(bc)
	options := append([]zap.Option{zap.WithCaller(true)}, set.LoggingOptions...)
	logger := zap.New(cc, options...)
	set.ConfigProviderSettings.ResolverSettings.ProviderSettings = confmap.ProviderSettings{Logger: logger}
	set.ConfigProviderSettings.ResolverSettings.ConverterSettings = confmap.ConverterSettings{Logger: logger}

	configProvider, err := NewConfigProvider(set.ConfigProviderSettings)
	if err != nil {
		return nil, err
	}

	state := new(atomic.Int64)
	state.Store(int64(StateStarting))
	return &Collector{
		set:            set,
		buildZapLogger: zap.Config.Build,
		state:          state,
		shutdownChan:   make(chan struct{}),
		// Per signal.Notify documentation, a size of the channel equaled with
		// the number of signals getting notified on is recommended.
		signalsChannel:             make(chan os.Signal, 3),
		asyncErrorChannel:          make(chan error),
		configProvider:             configProvider,
		redactor:                   red,
		expandedConf:               expandedConf,
		bc:                         bc,
		updateConfigProviderLogger: cc.SetCore,
	}, nil
}

// GetState returns current state of the collector server.
func (col *Collector) GetState() State {
	return State(col.state.Load())
}

// Shutdown shuts down the collector server.
// If Run has been called, Shutdown blocks until Run completes all cleanup.
func (col *Collector) Shutdown() {
	col.shutdownOnce.Do(func() {
		close(col.shutdownChan)
	})
	col.wg.Wait()
}

func buildModuleInfo(m map[component.Type]string) map[component.Type]service.ModuleInfo {
	moduleInfo := make(map[component.Type]service.ModuleInfo)
	for k, v := range m {
		moduleInfo[k] = service.ModuleInfo{BuilderRef: v}
	}
	return moduleInfo
}

// setupConfigurationComponents loads the config, creates the graph, and starts the components. If all the steps succeeds it
// sets the col.service with the service currently running.
func (col *Collector) setupConfigurationComponents(ctx context.Context) error {
	col.setCollectorState(StateStarting)

	factories, err := col.set.Factories()
	if err != nil {
		return fmt.Errorf("failed to initialize factories: %w", err)
	}

	cfg, rawConf, err := col.configProvider.getWithConf(ctx, factories)
	if err != nil {
		return fmt.Errorf("failed to get config: %w", err)
	}

	if err = confmap.Validate(cfg); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// Fingerprint the configuration to compare configuration changes. This
	// must happen here before any component can mutate the configuration.
	var fingerprint *configFingerprint
	if partialReloadEnabled() {
		fp, fpErr := fingerprintForPartialReload(rawConf, cfg)
		if fpErr != nil {
			return fpErr
		}
		fingerprint = &fp
	}

	conf := confmap.New()

	if err = conf.Marshal(cfg); err != nil {
		return fmt.Errorf("could not marshal configuration: %w", err)
	}

	// Build a pre-expansion view of the configuration (with provider references
	// such as ${env:FOO} still intact and configopaque.String fields redacted),
	// and mask the values of the effective view that were resolved from a
	// reference declared in SecretReferencePatterns. The pre-expansion view is
	// mirrored against the effective view before that masking: it only ever holds
	// authored text, so further masking would hide references, not secrets.
	authoredConf := col.configProvider.mapResolver.UnexpandedConf()
	unexpandedConf := col.redactor.redactByMirroring(authoredConf, conf)
	effectiveConf := col.redactor.maskReferencedValues(conf, authoredConf, col.expandedConf.last())

	// Wrap the buildZapLogger to append LoggingOptions from collector settings,
	// since service.Settings.LoggingOptions is deprecated.
	buildZapLogger := col.buildZapLogger
	if len(col.set.LoggingOptions) > 0 {
		origBuildZapLogger := buildZapLogger
		buildZapLogger = func(zapCfg zap.Config, opts ...zap.Option) (*zap.Logger, error) {
			opts = append(opts, col.set.LoggingOptions...)
			return origBuildZapLogger(zapCfg, opts...)
		}
	}

	col.service, err = service.New(ctx, service.Settings{
		BuildInfo:      col.set.BuildInfo,
		ConfigSnapshot: extensioncapabilities.NewConfigSnapshot(effectiveConf, unexpandedConf),

		ReceiversConfigs:    cfg.Receivers,
		ReceiversFactories:  factories.Receivers,
		ProcessorsConfigs:   cfg.Processors,
		ProcessorsFactories: factories.Processors,
		ExportersConfigs:    cfg.Exporters,
		ExportersFactories:  factories.Exporters,
		ConnectorsConfigs:   cfg.Connectors,
		ConnectorsFactories: factories.Connectors,
		ExtensionsConfigs:   cfg.Extensions,
		ExtensionsFactories: factories.Extensions,

		ModuleInfos: service.ModuleInfos{
			Receiver:  buildModuleInfo(factories.ReceiverModules),
			Processor: buildModuleInfo(factories.ProcessorModules),
			Exporter:  buildModuleInfo(factories.ExporterModules),
			Extension: buildModuleInfo(factories.ExtensionModules),
			Connector: buildModuleInfo(factories.ConnectorModules),
		},
		AsyncErrorChannel: col.asyncErrorChannel,
		BuildZapLogger:    buildZapLogger,
		TelemetryFactory:  factories.Telemetry,
	}, cfg.Service)
	if err != nil {
		return err
	}
	if col.updateConfigProviderLogger != nil {
		col.updateConfigProviderLogger(col.service.Logger().Core())
	}
	if col.bc != nil {
		x := col.bc.TakeLogs()
		for _, log := range x {
			ce := col.service.Logger().Core().Check(log.Entry, nil)
			if ce != nil {
				ce.Write(log.Context...)
			}
		}
	}

	if !col.set.SkipSettingGRPCLogger {
		grpclog.SetLogger(col.service.Logger())
	}

	if err = col.service.Start(ctx); err != nil {
		return multierr.Combine(err, col.service.Shutdown(ctx))
	}
	if partialReloadEnabled() {
		col.currentFingerprint = fingerprint
	}
	col.setCollectorState(StateRunning)

	return nil
}

func (col *Collector) reloadConfiguration(ctx context.Context) error {
	if partialReloadEnabled() && col.currentFingerprint != nil {
		reloaded, err := col.tryPartialReload(ctx)
		if reloaded && err == nil {
			// Partial reload succeeded; the service keeps running.
			return nil
		}
		if reloaded {
			// Partial reload was attempted but failed mid-way. The graph may
			// be in a partially modified state (some receivers shut down,
			// nodes removed, new nodes without components), so it cannot be
			// resumed or repaired incrementally. Fall back to a full reload
			// below, which discards the existing service and graph entirely
			// and rebuilds from scratch, consistent with how a non-receiver
			// config change is handled.
			col.service.Logger().Warn("Partial reload failed, falling back to full reload", zap.Error(err))
		}
		// Otherwise the change is not eligible for a partial reload; fall through to
		// a full reload.
	}

	col.service.Logger().Warn("Config updated, restart service")
	col.setCollectorState(StateClosing)

	if err := col.service.Shutdown(ctx); err != nil {
		return fmt.Errorf("failed to shutdown the retiring config: %w", err)
	}

	if err := col.setupConfigurationComponents(ctx); err != nil {
		return fmt.Errorf("failed to setup configuration components: %w", err)
	}

	return nil
}

// partialReloadEnabled reports whether any partial reload phase is enabled.
func partialReloadEnabled() bool {
	return service.ReceiverPartialReloadEnabled() || service.ProcessorPartialReloadEnabled() || service.ExporterPartialReloadEnabled()
}

// tryPartialReload reloads only what changed when the change is limited to
// receivers and processors. It returns false if a full reload is needed, and
// true if a partial reload was attempted, with an error if it failed.
func (col *Collector) tryPartialReload(ctx context.Context) (bool, error) {
	factories, err := col.set.Factories()
	if err != nil {
		return false, err
	}

	newCfg, rawConf, err := col.configProvider.getWithConf(ctx, factories)
	if err != nil {
		return false, err
	}

	if validateErr := confmap.Validate(newCfg); validateErr != nil {
		return false, validateErr
	}

	newFingerprint, err := fingerprintForPartialReload(rawConf, newCfg)
	if err != nil {
		return false, err
	}
	oldFingerprint := *col.currentFingerprint

	scope := partialReloadScope{
		receivers:  service.ReceiverPartialReloadEnabled(),
		processors: service.ProcessorPartialReloadEnabled(),
		exporters:  service.ExporterPartialReloadEnabled(),
	}
	if !partialReloadSupported(oldFingerprint, newFingerprint, isConnectorID(newCfg.Connectors), scope) {
		return false, nil
	}

	col.service.Logger().Info("Config updated, performing partial reload")
	applied, err := col.service.Update(ctx,
		changedReceivers(oldFingerprint, newFingerprint),
		newCfg.Receivers,
		factories.Receivers,
		changedProcessors(oldFingerprint, newFingerprint),
		newCfg.Processors,
		factories.Processors,
		changedExporters(oldFingerprint, newFingerprint),
		newCfg.Exporters,
		factories.Exporters,
		newCfg.Service.Pipelines,
	)
	if err != nil {
		return true, fmt.Errorf("partial reload failed: %w", err)
	}
	if !applied {
		// No change was made.
		return false, nil
	}

	col.currentFingerprint = &newFingerprint
	return true, nil
}

func (col *Collector) DryRun(ctx context.Context) error {
	factories, err := col.set.Factories()
	if err != nil {
		return fmt.Errorf("failed to initialize factories: %w", err)
	}

	cfg, err := col.configProvider.Get(ctx, factories)
	if err != nil {
		return fmt.Errorf("failed to get config: %w", err)
	}

	if err := confmap.Validate(cfg); err != nil {
		return err
	}

	return service.Validate(ctx, service.Settings{
		BuildInfo:           col.set.BuildInfo,
		ReceiversConfigs:    cfg.Receivers,
		ReceiversFactories:  factories.Receivers,
		ProcessorsConfigs:   cfg.Processors,
		ProcessorsFactories: factories.Processors,
		ExportersConfigs:    cfg.Exporters,
		ExportersFactories:  factories.Exporters,
		ConnectorsConfigs:   cfg.Connectors,
		ConnectorsFactories: factories.Connectors,
		TelemetryFactory:    factories.Telemetry,
	}, service.Config{
		Pipelines: cfg.Service.Pipelines,
	})
}

func newFallbackLogger(options []zap.Option) (*zap.Logger, error) {
	ec := zap.NewProductionEncoderConfig()
	ec.EncodeTime = zapcore.ISO8601TimeEncoder
	zapCfg := &zap.Config{
		Level:            zap.NewAtomicLevelAt(zapcore.DebugLevel),
		Encoding:         "console",
		EncoderConfig:    ec,
		OutputPaths:      []string{"stderr"},
		ErrorOutputPaths: []string{"stderr"},
	}
	return zapCfg.Build(options...)
}

// Run starts the collector according to the given configuration, and waits for it to complete.
// Consecutive calls to Run are not allowed, Run shouldn't be called once a collector is shut down.
// Sets up the control logic for config reloading and shutdown.
// If Shutdown was called before Run, Run returns nil after cleaning up resources.
func (col *Collector) Run(ctx context.Context) error {
	col.wg.Add(1)
	defer col.wg.Done()

	// If Shutdown was already called, return immediately without starting the service.
	select {
	case <-col.shutdownChan:
		col.setCollectorState(StateClosed)
		if err := col.configProvider.Shutdown(ctx); err != nil {
			return fmt.Errorf("failed to shutdown config provider: %w", err)
		}
		return nil
	default:
	}

	// setupConfigurationComponents is the "main" function responsible for startup
	if err := col.setupConfigurationComponents(ctx); err != nil {
		col.setCollectorState(StateClosed)
		logger, loggerErr := newFallbackLogger(col.set.LoggingOptions)
		if loggerErr != nil {
			return errors.Join(err, fmt.Errorf("unable to create fallback logger: %w", loggerErr))
		}

		if col.bc != nil {
			x := col.bc.TakeLogs()
			for _, log := range x {
				ce := logger.Core().Check(log.Entry, nil)
				if ce != nil {
					ce.Write(log.Context...)
				}
			}
		}

		return err
	}

	// Always notify with SIGHUP for configuration reloading.
	signal.Notify(col.signalsChannel, SIGHUP)
	defer signal.Stop(col.signalsChannel)

	// Only notify with SIGTERM and SIGINT if graceful shutdown is enabled.
	if !col.set.DisableGracefulShutdown {
		signal.Notify(col.signalsChannel, os.Interrupt, SIGTERM)
	}

	// Control loop: selects between channels for various interrupts - when this loop is broken, the collector exits.
	// If a configuration reload fails, we return without waiting for graceful shutdown.
LOOP:
	for {
		select {
		case err := <-col.configProvider.Watch():
			if err != nil {
				col.service.Logger().Error("Config watch failed", zap.Error(err))
				break LOOP
			}
			if err := col.reloadConfiguration(ctx); err != nil {
				return err
			}
		case err := <-col.asyncErrorChannel:
			col.service.Logger().Error("Asynchronous error received, terminating process", zap.Error(err))
			break LOOP
		case s := <-col.signalsChannel:
			col.service.Logger().Info("Received signal from OS", zap.String("signal", s.String()))
			if s != SIGHUP {
				break LOOP
			}
			if err := col.reloadConfiguration(ctx); err != nil {
				return err
			}
		case <-col.shutdownChan:
			col.service.Logger().Info("Received shutdown request")
			break LOOP
		case <-ctx.Done():
			col.service.Logger().Info("Context done, terminating process", zap.Error(ctx.Err()))
			// Call shutdown with background context as the passed in context has been canceled
			return col.shutdown(context.Background()) //nolint:contextcheck
		}
	}
	return col.shutdown(ctx)
}

func (col *Collector) shutdown(ctx context.Context) error {
	col.setCollectorState(StateClosing)

	// Accumulate errors and proceed with shutting down remaining components.
	var errs error

	if err := col.configProvider.Shutdown(ctx); err != nil {
		errs = multierr.Append(errs, fmt.Errorf("failed to shutdown config provider: %w", err))
	}

	// shutdown service
	if err := col.service.Shutdown(ctx); err != nil {
		errs = multierr.Append(errs, fmt.Errorf("failed to shutdown service after error: %w", err))
	}

	col.setCollectorState(StateClosed)

	return errs
}

// setCollectorState provides current state of the collector
func (col *Collector) setCollectorState(state State) {
	col.state.Store(int64(state))
}
