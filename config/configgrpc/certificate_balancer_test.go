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
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/attributes"
	"google.golang.org/grpc/balancer"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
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
	mu           sync.Mutex
	updates      []time.Time
	resolverErrs []error
	closed       atomic.Int32
}

func (r *recordingBalancer) UpdateClientConnState(balancer.ClientConnState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, time.Now())
	return nil
}

func (r *recordingBalancer) ResolverError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolverErrs = append(r.resolverErrs, err)
}

func (r *recordingBalancer) Close() {
	r.closed.Add(1)
}

func (r *recordingBalancer) updateCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.updates)
}

func (r *recordingBalancer) updateTimes() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]time.Time, len(r.updates))
	copy(out, r.updates)
	return out
}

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
		require.Equal(t, 1, conns[0].updateCount())

		for i, r := range watchers[1:] {
			updates := conns[i+1].updateTimes()
			require.Len(t, updates, 2)
			require.True(t, updates[1].After(start.Add(interval)))
			require.False(t, updates[1].After(start.Add(interval+time.Second)))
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
	mu     sync.Mutex
	states []balancer.ClientConnState
	errs   []error
}

func (b *stateRecordingBalancer) UpdateClientConnState(s balancer.ClientConnState) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var err error
	if len(b.errs) > 0 {
		err = b.errs[0]
		b.errs = b.errs[1:]
	}
	if err != nil {
		return err
	}
	b.states = append(b.states, s)
	return nil
}

func (*stateRecordingBalancer) Close() {}

func (b *stateRecordingBalancer) snapshotStates() []balancer.ClientConnState {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]balancer.ClientConnState, len(b.states))
	copy(out, b.states)
	return out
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
		wg.Go(func() { assert.NoError(t, r.rotate()) })
		wg.Go(func() { assert.NoError(t, r.UpdateClientConnState(state)) })
	}
	wg.Wait()
	states := child.snapshotStates()
	require.Len(t, states, 41)
	got := states[len(states)-1].ResolverState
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

func TestCertificateWatcherInitialLoad(t *testing.T) {
	t.Run("initial load success skips unchanged polling and rotates on change", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const interval = time.Minute
			core, logs := observer.New(zap.ErrorLevel)
			var calls atomic.Int32
			var version atomic.Int32
			version.Store(1)
			child := &recordingBalancer{}
			r := watchCertificates(child, &rotationCredentials{
				interval: interval,
				logger:   zap.New(core),
				load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					calls.Add(1)
					return &tls.Certificate{Certificate: [][]byte{{byte(version.Load())}}}, nil
				},
			})
			defer r.Close()

			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))
			require.EqualValues(t, 1, calls.Load())
			require.Empty(t, logs.All())
			require.Equal(t, 1, child.updateCount())

			time.Sleep(interval + time.Second)
			synctest.Wait()
			require.Equal(t, 1, child.updateCount())

			version.Store(2)
			time.Sleep(interval + time.Second)
			synctest.Wait()
			require.Equal(t, 2, child.updateCount())
			require.Empty(t, logs.All())
		})
	})

	t.Run("initial load failure recovers without unnecessary rotation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const interval = time.Minute
			core, logs := observer.New(zap.ErrorLevel)
			errLoad := errors.New("disk read failed")
			var calls atomic.Int32
			child := &recordingBalancer{}
			r := watchCertificates(child, &rotationCredentials{
				interval: interval,
				logger:   zap.New(core),
				load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					switch calls.Add(1) {
					case 1, 2, 3:
						return nil, errLoad
					case 4, 5:
						return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
					default:
						return &tls.Certificate{Certificate: [][]byte{{2}}}, nil
					}
				},
			})
			defer r.Close()

			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))
			require.EqualValues(t, 1, calls.Load())
			require.Len(t, logs.All(), 1)
			require.Contains(t, logs.All()[0].Message, "Failed to load TLS client certificate")

			// Repeated identical load errors do not flood logs.
			time.Sleep(2 * interval)
			synctest.Wait()
			require.EqualValues(t, 3, calls.Load())
			require.Len(t, logs.All(), 1)
			require.Equal(t, 1, child.updateCount())

			// First successful load establishes baseline without rotating.
			time.Sleep(interval)
			synctest.Wait()
			require.EqualValues(t, 4, calls.Load())
			require.Equal(t, 1, child.updateCount())

			// Next tick with the same certificate does not rotate either.
			time.Sleep(interval)
			synctest.Wait()
			require.EqualValues(t, 5, calls.Load())
			require.Equal(t, 1, child.updateCount())

			// Subsequent change after recovery rotates once.
			time.Sleep(interval + time.Second)
			synctest.Wait()
			require.EqualValues(t, 6, calls.Load())
			require.Equal(t, 2, child.updateCount())
		})
	})

	t.Run("nil certificate without error is logged and retried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const interval = time.Minute
			core, logs := observer.New(zap.ErrorLevel)
			var calls atomic.Int32
			child := &recordingBalancer{}
			r := watchCertificates(child, &rotationCredentials{
				interval: interval,
				logger:   zap.New(core),
				load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					if calls.Add(1) == 1 {
						return nil, nil
					}
					return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
				},
			})
			defer r.Close()

			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))
			require.Len(t, logs.All(), 1)

			time.Sleep(interval + time.Second)
			synctest.Wait()
			require.EqualValues(t, 2, calls.Load())
			require.Equal(t, 1, child.updateCount())
		})
	})
}

func TestCertificateWatcherPublishFailureAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = time.Minute
		core, logs := observer.New(zap.ErrorLevel)
		errPublish := errors.New("child rejected resolver state")
		var certVersion atomic.Int32
		certVersion.Store(1)

		// First update (initial state) succeeds; next two rotations fail; fourth succeeds; fifth fails.
		child := &stateRecordingBalancer{
			errs: []error{nil, errPublish, errPublish, nil, errPublish},
		}
		r := watchCertificates(child, &rotationCredentials{
			interval: interval,
			logger:   zap.New(core),
			load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &tls.Certificate{Certificate: [][]byte{{byte(certVersion.Load())}}}, nil
			},
		})
		defer r.Close()

		addr := resolver.Address{Addr: "one", Attributes: attributes.New("keep", "yes")}
		require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
			ResolverState: resolver.State{Addresses: []resolver.Address{addr}},
		}))
		require.Len(t, child.snapshotStates(), 1)

		// Change certificate once and leave it unchanged across retries.
		certVersion.Store(2)
		time.Sleep(interval + time.Second)
		synctest.Wait()

		// Publication failed: generation and accepted certificate stay unchanged, error logged once.
		states := child.snapshotStates()
		require.Len(t, states, 1)
		require.Nil(t, states[0].ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Len(t, logs.All(), 1)
		require.Contains(t, logs.All()[0].Message, "Failed to rotate gRPC client connections")

		// Next tick retries without certificate changes; repeated identical error is not logged again.
		time.Sleep(interval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotStates(), 1)
		require.Len(t, logs.All(), 1)

		// Third tick succeeds without another certificate modification.
		time.Sleep(interval + time.Second)
		synctest.Wait()
		states = child.snapshotStates()
		require.Len(t, states, 2)
		require.Equal(t, uint64(1), states[1].ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Equal(t, "yes", states[1].ResolverState.Addresses[0].Attributes.Value("keep"))

		// Next tick with same certificate does not trigger another rotation.
		time.Sleep(interval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotStates(), 2)

		// Subsequent failure after a successful rotation is logged again.
		certVersion.Store(3)
		time.Sleep(interval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotStates(), 2)
		require.Len(t, logs.All(), 2)
	})

	t.Run("rotate before addresses arrive increments generation for future state", func(t *testing.T) {
		child := &stateRecordingBalancer{}
		r := &certificateBalancer{Balancer: child}
		require.NoError(t, r.rotate())
		require.Empty(t, child.snapshotStates())

		require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
			ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "one"}}},
		}))
		states := child.snapshotStates()
		require.Len(t, states, 1)
		require.Equal(t, uint64(1), states[0].ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
	})
}

