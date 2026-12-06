// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc // import "go.opentelemetry.io/collector/config/configgrpc"

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/attributes"
	"google.golang.org/grpc/balancer"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"
	"google.golang.org/grpc/serviceconfig"
	"google.golang.org/grpc/status"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
)

func TestClientCertificateRotation(t *testing.T) {
	const interval = 20 * time.Millisecond
	for _, tc := range []struct {
		name               string
		policy             string
		reload             time.Duration
		perChannelResolver bool
	}{
		{"round_robin", "round_robin", interval, false},
		{"pick_first", "pick_first", interval, false},
		{"per_channel_resolver", "pick_first", interval, true},
		{"per_channel_round_robin", "round_robin", interval, true},
		{"disabled", "pick_first", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverPair, err := tls.LoadX509KeyPair("testdata/server.crt", "testdata/server.key")
			require.NoError(t, err)
			var rejectNext atomic.Bool
			rejected := make(chan struct{})
			server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
				Certificates: []tls.Certificate{serverPair},
				ClientAuth:   tls.RequireAnyClientCert,
				MinVersion:   tls.VersionTLS12,
				VerifyConnection: func(tls.ConnectionState) error {
					if rejectNext.Swap(false) {
						close(rejected)
						return errors.New("test handshake rejection")
					}
					return nil
				},
			})), grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				p, _ := peer.FromContext(ctx)
				cert := p.AuthInfo.(credentials.TLSInfo).State.PeerCertificates[0]
				headerErr := grpc.SetHeader(ctx, metadata.Pairs("serial", cert.SerialNumber.String(), "address", p.Addr.String()))
				if headerErr != nil {
					return nil, headerErr
				}
				return handler(ctx, req)
			}))
			hs := health.NewServer()
			healthpb.RegisterHealthServer(server, hs)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			go func() { _ = server.Serve(ln) }()
			t.Cleanup(server.Stop)

			dir := t.TempDir()
			fixtures, err := os.OpenRoot("testdata")
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, fixtures.Close()) })
			output, err := os.OpenRoot(dir)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, output.Close()) })
			replace := func(src, dst string) {
				data, readErr := fixtures.ReadFile(src)
				require.NoError(t, readErr)
				require.NoError(t, output.WriteFile("tmp", data, 0o600))
				require.NoError(t, output.Rename("tmp", dst))
			}
			replace("client.crt", "cert")
			replace("client.key", "key")
			cfg := NewDefaultClientConfig()
			cfg.Endpoint = ln.Addr().String()
			cfg.BalancerName = tc.policy
			if tc.perChannelResolver && tc.policy == "pick_first" {
				cfg.PickFirst = configoptional.Some(PickFirstConfig{ShuffleAddressList: true})
			}
			cfg.TLS.CertFile = filepath.Join(dir, "cert")
			cfg.TLS.KeyFile = filepath.Join(dir, "key")
			cfg.TLS.CAFile = "testdata/ca.crt"
			cfg.TLS.ServerName = "localhost"
			cfg.TLS.ReloadInterval = tc.reload
			var opts []ToClientConnOption
			if tc.perChannelResolver {
				builder := manual.NewBuilderWithScheme("rotation-test")
				builder.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: ln.Addr().String()}}})
				cfg.Endpoint = builder.Scheme() + ":///backend"
				opts = append(opts, WithGrpcDialOption(grpc.WithResolvers(builder)))
			}
			conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(), opts...)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, conn.Close()) })
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			client := healthpb.NewHealthClient(conn)
			read := func() metadata.MD {
				t.Helper()
				var md metadata.MD
				_, rpcErr := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.Header(&md), grpc.WaitForReady(true))
				require.NoError(t, rpcErr)
				return md
			}
			first := read()
			sameConnection := func() {
				for range 5 {
					time.Sleep(interval)
					md := read()
					require.Equal(t, first.Get("address"), md.Get("address"))
				}
			}
			waitForSerial := func(serial string) {
				t.Helper()
				for {
					md := read()
					if md.Get("serial")[0] == serial {
						return
					}
					time.Sleep(interval)
				}
			}
			if tc.reload == 0 {
				replace("server.crt", "cert")
				replace("server.key", "key")
				sameConnection()
				return
			}
			stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
			require.NoError(t, err)
			_, err = stream.Recv()
			require.NoError(t, err)
			replace("client.crt", "cert")
			sameConnection()
			replace("server.key", "key")
			sameConnection()
			rejectNext.Store(true)
			replace("server.crt", "cert")
			select {
			case <-rejected:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			waitForSerial(serverPair.Leaf.SerialNumber.String())
			hs.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
			resp, err := stream.Recv()
			require.NoError(t, err)
			require.Equal(t, healthpb.HealthCheckResponse_NOT_SERVING, resp.Status)
			replace("client.key", "key")
			replace("client.crt", "cert")
			waitForSerial(first.Get("serial")[0])
		})
	}
}

