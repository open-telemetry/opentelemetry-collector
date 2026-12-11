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
	"slices"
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
	"google.golang.org/grpc/balancer/pickfirst"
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

func newTestCertDir(t *testing.T) (string, func(src, dst string)) {
	t.Helper()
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
		require.NoError(t, output.WriteFile("tmp", data, 0o600))
		// Retry briefly in case a concurrent certReloader read holds the target file open on Windows.
		require.Eventually(t, func() bool {
			return output.Rename("tmp", dst) == nil
		}, time.Second, time.Millisecond)
	}
	replace("client.crt", "cert")
	replace("client.key", "key")
	return dir, replace
}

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

			dir, replace := newTestCertDir(t)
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

			var first metadata.MD
			_, err = client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.Header(&first), grpc.WaitForReady(true))
			require.NoError(t, err)
			firstAddr := first.Get("address")
			firstSerial := first.Get("serial")
			require.NotEmpty(t, firstAddr)
			require.NotEmpty(t, firstSerial)

			sameConnection := func() {
				t.Helper()
				require.Never(t, func() bool {
					callCtx, callCancel := context.WithTimeout(ctx, time.Second)
					defer callCancel()
					var md metadata.MD
					_, rpcErr := client.Check(callCtx, &healthpb.HealthCheckRequest{}, grpc.Header(&md), grpc.WaitForReady(true))
					return rpcErr != nil || !slices.Equal(firstAddr, md.Get("address"))
				}, 5*interval, interval, "expected connection address %v to stay unchanged", firstAddr)
			}
			waitForSerial := func(serial string) {
				t.Helper()
				require.EventuallyWithT(t, func(c *assert.CollectT) {
					callCtx, callCancel := context.WithTimeout(ctx, time.Second)
					defer callCancel()
					var md metadata.MD
					_, rpcErr := client.Check(callCtx, &healthpb.HealthCheckRequest{}, grpc.Header(&md), grpc.WaitForReady(true))
					require.NoError(c, rpcErr)
					require.Equal(c, []string{serial}, md.Get("serial"))
				}, 5*time.Second, interval)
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
			waitForSerial(firstSerial[0])
		})
	}
}

type recordedUpdate struct {
	state balancer.ClientConnState
	at    time.Time
}

type recordingBalancer struct {
	balancer.Balancer
	mu           sync.Mutex
	updates      []recordedUpdate
	errs         []error
	resolverErrs []error
	closed       atomic.Int32
}

func (r *recordingBalancer) UpdateClientConnState(s balancer.ClientConnState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.errs) > 0 {
		err := r.errs[0]
		r.errs = r.errs[1:]
		if err != nil {
			return err
		}
	}
	r.updates = append(r.updates, recordedUpdate{state: s, at: time.Now()})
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

func (r *recordingBalancer) snapshotUpdates() []recordedUpdate {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.updates)
}

func (r *recordingBalancer) snapshotResolverErrs() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.resolverErrs)
}

const testWatchInterval = time.Minute

func newTestBalancer(
	t *testing.T,
	logger *zap.Logger,
	load func(*tls.CertificateRequestInfo) (*tls.Certificate, error),
	publishErrs ...error,
) (*certificateBalancer, *recordingBalancer) {
	t.Helper()
	child := &recordingBalancer{errs: publishErrs}
	r := watchCertificates(child, &rotationCredentials{
		interval: testWatchInterval,
		logger:   logger,
		load:     load,
	})
	t.Cleanup(r.Close)
	return r, child
}

func TestCertificateRotationLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var reads atomic.Int64
		var conns []*recordingBalancer
		var watchers []*certificateBalancer
		for range 8 {
			r, cc := newTestBalancer(t, zap.NewNop(), func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				reads.Add(1)
				version := byte(1)
				if time.Since(start) >= testWatchInterval {
					version++
				}
				return &tls.Certificate{Certificate: [][]byte{{version}}}, nil
			})
			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}}}))
			conns = append(conns, cc)
			watchers = append(watchers, r)
		}
		time.Sleep(testWatchInterval)
		synctest.Wait()
		require.EqualValues(t, 2*len(watchers), reads.Load())
		watchers[0].Close()
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, 1, conns[0].updateCount())

		for i, r := range watchers[1:] {
			updates := conns[i+1].snapshotUpdates()
			require.Len(t, updates, 2)
			require.True(t, updates[1].at.After(start.Add(testWatchInterval)))
			require.False(t, updates[1].at.After(start.Add(testWatchInterval+time.Second)))
			r.Close()
		}

		before := reads.Load()
		time.Sleep(2 * testWatchInterval)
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

			dir, replace := newTestCertDir(t)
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

