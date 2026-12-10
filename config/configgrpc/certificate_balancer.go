// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc // import "go.opentelemetry.io/collector/config/configgrpc"

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc/balancer"
	"google.golang.org/grpc/balancer/pickfirst"
	"google.golang.org/grpc/balancer/roundrobin"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/serviceconfig"
)

// Register separate policies so clients without rotation keep their normal
// balancers. Resolvers and caller-provided service configs retain precedence.
const rotationPrefix = "otel_certificate_"

type certificateGenerationKey struct{}

func init() {
	for _, name := range []string{pickfirst.Name, roundrobin.Name} {
		balancer.Register(certificateBalancerBuilder{balancer.Get(name)})
	}
}

// rotationCredentials carries the channel's TLS credentials and certificate
// reload settings to its balancer through balancer.BuildOptions, keeping
// certificate watching local to that channel even when targets are identical.
type rotationCredentials struct {
	credentials.TransportCredentials
	interval time.Duration
	load     func(*tls.CertificateRequestInfo) (*tls.Certificate, error)
	logger   *zap.Logger
}

func (c *rotationCredentials) Clone() credentials.TransportCredentials {
	return &rotationCredentials{
		TransportCredentials: c.TransportCredentials.Clone(),
		interval:             c.interval,
		load:                 c.load,
		logger:               c.logger,
	}
}

type certificateBalancerBuilder struct{ balancer.Builder }

func (b certificateBalancerBuilder) Name() string { return rotationPrefix + b.Builder.Name() }

func (b certificateBalancerBuilder) ParseConfig(raw json.RawMessage) (serviceconfig.LoadBalancingConfig, error) {
	if parser, ok := b.Builder.(balancer.ConfigParser); ok {
		return parser.ParseConfig(raw)
	}
	return nil, nil
}

func (b certificateBalancerBuilder) Build(cc balancer.ClientConn, opts balancer.BuildOptions) balancer.Balancer {
	child := b.Builder.Build(cc, opts)
	creds, ok := opts.DialCreds.(*rotationCredentials)
	if !ok {
		return child
	}
	return watchCertificates(child, creds)
}

func watchCertificates(child balancer.Balancer, b *rotationCredentials) *certificateBalancer {
	logger := b.logger
	if logger == nil {
		logger = zap.NewNop()
	}
	r := &certificateBalancer{
		Balancer: child,
		interval: b.interval,
		load:     b.load,
		logger:   logger,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	r.current = r.loadCertificate()
	go r.run()
	return r
}

type deduplicatedErrorLogger struct {
	logged bool
	last   string
}

func (e *deduplicatedErrorLogger) log(logger *zap.Logger, msg string, err error) {
	errMsg := err.Error()
	if !e.logged || e.last != errMsg {
		e.logged = true
		e.last = errMsg
		logger.Error(msg, zap.Error(err))
	}
}

func (e *deduplicatedErrorLogger) reset() {
	e.logged = false
	e.last = ""
}

type certificateBalancer struct {
	balancer.Balancer
	interval  time.Duration
	load      func(*tls.CertificateRequestInfo) (*tls.Certificate, error)
	logger    *zap.Logger
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
	current   *tls.Certificate
	loadErr   deduplicatedErrorLogger
	rotateErr deduplicatedErrorLogger

	mu         sync.Mutex
	state      balancer.ClientConnState
	generation uint64
}

func (r *certificateBalancer) Close() {
	r.closeOnce.Do(func() {
		close(r.stop)
		<-r.done
		r.Balancer.Close()
	})
}

func (r *certificateBalancer) run() {
	defer close(r.done)
	for r.sleep(r.interval) {
		next := r.loadCertificate()
		if next == nil {
			continue
		}
		if r.current == nil {
			r.current = next
			continue
		}
		if slices.EqualFunc(r.current.Certificate, next.Certificate, bytes.Equal) {
			r.rotateErr.reset()
			continue
		}
		if !r.sleep(r.rotationDelay()) {
			return
		}
		if err := r.rotate(); err != nil {
			r.rotateErr.log(r.logger, "Failed to rotate gRPC client connections for updated TLS certificate", err)
			continue
		}
		r.rotateErr.reset()
		r.current = next
	}
}

func (r *certificateBalancer) sleep(d time.Duration) bool {
	select {
	case <-r.stop:
		return false
	default:
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-r.stop:
		return false
	case <-timer.C:
		return true
	}
}

func (r *certificateBalancer) rotationDelay() time.Duration {
	if r.interval <= 0 {
		return time.Nanosecond
	}
	return time.Nanosecond + rand.N(min(time.Second, r.interval/10+1))
}

func (r *certificateBalancer) loadCertificate() *tls.Certificate {
	cert, err := r.load(nil)
	if err == nil && cert == nil {
		err = errors.New("TLS client certificate loader returned nil certificate")
	}
	if err != nil {
		r.loadErr.log(r.logger, "Failed to load TLS client certificate", err)
		return nil
	}
	r.loadErr.reset()
	return cert
}

// Serialize timer updates with the callbacks gRPC normally serializes.
func (r *certificateBalancer) ResolverError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Balancer.ResolverError(err)
}

func (r *certificateBalancer) ExitIdle() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Balancer.ExitIdle()
}

func (r *certificateBalancer) UpdateClientConnState(s balancer.ClientConnState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = s
	return r.publish(r.generation)
}

func (r *certificateBalancer) rotate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.state.ResolverState.Addresses)+len(r.state.ResolverState.Endpoints) == 0 {
		r.generation++
		return nil
	}
	nextGen := r.generation + 1
	if err := r.publish(nextGen); err != nil {
		return err
	}
	r.generation = nextGen
	return nil
}

// Transport attributes are part of a gRPC address's identity. Replacing an
// address lets the load balancer drain its SubConn while routing new RPCs.
func (r *certificateBalancer) publish(generation uint64) error {
	state := r.state
	s := &state.ResolverState
	if generation != 0 {
		tag := func(addrs []resolver.Address) []resolver.Address {
			out := slices.Clone(addrs)
			for i := range out {
				out[i].Attributes = out[i].Attributes.WithValue(certificateGenerationKey{}, generation)
			}
			return out
		}
		s.Addresses = tag(s.Addresses)
		s.Endpoints = slices.Clone(s.Endpoints)
		for i := range s.Endpoints {
			s.Endpoints[i].Addresses = tag(s.Endpoints[i].Addresses)
		}
	}
	return r.Balancer.UpdateClientConnState(state)
}