type recordingBalancer struct {
	balancer.Balancer
	updates []time.Time
}

func (r *recordingBalancer) UpdateClientConnState(balancer.ClientConnState) error {
	r.updates = append(r.updates, time.Now())
	return nil
}

func (*recordingBalancer) Close() {}

func TestCertificateRotationLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = time.Minute
		start := time.Now()
		var reads atomic.Int64
		var conns []*recordingBalancer
		var watchers []*certificateBalancer
		for range 8 {
			creds := &rotationCredentials{
				interval: interval,
				load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					reads.Add(1)
					version := byte(1)
					if time.Since(start) >= interval {
						version++
					}
					return &tls.Certificate{Certificate: [][]byte{{version}}}, nil
				},
			}
			cc := &recordingBalancer{}
			r := watchCertificates(cc, creds)
			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}}}))
			conns = append(conns, cc)
			watchers = append(watchers, r)
		}
		time.Sleep(interval)
		synctest.Wait()
		require.EqualValues(t, 2*len(watchers), reads.Load())
		watchers[0].Close()
		time.Sleep(time.Second)
		synctest.Wait()
		require.Len(t, conns[0].updates, 1)

		for i, r := range watchers[1:] {
			require.Len(t, conns[i+1].updates, 2)
			require.True(t, conns[i+1].updates[1].After(start.Add(interval)))
			require.False(t, conns[i+1].updates[1].After(start.Add(interval+time.Second)))
			r.Close()
		}

		before := reads.Load()
		time.Sleep(2 * interval)
		synctest.Wait()
		require.Equal(t, before, reads.Load())
	})
}

func TestClientCertificateHandover(t *testing.T) {
	for _, policy := range []string{"pick_first", "round_robin"} {
		t.Run(policy, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			serverPair, err := tls.LoadX509KeyPair("testdata/server.crt", "testdata/server.key")
			require.NoError(t, err)
			var attempts atomic.Int32
			var rotating atomic.Bool
			rejected := make(chan struct{})
			allow := make(chan struct{})
			var release sync.Once
			t.Cleanup(func() { release.Do(func() { close(allow) }) })
			server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
				Certificates: []tls.Certificate{serverPair},
				ClientAuth:   tls.RequireAnyClientCert,
				MinVersion:   tls.VersionTLS12,
				VerifyConnection: func(tls.ConnectionState) error {
					if !rotating.Load() {
						return nil
					}
					if attempts.Add(1) == 1 {
						close(rejected)
						return errors.New("controlled replacement handshake failure")
					}
					select {
					case <-allow:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				},
			})), grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				p, _ := peer.FromContext(ctx)
				serial := p.AuthInfo.(credentials.TLSInfo).State.PeerCertificates[0].SerialNumber.String()
				if headerErr := grpc.SetHeader(ctx, metadata.Pairs("serial", serial)); headerErr != nil {
					return nil, headerErr
				}
				return handler(ctx, req)
			}))
			hs := health.NewServer()
			healthpb.RegisterHealthServer(server, hs)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			go func() { _ = server.Serve(ln) }()
			t.Cleanup(func() { release.Do(func() { close(allow) }); server.Stop() })
			dir := t.TempDir()
			fixtures, err := os.OpenRoot("testdata")
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, fixtures.Close()) })
			output, err := os.OpenRoot(dir)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, output.Close()) })
			replace := func(src, dst string) {
				t.Helper()
				data, readErr := fixtures.ReadFile(src)
				require.NoError(t, readErr)
				require.NoError(t, output.WriteFile("next", data, 0o600))
				require.NoError(t, output.Rename("next", dst))
			}
			replace("client.crt", "cert")
			replace("client.key", "key")
			cfg := NewDefaultClientConfig()
			cfg.Endpoint = ln.Addr().String()
			cfg.BalancerName = policy
			cfg.TLS.CertFile = filepath.Join(dir, "cert")
			cfg.TLS.KeyFile = filepath.Join(dir, "key")
			cfg.TLS.CAFile = "testdata/ca.crt"
			cfg.TLS.ServerName = "localhost"
			cfg.TLS.ReloadInterval = 20 * time.Millisecond
			conn, err := cfg.ToClientConn(ctx, nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, conn.Close()) })
			client := healthpb.NewHealthClient(conn)
			var first metadata.MD
			_, err = client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true), grpc.Header(&first))
			require.NoError(t, err)
			stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
			require.NoError(t, err)
			_, err = stream.Recv()
			require.NoError(t, err)
			rotating.Store(true)
			replace("server.key", "key")
			replace("server.crt", "cert")
			select {
			case <-rejected:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			for state := conn.GetState(); state != connectivity.TransientFailure; state = conn.GetState() {
				require.True(t, conn.WaitForStateChange(ctx, state), "replacement must reach transient failure")
			}
			// The default call fails promptly, preserving the existing RPC policy.
			_, err = client.Check(ctx, &healthpb.HealthCheckRequest{})
			require.Equal(t, codes.Unavailable, status.Code(err))
			// An RPC already on the old transport continues during replacement.
			hs.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
			response, err := stream.Recv()
			require.NoError(t, err)
			require.Equal(t, healthpb.HealthCheckResponse_NOT_SERVING, response.Status)
			var next metadata.MD
			result := make(chan error, 1)
			go func() {
				_, rpcErr := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.WaitForReady(true), grpc.Header(&next))
				result <- rpcErr
			}()
			release.Do(func() { close(allow) })
			select {
			case rpcErr := <-result:
				require.NoError(t, rpcErr)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			require.Equal(t, []string{serverPair.Leaf.SerialNumber.String()}, next.Get("serial"))
			require.NotEqual(t, first.Get("serial"), next.Get("serial"))
		})
	}
}