func TestCertificateRotationPreservesResolverState(t *testing.T) {
	child := &recordingBalancer{}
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
	updates := child.snapshotUpdates()
	require.Len(t, updates, 41)
	got := updates[len(updates)-1].state.ResolverState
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
			core, logs := observer.New(zap.ErrorLevel)
			var calls atomic.Int32
			var version atomic.Int32
			version.Store(1)
			r, child := newTestBalancer(t, zap.New(core), func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				calls.Add(1)
				return &tls.Certificate{Certificate: [][]byte{{byte(version.Load())}}}, nil
			})

			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))
			require.EqualValues(t, 1, calls.Load())
			require.Empty(t, logs.All())
			require.Equal(t, 1, child.updateCount())

			time.Sleep(testWatchInterval + time.Second)
			synctest.Wait()
			require.Equal(t, 1, child.updateCount())

			version.Store(2)
			time.Sleep(testWatchInterval + time.Second)
			synctest.Wait()
			require.Equal(t, 2, child.updateCount())
			require.Empty(t, logs.All())
		})
	})

	t.Run("initial load failure recovers without unnecessary rotation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			core, logs := observer.New(zap.ErrorLevel)
			errLoadA := errors.New("disk read failed")
			errLoadB := errors.New("permission denied")
			var calls atomic.Int32
			r, child := newTestBalancer(t, zap.New(core), func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				switch calls.Add(1) {
				case 1, 2:
					return nil, errLoadA
				case 3:
					return nil, errLoadB
				case 4, 5:
					return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
				case 6:
					return &tls.Certificate{Certificate: [][]byte{{2}}}, nil
				default:
					return nil, errLoadB
				}
			})

			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))
			require.EqualValues(t, 1, calls.Load())
			require.Len(t, logs.All(), 1)
			require.Contains(t, logs.All()[0].Message, "Failed to load TLS client certificate")

			// Repeated identical load errors do not flood logs.
			time.Sleep(testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 2, calls.Load())
			require.Len(t, logs.All(), 1)

			// A changed load error is logged.
			time.Sleep(testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 3, calls.Load())
			require.Len(t, logs.All(), 2)
			require.Contains(t, logs.All()[1].ContextMap()["error"], errLoadB.Error())
			require.Equal(t, 1, child.updateCount())

			// First successful load establishes baseline without rotating.
			time.Sleep(testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 4, calls.Load())
			require.Equal(t, 1, child.updateCount())

			// Next tick with the same certificate does not rotate either.
			time.Sleep(testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 5, calls.Load())
			require.Equal(t, 1, child.updateCount())

			// Subsequent change after recovery rotates once.
			time.Sleep(testWatchInterval + time.Second)
			synctest.Wait()
			require.EqualValues(t, 6, calls.Load())
			require.Equal(t, 2, child.updateCount())

			// Load error after recovery logs again even if it matches a previously seen error.
			time.Sleep(testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 7, calls.Load())
			require.Len(t, logs.All(), 3)
			require.Contains(t, logs.All()[2].ContextMap()["error"], errLoadB.Error())
		})
	})

	t.Run("nil certificate without error is logged and retried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			core, logs := observer.New(zap.ErrorLevel)
			var calls atomic.Int32
			r, child := newTestBalancer(t, zap.New(core), func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				if calls.Add(1) == 1 {
					return nil, nil
				}
				return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
			})

			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))
			require.Len(t, logs.All(), 1)

			time.Sleep(testWatchInterval + time.Second)
			synctest.Wait()
			require.EqualValues(t, 2, calls.Load())
			require.Equal(t, 1, child.updateCount())
		})
	})
}

func TestCertificateWatcherPublishFailureAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		core, logs := observer.New(zap.ErrorLevel)
		errPublishA := errors.New("child rejected resolver state")
		errPublishB := errors.New("child unavailable")
		var certVersion atomic.Int32
		certVersion.Store(1)

		// Sequence:
		// 1. initial UpdateClientConnState -> nil
		// 2. cert=2 rotate #1 -> errPublishA (logged)
		// 3. cert=2 rotate #2 -> errPublishA (deduped)
		// 4. cert=2 rotate #3 -> errPublishB (changed error logged)
		// 5. cert=1 unchanged tick -> resets rotate error state
		// 6. cert=2 rotate #4 -> errPublishB (logged again after unchanged reset)
		// 7. cert=2 rotate #5 -> nil (succeeds -> gen 1)
		// 8. cert=3 rotate #6 -> errPublishB (logged immediately after previous success)
		// 9. cert=3 rotate #7 -> nil (succeeds -> gen 2)
		r, child := newTestBalancer(
			t,
			zap.New(core),
			func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &tls.Certificate{Certificate: [][]byte{{byte(certVersion.Load())}}}, nil
			},
			nil,
			errPublishA,
			errPublishA,
			errPublishB,
			errPublishB,
			nil,
			errPublishB,
			nil,
		)

		addr := resolver.Address{Addr: "one", Attributes: attributes.New("keep", "yes")}
		require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
			ResolverState: resolver.State{Addresses: []resolver.Address{addr}},
		}))
		require.Len(t, child.snapshotUpdates(), 1)

		// Change certificate once and leave it unchanged across retries.
		certVersion.Store(2)
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()

		// Publication failed: generation and accepted certificate stay unchanged, error logged once.
		updates := child.snapshotUpdates()
		require.Len(t, updates, 1)
		require.Nil(t, updates[0].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Len(t, logs.All(), 1)
		require.Contains(t, logs.All()[0].Message, "Failed to rotate gRPC client connections")

		// Next tick retries without certificate changes; repeated identical error is not logged again.
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotUpdates(), 1)
		require.Len(t, logs.All(), 1)

		// Changed rotation error message is logged.
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotUpdates(), 1)
		require.Len(t, logs.All(), 2)
		require.Contains(t, logs.All()[1].ContextMap()["error"], errPublishB.Error())

		// Reverting to the baseline certificate enters the unchanged branch and resets rotation error state.
		certVersion.Store(1)
		time.Sleep(testWatchInterval)
		synctest.Wait()
		require.Len(t, child.snapshotUpdates(), 1)

		// Changing the certificate again logs the same error after the unchanged reset.
		certVersion.Store(2)
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotUpdates(), 1)
		require.Len(t, logs.All(), 3)

		// Next tick succeeds without another certificate modification.
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()
		updates = child.snapshotUpdates()
		require.Len(t, updates, 2)
		require.Equal(t, uint64(1), updates[1].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Equal(t, "yes", updates[1].state.ResolverState.Addresses[0].Attributes.Value("keep"))

		// Subsequent failure immediately after a successful rotation is logged again.
		certVersion.Store(3)
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()
		require.Len(t, child.snapshotUpdates(), 2)
		require.Len(t, logs.All(), 4)

		// Final retry succeeds with generation 2 (failed attempts did not advance generation).
		time.Sleep(testWatchInterval + time.Second)
		synctest.Wait()
		updates = child.snapshotUpdates()
		require.Len(t, updates, 3)
		require.Equal(t, uint64(2), updates[2].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
	})
}

