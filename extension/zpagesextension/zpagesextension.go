// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package zpagesextension // import "go.opentelemetry.io/collector/extension/zpagesextension"

import (
	"cmp"
	"context"
	"errors"
	"expvar"
	"net/http"
	"path"

	"go.opentelemetry.io/contrib/zpages"
	traceSdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/extension/extensioncapabilities"
	"go.opentelemetry.io/collector/extension/zpagesextension/internal/supportbundle"
	"go.opentelemetry.io/collector/featuregate"
)

const (
	tracezPath  = "tracez"
	expvarzPath = "expvarz"
	// The version lets a later breaking change use a new path.
	supportBundlePath = "v1/supportbundle"
)

type zpagesExtension struct {
	config              *Config
	telemetry           component.TelemetrySettings
	buildInfo           component.BuildInfo
	zpagesSpanProcessor *zpages.SpanProcessor
	server              *http.Server
	stopCh              chan struct{}

	// The host sends the config before or after Start. It is nil when the
	// config disables the gatherer, so that the extension keeps no config
	// that a bundle cannot use.
	configGatherer *supportbundle.ConfigGatherer
}

var _ extensioncapabilities.ConfigSnapshotWatcher = (*zpagesExtension)(nil)

// registerableTracerProvider is a tracer that supports
// the SDK methods RegisterSpanProcessor and UnregisterSpanProcessor.
//
// We use an interface instead of casting to the SDK tracer type to support tracer providers
// that extend the SDK.
type registerableTracerProvider interface {
	// RegisterSpanProcessor adds the given SpanProcessor to the list of SpanProcessors.
	// https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace#TracerProvider.RegisterSpanProcessor.
	RegisterSpanProcessor(SpanProcessor traceSdk.SpanProcessor)

	// UnregisterSpanProcessor removes the given SpanProcessor from the list of SpanProcessors.
	// https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace#TracerProvider.UnregisterSpanProcessor.
	UnregisterSpanProcessor(SpanProcessor traceSdk.SpanProcessor)
}

func (zpe *zpagesExtension) Start(ctx context.Context, host component.Host) error {
	zPagesMux := http.NewServeMux()

	tp := zpe.telemetry.TracerProvider
	// If the TracerProvider was wrapped by the service implementation, access the underlying SDK provider
	for {
		wrapped, ok := tp.(interface{ Unwrap() trace.TracerProvider })
		if !ok {
			break
		}
		tp = wrapped.Unwrap()
	}

	sdktracer, ok := tp.(registerableTracerProvider)
	if ok {
		sdktracer.RegisterSpanProcessor(zpe.zpagesSpanProcessor)
		zPagesMux.Handle(path.Join("/debug", tracezPath), zpages.NewTracezHandler(zpe.zpagesSpanProcessor))
		zpe.telemetry.Logger.Info("Registered zPages span processor on tracer provider")
	} else {
		zpe.telemetry.Logger.Warn("zPages span processor registration is not available")
	}

	if zpe.config.Expvar.Enabled {
		zPagesMux.Handle(path.Join("/debug", expvarzPath), expvar.Handler())
		zpe.telemetry.Logger.Info("Registered zPages expvar handler")
	}

	if zpe.config.SupportBundle.HasValue() {
		zPagesMux.Handle(path.Join("/debug", supportBundlePath), zpe.newBundleGenerator(zpe.config.SupportBundle.Get()))
		zpe.telemetry.Logger.Info("Registered zPages support bundle handler")
	}

	hostZPages, ok := host.(interface {
		RegisterZPages(mux *http.ServeMux, pathPrefix string)
	})
	if ok {
		hostZPages.RegisterZPages(zPagesMux, "/debug")
		zpe.telemetry.Logger.Info("Registered Host's zPages")
	} else {
		zpe.telemetry.Logger.Warn("Host's zPages not available")
	}

	// Start the listener here so we can have earlier failure if port is
	// already in use.
	ln, err := zpe.config.ServerConfig.ToListener(ctx)
	if err != nil {
		return err
	}

	zpe.telemetry.Logger.Info("Starting zPages extension", zap.Any("config", zpe.config))
	zpe.server, err = zpe.config.ServerConfig.ToServer(ctx, host.GetExtensions(), zpe.telemetry, zPagesMux)
	if err != nil {
		return err
	}
	zpe.stopCh = make(chan struct{})
	go func() {
		defer close(zpe.stopCh)

		if errHTTP := zpe.server.Serve(ln); errHTTP != nil && !errors.Is(errHTTP, http.ErrServerClosed) {
			componentstatus.ReportStatus(host, componentstatus.NewFatalErrorEvent(errHTTP))
		}
	}()

	return nil
}