type stateRecordingBalancer struct {
	balancer.Balancer
	states []balancer.ClientConnState
}

func (b *stateRecordingBalancer) UpdateClientConnState(s balancer.ClientConnState) error {
	b.states = append(b.states, s)
	return nil
}

func TestCertificateRotationPreservesResolverState(t *testing.T) {
	child := &stateRecordingBalancer{}
	r := &certificateBalancer{Balancer: child}
	sc := &serviceconfig.ParseResult{}
	attr := attributes.New("original", "value")
	state := balancer.ClientConnState{ResolverState: resolver.State{
		Addresses:     []resolver.Address{{Addr: "one", Attributes: attr}, {Addr: "two", Attributes: attr}},
		Endpoints:     []resolver.Endpoint{{Addresses: []resolver.Address{{Addr: "one", Attributes: attr}}}, {Addresses: []resolver.Address{{Addr: "two", Attributes: attr}}}},
		ServiceConfig: sc,
		Attributes:    attr,
	}}
	require.NoError(t, r.UpdateClientConnState(state))
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { r.rotate() })
		wg.Go(func() { assert.NoError(t, r.UpdateClientConnState(state)) })
	}
	wg.Wait()
	require.Len(t, child.states, 41)
	got := child.states[len(child.states)-1].ResolverState
	require.Same(t, sc, got.ServiceConfig)
	require.Same(t, attr, got.Attributes)
	require.Equal(t, uint64(20), r.generation)
	for i, address := range got.Addresses {
		require.Equal(t, state.ResolverState.Addresses[i].Addr, address.Addr)
		require.Equal(t, "value", address.Attributes.Value("original"))
		require.Equal(t, uint64(20), address.Attributes.Value(certificateGenerationKey{}))
		require.Nil(t, state.ResolverState.Addresses[i].Attributes.Value(certificateGenerationKey{}))
	}
	for i, endpoint := range got.Endpoints {
		require.Equal(t, state.ResolverState.Endpoints[i].Addresses[0].Addr, endpoint.Addresses[0].Addr)
		require.Equal(t, "value", endpoint.Addresses[0].Attributes.Value("original"))
		require.Equal(t, uint64(20), endpoint.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Nil(t, state.ResolverState.Endpoints[i].Addresses[0].Attributes.Value(certificateGenerationKey{}))
	}
}
