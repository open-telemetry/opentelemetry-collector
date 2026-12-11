// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xconfighttp

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
)

type protocolConfig http.Protocols

func (p protocolConfig) RequiredHTTPServerProtocols() http.Protocols { return http.Protocols(p) }

func TestValidateServerMiddlewares(t *testing.T) {
	plain := component.MustNewID("plain")
	id := component.MustNewIDWithName("protocol", "cleartext")
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	configs := map[component.ID]component.Config{id: protocolConfig(protocols), plain: struct{}{}}
	resolve := func(id component.ID) (component.Config, bool) {
		cfg, ok := configs[id]
		return cfg, ok
	}
	cfg := &confighttp.ServerConfig{
		TLS:         configoptional.Some(configtls.ServerConfig{}),
		Middlewares: []configmiddleware.Config{{ID: plain}},
	}
	require.NoError(t, ValidateServerMiddlewares(cfg, resolve))
	cfg.Middlewares = append(cfg.Middlewares, configmiddleware.Config{ID: id})
	require.EqualError(t, ValidateServerMiddlewares(cfg, resolve), `middlewares::1::id: middleware "protocol/cleartext" requests unencrypted HTTP/2, but this listener requires TLS`)
	cfg.TLS = configoptional.None[configtls.ServerConfig]()
	require.NoError(t, ValidateServerMiddlewares(cfg, resolve))
	delete(configs, id)
	require.EqualError(t, ValidateServerMiddlewares(cfg, resolve), `middlewares::1::id: references middleware "protocol/cleartext" which is not configured or not enabled in service::extensions`)
}
