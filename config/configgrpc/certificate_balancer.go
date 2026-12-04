// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc // import "go.opentelemetry.io/collector/config/configgrpc"

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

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

func init() {
	for _, name := range []string{pickfirst.Name, roundrobin.Name} {
		balancer.Register(certificateBalancerBuilder{balancer.Get(name)})
	}
}

// BuildOptions carries the channel's credentials to its balancer. Keep the
// certificate loader local to that channel, even when targets are identical.
type rotationCredentials struct {
	credentials.TransportCredentials
	interval time.Duration
	load     func(*tls.CertificateRequestInfo) (*tls.Certificate, error)
}

func (c *rotationCredentials) Clone() credentials.TransportCredentials {
	return &rotationCredentials{c.TransportCredentials.Clone(), c.interval, c.load}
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
	current, _ := b.load(nil)
	r := &certificateBalancer{Balancer: child, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(r.done)
		timer := time.NewTimer(b.interval)
		defer timer.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-timer.C:
			}
			next, err := b.load(nil)
			if err == nil && (current == nil || !slices.EqualFunc(current.Certificate, next.Certificate, bytes.Equal)) {
				timer.Reset(time.Nanosecond + rand.N(min(time.Second, b.interval/10+1)))
				select {
				case <-r.stop:
					return
				case <-timer.C:
				}
				r.rotate()
				current = next
			}
			timer.Reset(b.interval)
		}
	}()
	return r
}

type certificateBalancer struct {
	balancer.Balancer
	stop, done chan struct{}
	mu         sync.Mutex
	state      balancer.ClientConnState
	generation uint64
}

func (r *certificateBalancer) Close() {
	close(r.stop)
	<-r.done
	r.Balancer.Close()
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
	return r.publish()
}

func (r *certificateBalancer) rotate() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	if len(r.state.ResolverState.Addresses)+len(r.state.ResolverState.Endpoints) > 0 {
		_ = r.publish()
	}
}

type certificateGenerationKey struct{}

// Transport attributes are part of a gRPC address's identity. Replacing an
// address lets the load balancer drain its SubConn while routing new RPCs.
func (r *certificateBalancer) publish() error {
	state := r.state
	s := &state.ResolverState
	if r.generation != 0 {
		tag := func(addrs []resolver.Address) []resolver.Address {
			out := slices.Clone(addrs)
			for i := range out {
				out[i].Attributes = out[i].Attributes.WithValue(certificateGenerationKey{}, r.generation)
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
