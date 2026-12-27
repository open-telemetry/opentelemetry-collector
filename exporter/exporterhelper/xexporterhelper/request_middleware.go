// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xexporterhelper // import "go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper"

import (
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requestmiddleware"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
	"go.opentelemetry.io/collector/pipeline"
)

// Sender sends requests and owns only its own lifecycle, not that of downstream senders.
// Experimental: This API may change without backward compatibility.
type Sender[T any] = sender.Sender[T]

// SendFunc adapts a send function to the Send method of Sender. A nil function succeeds.
// Embed component.StartFunc and component.ShutdownFunc to supply the lifecycle methods.
// Experimental: This API may change without backward compatibility.
type SendFunc[T any] = sender.SendFunc[T]

// RequestMiddleware is an open, optional extension capability discovered during exporter startup.
// WrapSender wraps queued outbound request execution, outside observability, retry, and timeout.
// The first configured middleware is outermost. Each exporter and signal gets its own wrapper.
// New capabilities must use companion interfaces instead of adding methods to this interface.
//
// WrapSender must not start background work before returning successfully. The helper starts
// each returned sender before starting the queue, and shuts it down after draining the queue.
// A wrapper must not call Start or Shutdown on next. Returning next unchanged is supported.
// Send must be safe for concurrent calls, honor cancellation, and allow pending and in-flight
// requests to finish during queue draining, before the wrapper's Shutdown is called.
// The helper does not start or shut down the extension itself; the Collector owns its lifecycle.
// Experimental: This API may change without backward compatibility.
type RequestMiddleware = requestmiddleware.RequestMiddleware

// WrapSenderFunc adapts a function to RequestMiddleware. A nil function returns next unchanged.
// Experimental: This API may change without backward compatibility.
type WrapSenderFunc = requestmiddleware.WrapSenderFunc

// RequestMiddlewareSettings supplies exporter identity, signal, and telemetry settings.
// It is sealed and opaque; construct values with NewRequestMiddlewareSettings.
// Use RequestMiddlewareID, RequestMiddlewareSignal, and RequestMiddlewareTelemetrySettings
// to read its values without adding concrete return types to the interface.
// Experimental: This API may change without backward compatibility.
type RequestMiddlewareSettings = requestmiddleware.Settings

// NewRequestMiddlewareSettings constructs settings for a middleware invocation.
// Experimental: This API may change without backward compatibility.
func NewRequestMiddlewareSettings(id component.ID, signal pipeline.Signal, telemetry component.TelemetrySettings) RequestMiddlewareSettings {
	return requestmiddleware.NewSettings(id, signal, telemetry)
}

// RequestMiddlewareID returns the exporter identity from settings constructed by NewRequestMiddlewareSettings.
// Experimental: This API may change without backward compatibility.
func RequestMiddlewareID(set RequestMiddlewareSettings) component.ID {
	return requestmiddleware.ID(set)
}

// RequestMiddlewareSignal returns the signal from settings constructed by NewRequestMiddlewareSettings.
// Experimental: This API may change without backward compatibility.
func RequestMiddlewareSignal(set RequestMiddlewareSettings) pipeline.Signal {
	return requestmiddleware.Signal(set)
}

// RequestMiddlewareTelemetrySettings returns telemetry from settings constructed by NewRequestMiddlewareSettings.
// Experimental: This API may change without backward compatibility.
func RequestMiddlewareTelemetrySettings(set RequestMiddlewareSettings) component.TelemetrySettings {
	return requestmiddleware.TelemetrySettings(set)
}

var _ RequestMiddleware = WrapSenderFunc(nil)
