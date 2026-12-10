// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal // import "go.opentelemetry.io/collector/config/confighttp/internal"

import (
	"fmt"
	"net/http"

	"go.opentelemetry.io/collector/component"
)

// ValidateMiddlewareProtocols reports a conflict between the protocols that
// the middleware at index i requests and the listener's TLS settings.
func ValidateMiddlewareProtocols(i int, id component.ID, tlsEnabled bool, protocols http.Protocols) error {
	if tlsEnabled && protocols.UnencryptedHTTP2() {
		return fmt.Errorf("middlewares::%d::id: middleware %q requests unencrypted HTTP/2, but this listener requires TLS", i, id)
	}
	return nil
}
