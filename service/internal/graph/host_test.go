// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/service/extensions"
)

func TestHost_NotifyComponentStatusChange_ReportersNeverBlock(t *testing.T) {
	ch := make(chan error, 1)
	core, logs := observer.New(zap.WarnLevel)
	src := componentstatus.NewInstanceID(component.MustNewID("test"), component.KindProcessor)
	host := &Host{AsyncErrorChannel: ch, ServiceExtensions: &extensions.Extensions{}, Logger: zap.New(core)}

	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			host.NotifyComponentStatusChange(src, componentstatus.NewFatalErrorEvent(assert.AnError))
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("reporters blocked")
	}

	require.ErrorIs(t, <-ch, assert.AnError) // exactly one error retained
	assert.Empty(t, ch)                      // the other 99 were dropped
	assert.Equal(t, 99, logs.Len())
}

func TestHost_NotifyComponentStatusChange_FullChannelKeepsFirst(t *testing.T) {
	ch := make(chan error, 1)
	first := errors.New("first")
	ch <- first
	host := &Host{AsyncErrorChannel: ch, ServiceExtensions: &extensions.Extensions{}}

	host.NotifyComponentStatusChange(nil, componentstatus.NewFatalErrorEvent(errors.New("second")))

	require.ErrorIs(t, <-ch, first)
	assert.Empty(t, ch)
}

func TestHost_NotifyComponentStatusChange_LogsDroppedFatalError(t *testing.T) {
	ch := make(chan error, 1)
	ch <- errors.New("first") // channel full, so the next one is dropped
	core, logs := observer.New(zap.WarnLevel)
	host := &Host{AsyncErrorChannel: ch, ServiceExtensions: &extensions.Extensions{}, Logger: zap.New(core)}

	// with a source: the component fields are present
	src := componentstatus.NewInstanceID(component.MustNewID("test"), component.KindProcessor)
	host.NotifyComponentStatusChange(src, componentstatus.NewFatalErrorEvent(assert.AnError))
	require.Equal(t, 1, logs.Len())
	ctx := logs.All()[0].ContextMap()
	assert.Equal(t, "test", ctx["componentID"])
	assert.Equal(t, "Processor", ctx["kind"])

	// with a nil source: still logs, no component fields, no panic
	host.NotifyComponentStatusChange(nil, componentstatus.NewFatalErrorEvent(assert.AnError))
	require.Equal(t, 2, logs.Len())
	assert.NotContains(t, logs.All()[1].ContextMap(), "componentID")
}