func TestCertificateBalancerRotateGeneration(t *testing.T) {
	t.Run("rotates with available addresses and preserves progression across failures", func(t *testing.T) {
		errPublish := errors.New("publish failed")
		child := &recordingBalancer{errs: []error{nil, nil, errPublish, nil, nil}}
		r := &certificateBalancer{Balancer: child}

		require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
			ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "one"}}},
		}))
		require.Equal(t, uint64(0), r.generation)

		// Successful rotation bumps generation to 1.
		require.NoError(t, r.rotate())
		require.Equal(t, uint64(1), r.generation)

		// Failed publish returns error and keeps generation at 1.
		require.ErrorIs(t, r.rotate(), errPublish)
		require.Equal(t, uint64(1), r.generation)

		// Subsequent rotations continue cleanly at 2 then 3 without skipping.
		require.NoError(t, r.rotate())
		require.Equal(t, uint64(2), r.generation)
		require.NoError(t, r.rotate())
		require.Equal(t, uint64(3), r.generation)

		updates := child.snapshotUpdates()
		require.Len(t, updates, 4)
		require.Nil(t, updates[0].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Equal(t, uint64(1), updates[1].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Equal(t, uint64(2), updates[2].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
		require.Equal(t, uint64(3), updates[3].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
	})

	t.Run("rotates with endpoints only", func(t *testing.T) {
		child := &recordingBalancer{}
		r := &certificateBalancer{Balancer: child}

		require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
			ResolverState: resolver.State{
				Endpoints: []resolver.Endpoint{{Addresses: []resolver.Address{{Addr: "one"}}}},
			},
		}))
		require.NoError(t, r.rotate())
		require.Equal(t, uint64(1), r.generation)

		updates := child.snapshotUpdates()
		require.Len(t, updates, 2)
		require.Equal(t, uint64(1), updates[1].state.ResolverState.Endpoints[0].Addresses[0].Attributes.Value(certificateGenerationKey{}))
	})

	t.Run("rotate without addresses bumps generation without publishing", func(t *testing.T) {
		child := &recordingBalancer{}
		r := &certificateBalancer{Balancer: child}

		require.NoError(t, r.rotate())
		require.NoError(t, r.rotate())
		require.Equal(t, uint64(2), r.generation)
		require.Empty(t, child.snapshotUpdates())

		require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
			ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "one"}}},
		}))
		updates := child.snapshotUpdates()
		require.Len(t, updates, 1)
		require.Equal(t, uint64(2), updates[0].state.ResolverState.Addresses[0].Attributes.Value(certificateGenerationKey{}))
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
			var version atomic.Int32
			version.Store(1)
			var reads atomic.Int64
			r, child := newTestBalancer(t, zap.NewNop(), func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				reads.Add(1)
				return &tls.Certificate{Certificate: [][]byte{{byte(version.Load())}}}, nil
			})
			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))

			version.Store(2)
			time.Sleep(testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 2, reads.Load())
			require.Equal(t, 1, child.updateCount())

			r.Close()
			r.Close()
			require.EqualValues(t, 1, child.closed.Load())

			time.Sleep(2 * testWatchInterval)
			synctest.Wait()
			require.EqualValues(t, 2, reads.Load())
			require.Equal(t, 1, child.updateCount())
		})
	})

	t.Run("shutdown during polling stops cleanly with no further publications", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var reads atomic.Int64
			r, child := newTestBalancer(t, zap.NewNop(), func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				reads.Add(1)
				return &tls.Certificate{Certificate: [][]byte{{1}}}, nil
			})
			require.NoError(t, r.UpdateClientConnState(balancer.ClientConnState{
				ResolverState: resolver.State{Addresses: []resolver.Address{{Addr: "localhost:4317"}}},
			}))

			time.Sleep(testWatchInterval / 2)
			synctest.Wait()
			r.Close()
			require.EqualValues(t, 1, child.closed.Load())

			time.Sleep(2 * testWatchInterval)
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
	require.Equal(t, []error{errTest}, child.snapshotResolverErrs())
}

type inspectCredsBalancerBuilder struct {
	name    string
	onBuild func(balancer.BuildOptions)
}

func (b *inspectCredsBalancerBuilder) Name() string { return b.name }

func (b *inspectCredsBalancerBuilder) Build(cc balancer.ClientConn, opts balancer.BuildOptions) balancer.Balancer {
	if b.onBuild != nil {
		b.onBuild(opts)
	}
	return balancer.Get(pickfirst.Name).Build(cc, opts)
}

var (
	registerCustomBalancersOnce sync.Once
	customBalancerBuilds        atomic.Int32
	customBalancerSawRotation   atomic.Bool
)

func ensureCustomNoRotationBalancer() {
	registerCustomBalancersOnce.Do(func() {
		balancer.Register(&inspectCredsBalancerBuilder{
			name: "custom_no_rotation_balancer",
			onBuild: func(opts balancer.BuildOptions) {
				customBalancerBuilds.Add(1)
				if _, ok := opts.DialCreds.(*rotationCredentials); ok {
					customBalancerSawRotation.Store(true)
				}
			},
		})
	})
}

