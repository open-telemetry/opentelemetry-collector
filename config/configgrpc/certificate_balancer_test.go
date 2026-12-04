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
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/balancer"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"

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
		times := map[time.Time]bool{}
		for i, r := range watchers[1:] {
			require.Len(t, conns[i+1].updates, 2)
			times[conns[i+1].updates[1]] = true
			r.Close()
		}
		require.Greater(t, len(times), 1)
		before := reads.Load()
		time.Sleep(2 * interval)
		synctest.Wait()
		require.Equal(t, before, reads.Load())
	})
}
