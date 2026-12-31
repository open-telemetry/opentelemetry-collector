// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package extensioncapabilities provides interfaces that can be implemented by extensions
// to provide additional capabilities.
package extensioncapabilities // import "go.opentelemetry.io/collector/extension/extensioncapabilities"

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/extension"
)

// Dependent is an optional interface that can be implemented by extensions
// that depend on other extensions and must be started only after their dependencies.
// See https://github.com/open-telemetry/opentelemetry-collector/pull/8768 for examples.
type Dependent interface {
	extension.Extension
	Dependencies() []component.ID
}

// PipelineWatcher is an extra interface for Extension hosted by the OpenTelemetry
// Collector that is to be implemented by extensions interested in changes to pipeline
// states. Typically this will be used by extensions that change their behavior if data is
// being ingested or not, e.g.: a k8s readiness probe.
type PipelineWatcher interface {
	// Ready notifies the Extension that all pipelines were built and the
	// receivers were started, i.e.: the service is ready to receive data
	// (note that it may already have received data when this method is called).
	Ready() error

	// NotReady notifies the Extension that all receivers are about to be stopped,
	// i.e.: pipeline receivers will not accept new data.
	// This is sent before receivers are stopped, so the Extension can take any
	// appropriate actions before that happens.
	NotReady() error
}

// ConfigSnapshot provides access to different representations of the Collector's
// configuration.
type ConfigSnapshot interface {
	// Effective returns the Collector's current effective configuration.
	// Sensitive values are masked: configopaque values, and, in a distribution
	// that sets otelcol.CollectorSettings.SecretReferencePatterns, any value
	// resolved from a declared secret reference, whatever its type. A masked
	// value can therefore replace a number, a list or a map, so the returned
	// configuration is meant for reporting and may not decode into component
	// configurations.
	// The returned configuration is owned by the caller.
	Effective() *confmap.Conf

	// Unexpanded returns the Collector's configuration before provider
	// references are expanded and with sensitive fields redacted.
	// The returned configuration is owned by the caller.
	Unexpanded() *confmap.Conf

	unexportedConfigSnapshot()
}

type configSnapshot struct {
	effective  *confmap.Conf
	unexpanded *confmap.Conf
}

// NewConfigSnapshot creates a ConfigSnapshot from the given configuration
// representations.
func NewConfigSnapshot(effective, unexpanded *confmap.Conf) ConfigSnapshot {
	return configSnapshot{
		effective:  cloneConf(effective),
		unexpanded: cloneConf(unexpanded),
	}
}

func (cs configSnapshot) unexportedConfigSnapshot() {}

func (cs configSnapshot) Effective() *confmap.Conf {
	return cloneConf(cs.effective)
}

func (cs configSnapshot) Unexpanded() *confmap.Conf {
	return cloneConf(cs.unexpanded)
}

func cloneConf(conf *confmap.Conf) *confmap.Conf {
	if conf == nil {
		return nil
	}
	return confmap.NewFromStringMap(conf.ToStringMap())
}

// ConfigSnapshotWatcher is an interface that should be implemented by an
// extension that wishes to be notified of the Collector's configuration.
type ConfigSnapshotWatcher interface {
	// NotifyConfigSnapshot notifies the extension of the Collector's current
	// configuration. The provided ConfigSnapshot returns configuration instances
	// owned by the extension.
	NotifyConfigSnapshot(ctx context.Context, configSnapshot ConfigSnapshot) error
}

// ComponentStatusWatcher is an extra interface for Extension hosted by the OpenTelemetry
// Collector that is to be implemented by extensions interested in changes to component
// status.
type ComponentStatusWatcher interface {
	// Changed notifies about a change in the source component status.
	// Extensions that implement this interface must be ready that Changed
	// may be called before, after or concurrently with calls to Component.Start() and Component.Shutdown().
	// The function may be called concurrently with itself.
	Changed(source *componentstatus.InstanceID, event *componentstatus.Event)
}
