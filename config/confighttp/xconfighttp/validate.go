// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xconfighttp // import "go.opentelemetry.io/collector/config/confighttp/xconfighttp"

import (
	"fmt"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/confighttp/internal"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
)

// ValidateServerMiddlewares checks the server's middlewares against their
// extension configurations without constructing the extensions. resolve
// returns the configuration of an extension that is configured and enabled.
// It reports middlewares that resolve cannot find and protocol requirements,
// declared with extensionmiddleware.HTTPServerProtocolConfig, that conflict
// with the server's TLS settings.
//
// Error messages start with the key path within the server configuration,
// such as "middlewares::0::id".
func ValidateServerMiddlewares(sc *confighttp.ServerConfig, resolve func(component.ID) (component.Config, bool)) error {
	for i, m := range sc.Middlewares {
		cfg, found := resolve(m.ID)
		if !found {
			return fmt.Errorf("middlewares::%d::id: references middleware %q which is not configured or not enabled in service::extensions", i, m.ID)
		}
		if decl, ok := cfg.(extensionmiddleware.HTTPServerProtocolConfig); ok {
			if err := internal.ValidateMiddlewareProtocols(i, m.ID, sc.TLS.HasValue(), decl.RequiredHTTPServerProtocols()); err != nil {
				return err
			}
		}
	}
	return nil
}
