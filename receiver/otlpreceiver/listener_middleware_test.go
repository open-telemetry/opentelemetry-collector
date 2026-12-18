// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlpreceiver

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/extension/extensionmiddleware/extensionmiddlewaretest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/internal/testutil"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"
	"go.opentelemetry.io/collector/pdata/testdata"
)

// TestListenerMiddleware checks that both the gRPC and the HTTP servers create
// their listener through the configured listener middleware extension.
func TestListenerMiddleware(t *testing.T) {
	const gateID = "pkg.configmiddleware.CustomTCPRouting"
	previous := configmiddleware.IsCustomTCPRoutingEnabled()
	require.NoError(t, featuregate.GlobalRegistry().Set(gateID, true))
	t.Cleanup(func() {
		require.NoError(t, featuregate.GlobalRegistry().Set(gateID, previous))
	})

	grpcAddr := testutil.GetAvailableLocalAddress(t)
	httpAddr := testutil.GetAvailableLocalAddress(t)
	id := component.MustNewID("listener")

	cfg := createDefaultConfig().(*Config)
	grpcCfg := cfg.Protocols.GRPC.GetOrInsertDefault()
	grpcCfg.NetAddr.Endpoint = grpcAddr
	grpcCfg.ListenerMiddleware = configoptional.Some(configmiddleware.Config{ID: id})
	httpCfg := cfg.Protocols.HTTP.GetOrInsertDefault()
	httpCfg.ServerConfig.NetAddr.Endpoint = httpAddr
	httpCfg.ServerConfig.ListenerMiddleware = configoptional.Some(configmiddleware.Config{ID: id})

	listened := make(chan string, 2)
	host := hostWithExtensions{
		Host: componenttest.NewNopHost(),
		extensions: map[component.ID]component.Component{id: struct {
			extension.Extension
			extensionmiddleware.GetListenerFunc
		}{
			Extension: extensionmiddlewaretest.NewNop(),
			GetListenerFunc: func(context.Context) (extensionmiddleware.ListenContextFunc, error) {
				return func(ctx context.Context, network, address string) (net.Listener, error) {
					listened <- address
					return (&net.ListenConfig{}).Listen(ctx, network, address)
				}, nil
			},
		}},
	}

	recv := newReceiver(t, componenttest.NewNopTelemetrySettings(), cfg, otlpReceiverID, consumertest.NewNop())
	require.NoError(t, recv.Start(context.Background(), host))
	t.Cleanup(func() { require.NoError(t, recv.Shutdown(context.Background())) })

	assert.ElementsMatch(t, []string{grpcAddr, httpAddr}, []string{<-listened, <-listened})

	req := ptraceotlp.NewExportRequestFromTraces(testdata.GenerateTraces(1))

	cc, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, cc.Close()) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = ptraceotlp.NewGRPCClient(cc).Export(ctx, req)
	require.NoError(t, err)

	body, err := req.MarshalProto()
	require.NoError(t, err)
	resp, err := http.Post("http://"+httpAddr+defaultTracesURLPath, "application/x-protobuf", bytes.NewReader(body))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
}