func (zpe *zpagesExtension) Shutdown(context.Context) error {
	if zpe.server == nil {
		return nil
	}
	err := zpe.server.Close()
	if zpe.stopCh != nil {
		<-zpe.stopCh
	}

	sdktracer, ok := zpe.telemetry.TracerProvider.(registerableTracerProvider)
	if ok {
		sdktracer.UnregisterSpanProcessor(zpe.zpagesSpanProcessor)
		zpe.telemetry.Logger.Info("Unregistered zPages span processor on tracer provider")
	} else {
		zpe.telemetry.Logger.Warn("zPages span processor registration is not available")
	}

	return err
}

func (zpe *zpagesExtension) newBundleGenerator(cfg *SupportBundleConfig) *supportbundle.Bundler {
	resource := map[string]string{}
	for k, v := range zpe.telemetry.Resource.Attributes().All() {
		resource[k] = v.AsString()
	}
	return supportbundle.NewBundler(
		supportbundle.Settings{
			ArchiveName: archiveName(cfg.ArchiveName, zpe.buildInfo.Command),
			BuildInfo:   zpe.buildInfo,
			Resource:    resource,
			Logger:      zpe.telemetry.Logger,
		},
		[]supportbundle.Entry{
			{Gatherer: supportbundle.PProfGatherer{}, Enabled: cfg.Gatherers.PProf.HasValue()},
			{Gatherer: supportbundle.FeatureGatesGatherer{Registry: featuregate.GlobalRegistry()}, Enabled: cfg.Gatherers.FeatureGates.HasValue()},
			{Gatherer: supportbundle.BuildInfoGatherer{}, Enabled: cfg.Gatherers.BuildInfo.HasValue()},
			// A disabled gatherer still needs an entry, so that the manifest can
			// tell why it was skipped.
			{Gatherer: cmp.Or(zpe.configGatherer, &supportbundle.ConfigGatherer{}), Enabled: cfg.Gatherers.Config.HasValue()},
		},
	)
}

// archiveName uses the command name when the config sets no name, so that each
// distribution gets its own default name.
func archiveName(configured, command string) string {
	if configured != "" {
		return configured
	}
	if !validFileName(command) {
		command = "otel"
	}
	return command + "-support-bundle"
}

// NotifyConfigSnapshot implements extensioncapabilities.ConfigSnapshotWatcher.
func (zpe *zpagesExtension) NotifyConfigSnapshot(_ context.Context, snapshot extensioncapabilities.ConfigSnapshot) error {
	if zpe.configGatherer != nil {
		// Only the unexpanded config is safe to share. The expanded config can
		// hold secrets from provider references.
		zpe.configGatherer.SetUnexpanded(snapshot.Unexpanded())
	}
	return nil
}

func newServer(config *Config, telemetry component.TelemetrySettings, buildInfo component.BuildInfo) *zpagesExtension {
	zpe := &zpagesExtension{
		config:              config,
		telemetry:           telemetry,
		buildInfo:           buildInfo,
		zpagesSpanProcessor: zpages.NewSpanProcessor(),
	}
	if config.SupportBundle.HasValue() && config.SupportBundle.Get().Gatherers.Config.HasValue() {
		zpe.configGatherer = &supportbundle.ConfigGatherer{}
	}
	return zpe
}
