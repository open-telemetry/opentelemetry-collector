// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package requestmiddleware // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/requestmiddleware"

import (
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
	"go.opentelemetry.io/collector/pipeline"
)

type RequestMiddleware interface {
	WrapSender(Settings, sender.Sender[request.Request]) (sender.Sender[request.Request], error)
}

type WrapSenderFunc func(Settings, sender.Sender[request.Request]) (sender.Sender[request.Request], error)

var _ RequestMiddleware = WrapSenderFunc(nil)

func (f WrapSenderFunc) WrapSender(set Settings, next sender.Sender[request.Request]) (sender.Sender[request.Request], error) {
	if f == nil {
		return next, nil
	}
	return f(set, next)
}

type Settings interface {
	private()
}

type settings struct {
	id        component.ID
	signal    pipeline.Signal
	telemetry component.TelemetrySettings
}

var _ Settings = (*settings)(nil)

func NewSettings(id component.ID, signal pipeline.Signal, telemetry component.TelemetrySettings) Settings {
	return &settings{id: id, signal: signal, telemetry: telemetry}
}

func ID(set Settings) component.ID { return set.(*settings).id }

func Signal(set Settings) pipeline.Signal { return set.(*settings).signal }

func TelemetrySettings(set Settings) component.TelemetrySettings { return set.(*settings).telemetry }

func (*settings) private() {}