func TestClientCertificateRotationEligibility(t *testing.T) {
	dummyLoader := func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return &tls.Certificate{}, nil
	}
	tlsWithCert := &tls.Config{GetClientCertificate: dummyLoader}
	tlsWithoutCert := &tls.Config{}

	t.Run("supportsCertificateRotation", func(t *testing.T) {
		for _, tc := range []struct {
			balancerName string
			supported    bool
		}{
			{balancerName: "", supported: true},
			{balancerName: pickfirst.Name, supported: true},
			{balancerName: DefaultBalancerName, supported: true},
			{balancerName: "custom_no_rotation_balancer", supported: false},
		} {
			cfg := NewDefaultClientConfig()
			cfg.BalancerName = tc.balancerName
			assert.Equal(t, tc.supported, cfg.supportsCertificateRotation(), tc.balancerName)
		}
	})

	t.Run("rotatesClientCertificates", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			mutate   func(*ClientConfig)
			tlsCfg   *tls.Config
			expected bool
		}{
			{
				name:     "tls disabled",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.Insecure = true },
				tlsCfg:   nil,
				expected: false,
			},
			{
				name:     "zero reload interval",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.ReloadInterval = 0 },
				tlsCfg:   tlsWithCert,
				expected: false,
			},
			{
				name:     "negative reload interval",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.ReloadInterval = -time.Second },
				tlsCfg:   tlsWithCert,
				expected: false,
			},
			{
				name: "no client certificate files",
				mutate: func(cfg *ClientConfig) {
					cfg.TLS.CertFile = ""
					cfg.TLS.KeyFile = ""
					cfg.TLS.CertPem = "pem"
					cfg.TLS.KeyPem = "key"
				},
				tlsCfg:   tlsWithCert,
				expected: false,
			},
			{
				name:     "nil GetClientCertificate",
				mutate:   func(*ClientConfig) {},
				tlsCfg:   tlsWithoutCert,
				expected: false,
			},
			{
				name:     "key file only with empty balancer name",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.CertFile = ""; cfg.BalancerName = "" },
				tlsCfg:   tlsWithCert,
				expected: true,
			},
			{
				name:     "pick_first eligible",
				mutate:   func(cfg *ClientConfig) { cfg.BalancerName = pickfirst.Name },
				tlsCfg:   tlsWithCert,
				expected: true,
			},
			{
				name:     "default balancer eligible",
				mutate:   func(cfg *ClientConfig) { cfg.BalancerName = DefaultBalancerName },
				tlsCfg:   tlsWithCert,
				expected: true,
			},
			{
				name:     "unsupported balancer ineligible",
				mutate:   func(cfg *ClientConfig) { cfg.BalancerName = "custom_no_rotation_balancer" },
				tlsCfg:   tlsWithCert,
				expected: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := NewDefaultClientConfig()
				cfg.TLS.CertFile = "testdata/client.crt"
				cfg.TLS.KeyFile = "testdata/client.key"
				cfg.TLS.ReloadInterval = time.Minute
				tc.mutate(&cfg)
				assert.Equal(t, tc.expected, cfg.rotatesClientCertificates(tc.tlsCfg))
			})
		}
	})

	t.Run("unsupported balancer does not receive rotation credentials", func(t *testing.T) {
		ensureCustomNoRotationBalancer()
		customBalancerBuilds.Store(0)
		customBalancerSawRotation.Store(false)

		cfg := NewDefaultClientConfig()
		cfg.Endpoint = "dns:///127.0.0.1:4317"
		cfg.BalancerName = "custom_no_rotation_balancer"
		cfg.TLS.CertFile = "testdata/client.crt"
		cfg.TLS.KeyFile = "testdata/client.key"
		cfg.TLS.ReloadInterval = time.Minute
		require.NoError(t, cfg.Validate())

		builder := manual.NewBuilderWithScheme("dns")
		builder.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: "127.0.0.1:4317"}}})
		conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(),
			WithGrpcDialOption(grpc.WithResolvers(builder)))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })

		require.Eventually(t, func() bool {
			return customBalancerBuilds.Load() > 0
		}, 5*time.Second, 10*time.Millisecond)
		assert.False(t, customBalancerSawRotation.Load())
	})

	t.Run("caller service config overrides rotation policy", func(t *testing.T) {
		ensureCustomNoRotationBalancer()
		customBalancerBuilds.Store(0)
		customBalancerSawRotation.Store(false)

		cfg := NewDefaultClientConfig()
		cfg.Endpoint = "dns:///127.0.0.1:4317"
		cfg.BalancerName = DefaultBalancerName
		cfg.TLS.CertFile = "testdata/client.crt"
		cfg.TLS.KeyFile = "testdata/client.key"
		cfg.TLS.ReloadInterval = time.Minute
		require.NoError(t, cfg.Validate())

		builder := manual.NewBuilderWithScheme("dns")
		builder.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: "127.0.0.1:4317"}}})
		conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(),
			WithGrpcDialOption(grpc.WithResolvers(builder)),
			WithGrpcDialOption(grpc.WithDefaultServiceConfig(`{"loadBalancingPolicy":"custom_no_rotation_balancer"}`)))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })

		require.Eventually(t, func() bool {
			return customBalancerBuilds.Load() > 0
		}, 5*time.Second, 10*time.Millisecond)
		assert.True(t, customBalancerSawRotation.Load())
	})
}

func TestClientCertificateReloadPreservesResolver(t *testing.T) {
	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "dns:///127.0.0.1:4317"
	cfg.TLS.CertFile = "testdata/client.crt"
	cfg.TLS.KeyFile = "testdata/client.key"
	cfg.TLS.ReloadInterval = time.Minute

	builder := manual.NewBuilderWithScheme("dns")
	var selected atomic.Bool
	builder.BuildCallback = func(resolver.Target, resolver.ClientConn, resolver.BuildOptions) {
		selected.Store(true)
	}
	conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(),
		WithGrpcDialOption(grpc.WithResolvers(builder)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.True(t, selected.Load(), "the caller's DNS resolver should be selected")
}
