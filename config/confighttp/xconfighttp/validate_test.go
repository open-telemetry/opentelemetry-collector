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
	cleartext := component.MustNewIDWithName("protocol", "cleartext")
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	configs := map[component.ID]component.Config{cleartext: protocolConfig(protocols), plain: struct{}{}}
	resolve := func(id component.ID) (component.Config, bool) {
		cfg, ok := configs[id]
		return cfg, ok
	}
	withTLS := configoptional.Some(configtls.ServerConfig{})
	noTLS := configoptional.None[configtls.ServerConfig]()

	tests := []struct {
		name        string
		tls         configoptional.Optional[configtls.ServerConfig]
		middlewares []component.ID
		wantErr     string
	}{
		{
			name:        "tls_without_protocol_requirement",
			tls:         withTLS,
			middlewares: []component.ID{plain},
		},
		{
			name:        "tls_with_cleartext_requirement",
			tls:         withTLS,
			middlewares: []component.ID{plain, cleartext},
			wantErr:     `middlewares::1::id: middleware "protocol/cleartext" requests unencrypted HTTP/2, but this listener requires TLS`,
		},
		{
			name:        "cleartext_requirement_without_tls",
			tls:         noTLS,
			middlewares: []component.ID{plain, cleartext},
		},
		{
			name:        "unresolved_middleware",
			tls:         noTLS,
			middlewares: []component.ID{plain, component.MustNewID("missing")},
			wantErr:     `middlewares::1::id: references middleware "missing" which is not configured or not enabled in service::extensions`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &confighttp.ServerConfig{TLS: tt.tls}
			for _, id := range tt.middlewares {
				cfg.Middlewares = append(cfg.Middlewares, configmiddleware.Config{ID: id})
			}
			err := ValidateServerMiddlewares(cfg, resolve)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.wantErr)
		})
	}
}