func TestCertificateBalancerSleepAndShutdown(t *testing.T) {
	t.Run("sleep returns true when duration elapses", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := &certificateBalancer{stop: make(chan struct{})}
			res := make(chan bool, 1)
			go func() {
				res <- r.sleep(time.Second)
			}()
			synctest.Wait()
			select {
			case <-res:
				t.Fatal("sleep returned before duration elapsed")
			default:
			}
			time.Sleep(time.Second)
			synctest.Wait()
			require.True(t, <-res)
		})
	})

	t.Run("sleep returns false when stopped while waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := &certificateBalancer{stop: make(chan struct{})}
			res := make(chan bool, 1)
			go func() {
				res <- r.sleep(time.Minute)
			}()
			synctest.Wait()
			close(r.stop)
			synctest.Wait()
			require.False(t, <-res)
		})
	})

	t.Run("sleep returns false when already stopped", func(t *testing.T) {
		r := &certificateBalancer{stop: make(chan struct{})}
		close(r.stop)
		require.False(t, r.sleep(0))
		require.False(t, r.sleep(time.Second))
	})

	t.Run("shutdown during jitter stops cleanly without publishing or leaking", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const interval = time.Minute
			var version atomic.Int32
			version.Store(1)
			var reads atomic.Int64
			child := &recordingBalancer{}
			r := watchCertificates(child, &rotationCredentials{
				interval: interval,
				load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					reads.Add(1)
					return &tls.Certificate{Certificate: [][]byte{{byte(version.Load())}}}, nil
				},
			})
			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))

			version.Store(2)
			time.Sleep(interval)
			synctest.Wait()
			require.EqualValues(t, 2, reads.Load())
			require.Equal(t, 1, child.updateCount())

			r.Close()
			r.Close()
			require.EqualValues(t, 1, child.closed.Load())

			time.Sleep(2 * interval)
			synctest.Wait()
			require.EqualValues(t, 2, reads.Load())
			require.Equal(t, 1, child.updateCount())
		})
	})

	t.Run("shutdown during polling stops cleanly with no further publications", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const interval = time.Minute
			var reads atomic.Int64
			child := &recordingBalancer{}
			r := watchCertificates(child, &rotationCredentials{
				interval: interval,
				load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					reads.Add(1)
					return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
				},
			})
			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))

			time.Sleep(interval / 2)
			synctest.Wait()
			r.Close()
			require.EqualValues(t, 1, child.closed.Load())

			time.Sleep(2 * interval)
			synctest.Wait()
			require.EqualValues(t, 1, reads.Load())
			require.Equal(t, 1, child.updateCount())
		})
	})

	t.Run("rotationDelay handles non-positive interval", func(t *testing.T) {
		r := &certificateBalancer{interval: 0}
		require.Equal(t, time.Nanosecond, r.rotationDelay())
	})
}

type stubBalancerBuilder struct {
	child balancer.Balancer
}

func (b stubBalancerBuilder) Name() string { return "stub" }

func (b stubBalancerBuilder) Build(balancer.ClientConn, balancer.BuildOptions) balancer.Balancer {
	return b.child
}

func TestCertificateBalancerBuilderAndForwarding(t *testing.T) {
	child := &recordingBalancer{}
	builder := certificateBalancerBuilder{stubBalancerBuilder{child: child}}

	// Non-rotation credentials return the child balancer directly without watching.
	built := builder.Build(nil, balancer.BuildOptions{DialCreds: insecure.NewCredentials()})
	require.Same(t, child, built)

	// Clone preserves loader, interval, and logger on rotationCredentials.
	logger := zap.NewNop()
	creds := &rotationCredentials{
		TransportCredentials: insecure.NewCredentials(),
		interval:             time.Minute,
		load: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
		},
		logger: logger,
	}
	cloned, ok := creds.Clone().(*rotationCredentials)
	require.True(t, ok)
	require.NotSame(t, creds, cloned)
	require.Equal(t, creds.interval, cloned.interval)
	require.Same(t, logger, cloned.logger)

	// Rotation credentials wrap the child balancer and forward ResolverError.
	wrapped, ok := builder.Build(nil, balancer.BuildOptions{DialCreds: cloned}).(*certificateBalancer)
	require.True(t, ok)
	t.Cleanup(wrapped.Close)

	errTest := errors.New("resolver failed")
	wrapped.ResolverError(errTest)
	child.mu.Lock()
	errs := append([]error(nil), child.resolverErrs...)
	child.mu.Unlock()
	require.Equal(t, []error{errTest}, errs)
}
