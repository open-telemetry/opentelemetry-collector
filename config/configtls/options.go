// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configtls // import "go.opentelemetry.io/collector/config/configtls"

import "go.opentelemetry.io/collector/component"

type loadTLSConfigOptions struct {
	telemetrySettings *component.TelemetrySettings
}

// LoadTLSConfigOption is an option for LoadTLSConfigWithOptions.
type LoadTLSConfigOption interface {
	apply(*loadTLSConfigOptions)
}

type loadTLSConfigOptionFunc func(*loadTLSConfigOptions)

func (f loadTLSConfigOptionFunc) apply(opts *loadTLSConfigOptions) {
	f(opts)
}

// WithTelemetrySettings sets the telemetry settings used to report client CA file reload errors.
func WithTelemetrySettings(settings *component.TelemetrySettings) LoadTLSConfigOption {
	return loadTLSConfigOptionFunc(func(opts *loadTLSConfigOptions) {
		opts.telemetrySettings = settings
	})
}
