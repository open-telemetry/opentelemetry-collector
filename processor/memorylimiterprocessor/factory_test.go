// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package memorylimiterprocessor

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/internal/memorylimiter"
	"go.opentelemetry.io/collector/internal/telemetry"
	"go.opentelemetry.io/collector/internal/telemetry/telemetrytest"
	"go.opentelemetry.io/collector/processor/processortest"
	"go.opentelemetry.io/collector/processor/xprocessor"
)

func TestCreateDefaultConfig(t *testing.T) {
	factory := NewFactory()
	require.NotNil(t, factory)

	cfg := factory.CreateDefaultConfig()
	assert.NotNil(t, cfg, "failed to create default config")
	assert.NoError(t, componenttest.CheckConfigStruct(cfg))
}

func TestCreateProcessor(t *testing.T) {
	factory := NewFactory()
	require.NotNil(t, factory)

	cfg := factory.CreateDefaultConfig()

	// Create processor with a valid config.
	pCfg := cfg.(*Config)
	pCfg.MemoryLimitMiB = 5722
	pCfg.MemorySpikeLimitMiB = 1907
	pCfg.CheckInterval = 100 * time.Millisecond

	set := processortest.NewNopSettings(factory.Type())
	var droppedAttrs []string
	set.Logger = telemetrytest.MockInjectorLogger(set.Logger, &droppedAttrs)

	tp, err := factory.CreateTraces(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, tp)
	// test if we can shutdown a monitoring routine that has not started
	require.NoError(t, tp.Shutdown(context.Background()))
	require.NoError(t, tp.Start(context.Background(), componenttest.NewNopHost()))

	mp, err := factory.CreateMetrics(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, mp)
	require.NoError(t, mp.Start(context.Background(), componenttest.NewNopHost()))

	lp, err := factory.CreateLogs(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, lp)
	require.NoError(t, lp.Start(context.Background(), componenttest.NewNopHost()))

	pp, err := factory.(xprocessor.Factory).CreateProfiles(context.Background(), set, cfg, consumertest.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, pp)
	require.NoError(t, pp.Start(context.Background(), componenttest.NewNopHost()))

	// Test that we've dropped the relevant injected attributes exactly once
	assert.ElementsMatch(t, droppedAttrs, []string{
		telemetry.SignalKey, telemetry.ComponentIDKey, telemetry.PipelineIDKey,
	})

	assert.NoError(t, lp.Shutdown(context.Background()))
	assert.NoError(t, tp.Shutdown(context.Background()))
	assert.NoError(t, mp.Shutdown(context.Background()))
	assert.NoError(t, pp.Shutdown(context.Background()))
	// verify that no monitoring routine is running
	require.NoError(t, tp.Shutdown(context.Background()))

	// start and shutdown a new monitoring routine
	assert.NoError(t, lp.Start(context.Background(), componenttest.NewNopHost()))
	assert.NoError(t, lp.Shutdown(context.Background()))
	// calling it again should throw no error
	require.NoError(t, lp.Shutdown(context.Background()))
}

func TestShutdownBeforeStartKeepsSharedMonitorRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var checks atomic.Int64
		originalReadMemStats := memorylimiter.ReadMemStatsFn
		memorylimiter.ReadMemStatsFn = func(stats *runtime.MemStats) {
			*stats = runtime.MemStats{}
			checks.Add(1)
		}
		defer func() { memorylimiter.ReadMemStatsFn = originalReadMemStats }()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.MemoryLimitMiB = 100
		cfg.CheckInterval = time.Second
		settings := processortest.NewNopSettings(factory.Type())

		traces, err := factory.CreateTraces(t.Context(), settings, cfg, consumertest.NewNop())
		require.NoError(t, err)
		metrics, err := factory.CreateMetrics(t.Context(), settings, cfg, consumertest.NewNop())
		require.NoError(t, err)

		require.NoError(t, traces.Start(t.Context(), componenttest.NewNopHost()))
		shutdownTraces := sync.OnceValue(func() error { return traces.Shutdown(context.Background()) })
		defer func() { assert.NoError(t, shutdownTraces()) }()

		// Advance the virtual clock and wait for the monitor to finish the check.
		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		require.Positive(t, checks.Load())

		require.NoError(t, metrics.Shutdown(t.Context()))
		before := checks.Load()
		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		assert.Greater(t, checks.Load(), before, "shutting down an unstarted processor must leave the shared monitor running")

		require.NoError(t, shutdownTraces())
		stopped := checks.Load()
		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		assert.Equal(t, stopped, checks.Load(), "the monitor must stop when the started processor shuts down")
	})
}

func TestRepeatedShutdownKeepsSharedMonitorRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var checks atomic.Int64
		originalReadMemStats := memorylimiter.ReadMemStatsFn
		memorylimiter.ReadMemStatsFn = func(stats *runtime.MemStats) {
			*stats = runtime.MemStats{}
			checks.Add(1)
		}
		defer func() { memorylimiter.ReadMemStatsFn = originalReadMemStats }()

		factory := NewFactory()
		cfg := factory.CreateDefaultConfig().(*Config)
		cfg.MemoryLimitMiB = 100
		cfg.CheckInterval = time.Second
		settings := processortest.NewNopSettings(factory.Type())

		logs, err := factory.CreateLogs(t.Context(), settings, cfg, consumertest.NewNop())
		require.NoError(t, err)
		profiles, err := factory.(xprocessor.Factory).CreateProfiles(t.Context(), settings, cfg, consumertest.NewNop())
		require.NoError(t, err)

		host := componenttest.NewNopHost()
		require.NoError(t, logs.Start(t.Context(), host))
		shutdownLogs := sync.OnceValue(func() error { return logs.Shutdown(context.Background()) })
		defer func() { assert.NoError(t, shutdownLogs()) }()

		require.NoError(t, profiles.Start(t.Context(), host))
		shutdownProfiles := sync.OnceValue(func() error { return profiles.Shutdown(context.Background()) })
		defer func() { assert.NoError(t, shutdownProfiles()) }()

		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		require.EqualValues(t, 1, checks.Load(), "both processors must share one monitor")

		require.NoError(t, shutdownLogs())
		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		assert.EqualValues(t, 2, checks.Load(), "the monitor must keep running for profiles")

		require.NoError(t, logs.Shutdown(t.Context()))
		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		assert.EqualValues(t, 3, checks.Load(), "repeated shutdown must leave the remaining reference intact")

		require.NoError(t, shutdownProfiles())
		stopped := checks.Load()
		<-time.After(cfg.CheckInterval)
		synctest.Wait()
		assert.Equal(t, stopped, checks.Load(), "the last owner must stop the monitor")
	})
}
