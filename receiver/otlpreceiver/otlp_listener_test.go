// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlpreceiver

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/extension/extensionmiddleware/extensionmiddlewaretest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/internal/testutil"
)

func TestOTLPReceiverHTTPCustomListener(t *testing.T) {
	gateID := "pkg.configmiddleware.CustomTCPRouting"
	previous := configmiddleware.IsCustomTCPRoutingEnabled()
	t.Cleanup(func() {
		require.NoError(t, featuregate.GlobalRegistry().Set(gateID, previous))
	})
	require.NoError(t, featuregate.GlobalRegistry().Set(gateID, true))

	id := component.MustNewID("listener")
	netAddr := confignet.AddrConfig{Transport: confignet.TransportTypeTCP, Endpoint: testutil.GetAvailableLocalAddress(t)}
	called := make(chan confignet.AddrConfig, 1)
	extensions := map[component.ID]component.Component{id: struct {
		extension.Extension
		extensionmiddleware.GetListenerFunc
	}{
		Extension: extensionmiddlewaretest.NewNop(),
		GetListenerFunc: func(context.Context) (extensionmiddleware.ListenContextFunc, error) {
			return func(ctx context.Context, network, address string) (net.Listener, error) {
				called <- confignet.AddrConfig{Transport: confignet.TransportType(network), Endpoint: address}
				return (&net.ListenConfig{}).Listen(ctx, network, address)
			}, nil
		},
	}}

	cfg := &Config{
		Protocols: Protocols{
			HTTP: configoptional.Some(HTTPConfig{
				ServerConfig: confighttp.ServerConfig{
					NetAddr:            netAddr,
					ListenerMiddleware: configoptional.Some(configmiddleware.Config{ID: id}),
				},
				TracesURLPath:  defaultTracesURLPath,
				MetricsURLPath: defaultMetricsURLPath,
				LogsURLPath:    defaultLogsURLPath,
			}),
		},
	}

	recv := newReceiver(t, componenttest.NewNopTelemetrySettings(), cfg, otlpReceiverID, consumertest.NewNop())
	host := hostWithExtensions{
		Host:       componenttest.NewNopHost(),
		extensions: extensions,
	}
	require.NoError(t, recv.Start(context.Background(), host))
	t.Cleanup(func() { require.NoError(t, recv.Shutdown(context.Background())) })

	select {
	case listenerAddr := <-called:
		require.Equal(t, netAddr, listenerAddr)
	case <-time.After(time.Second):
		require.Fail(t, "timed out waiting for custom listener")
	}
}
