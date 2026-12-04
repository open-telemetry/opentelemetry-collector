// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc // import "go.opentelemetry.io/collector/config/configgrpc"

import (
	"bytes"
	"crypto/tls"
	"math/rand/v2"
	"net/url"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc/resolver"
)

type certificateResolverBuilder struct {
	resolver.Builder
	interval time.Duration
	load     func(*tls.CertificateRequestInfo) (*tls.Certificate, error)
}

type authorityResolverBuilder struct {
	resolver.Builder
	resolver.AuthorityOverrider
}

func certificateResolvers(target string, interval time.Duration, load func(*tls.CertificateRequestInfo) (*tls.Certificate, error)) []resolver.Builder {
	var builder resolver.Builder
	if u, err := url.Parse(target); err == nil {
		builder = resolver.Get(u.Scheme)
	}
	builders := []resolver.Builder{builder}
	if builder == nil {
		// NewClient defaults to DNS unless the application set a default
		// scheme. Let gRPC select the appropriate per-channel builder.
		builders = []resolver.Builder{resolver.Get("dns")}
		if scheme := resolver.GetDefaultScheme(); scheme != "dns" {
			builders = append(builders, resolver.Get(scheme))
		}
	}
	var wrapped []resolver.Builder
	for _, child := range builders {
		if child != nil {
			var b resolver.Builder = &certificateResolverBuilder{Builder: child, interval: interval, load: load}
			if authority, ok := child.(resolver.AuthorityOverrider); ok {
				b = authorityResolverBuilder{b, authority}
			}
			wrapped = append(wrapped, b)
		}
	}
	return wrapped
}

func (b *certificateResolverBuilder) Build(t resolver.Target, cc resolver.ClientConn, opts resolver.BuildOptions) (resolver.Resolver, error) {
	current, _ := b.load(nil)
	r := &certificateResolverState{ClientConn: cc}
	child, err := b.Builder.Build(t, r, opts)
	if err != nil {
		return nil, err
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(b.interval)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-timer.C:
			}
			next, err := b.load(nil)
			if err == nil && (current == nil || !slices.EqualFunc(current.Certificate, next.Certificate, bytes.Equal)) {
				timer.Reset(time.Nanosecond + rand.N(min(time.Second, b.interval/10+1)))
				select {
				case <-stop:
					return
				case <-timer.C:
				}
				r.rotate()
				current = next
			}
			timer.Reset(b.interval)
		}
	}()
	return &watchedResolver{Resolver: child, stop: stop, done: done}, nil
}

type watchedResolver struct {
	resolver.Resolver
	stop, done chan struct{}
}

func (r *watchedResolver) Close() {
	close(r.stop)
	<-r.done
	r.Resolver.Close()
}

type certificateResolverState struct {
	resolver.ClientConn
	mu         sync.Mutex
	state      resolver.State
	generation uint64
}

func (r *certificateResolverState) UpdateState(s resolver.State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = s
	return r.publish()
}

func (r *certificateResolverState) NewAddress(addresses []resolver.Address) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = resolver.State{Addresses: addresses, ServiceConfig: r.state.ServiceConfig}
	_ = r.publish()
}

func (r *certificateResolverState) rotate() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	if len(r.state.Addresses)+len(r.state.Endpoints) > 0 {
		_ = r.publish()
	}
}

type certificateGenerationKey struct{}

// Transport attributes are part of a gRPC address's identity. Replacing an
// address lets the load balancer drain its SubConn while routing new RPCs.
func (r *certificateResolverState) publish() error {
	s := r.state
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
	return r.ClientConn.UpdateState(s)
}
