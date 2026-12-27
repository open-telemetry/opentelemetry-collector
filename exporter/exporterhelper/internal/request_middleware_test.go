// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configstorage"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/metadata"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requestmiddleware"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requesttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/storagetest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pipeline"
)

type middlewareHost struct {
	component.Host
	extensions map[component.ID]component.Component
}

func (h middlewareHost) GetExtensions() map[component.ID]component.Component { return h.extensions }

type middlewareExtension struct {
	component.StartFunc
	component.ShutdownFunc
	requestmiddleware.WrapSenderFunc
}

type middlewareSender struct {
	component.StartFunc
	component.ShutdownFunc
	send sender.SendFunc[request.Request]
}

func (s *middlewareSender) Send(ctx context.Context, req request.Request) error {
	return s.send(ctx, req)
}

func enableRequestMiddleware(t *testing.T) {
	t.Helper()
	gate := metadata.PkgExporterhelperRequestMiddlewareFeatureGate
	previous := gate.IsEnabled()
	require.NoError(t, featuregate.GlobalRegistry().Set(gate.ID(), true))
	t.Cleanup(func() { require.NoError(t, featuregate.GlobalRegistry().Set(gate.ID(), previous)) })
}

func middlewareQueue(t *testing.T, ids []component.ID, next sender.Sender[request.Request]) sender.Sender[request.Request] {
	t.Helper()
	cfg := NewDefaultQueueConfig()
	cfg.RequestMiddlewares = ids
	cfg.WaitForResult = true
	cfg.NumConsumers = 2
	set := queuebatch.AllSettings[request.Request]{ID: component.MustNewIDWithName("otlp", "test"), Signal: pipeline.SignalTraces, Telemetry: componenttest.NewNopTelemetrySettings()}
	q, err := NewQueueSender(set, cfg, "", next)
	require.NoError(t, err)
	return q
}

func TestRequestMiddlewareOrderAndLifecycle(t *testing.T) {
	enableRequestMiddleware(t)
	var calls []string
	ids := []component.ID{component.MustNewIDWithName("middleware", "first"), component.MustNewIDWithName("middleware", "second")}
	host := middlewareHost{extensions: map[component.ID]component.Component{}}
	for _, id := range ids {
		host.extensions[id] = &middlewareExtension{WrapSenderFunc: func(set requestmiddleware.Settings, next sender.Sender[request.Request]) (sender.Sender[request.Request], error) {
			require.Equal(t, component.MustNewIDWithName("otlp", "test"), requestmiddleware.ID(set))
			require.Equal(t, pipeline.SignalTraces, requestmiddleware.Signal(set))
			return &middlewareSender{
				StartFunc: func(ctx context.Context, host component.Host) error {
					calls = append(calls, "start:"+id.Name())
					return next.Start(ctx, host)
				},
				ShutdownFunc: func(ctx context.Context) error { calls = append(calls, "stop:"+id.Name()); return next.Shutdown(ctx) },
				send: func(ctx context.Context, req request.Request) error {
					calls = append(calls, id.Name())
					return next.Send(ctx, req)
				},
			}, nil
		}}
	}
	next := &middlewareSender{
		StartFunc:    func(context.Context, component.Host) error { t.Error("underlying sender started"); return nil },
		ShutdownFunc: func(context.Context) error { t.Error("underlying sender stopped"); return nil },
		send:         func(context.Context, request.Request) error { calls = append(calls, "send"); return nil },
	}
	q := middlewareQueue(t, ids, next)
	require.NoError(t, q.Start(t.Context(), host))
	require.NoError(t, q.Send(t.Context(), &requesttest.FakeRequest{Items: 1}))
	require.NoError(t, q.Shutdown(t.Context()))
	require.Equal(t, []string{"start:second", "start:first", "first", "second", "send", "stop:first", "stop:second"}, calls)
}

func TestRequestMiddlewarePassThrough(t *testing.T) {
	enableRequestMiddleware(t)
	id := component.MustNewID("middleware")
	sent := 0
	q := middlewareQueue(t, []component.ID{id}, &middlewareSender{
		StartFunc:    func(context.Context, component.Host) error { t.Fatal("must not start underlying sender"); return nil },
		ShutdownFunc: func(context.Context) error { t.Fatal("must not stop underlying sender"); return nil },
		send:         func(context.Context, request.Request) error { sent++; return nil },
	})
	require.NoError(t, q.Start(t.Context(), middlewareHost{extensions: map[component.ID]component.Component{id: &middlewareExtension{}}}))
	require.NoError(t, q.Send(t.Context(), &requesttest.FakeRequest{Items: 1}))
	require.NoError(t, q.Shutdown(t.Context()))
	require.Equal(t, 1, sent)
}

func TestRequestMiddlewareFailures(t *testing.T) {
	enableRequestMiddleware(t)
	failure := errors.New("failure")
	cleanup := errors.New("cleanup")
	for _, test := range []string{"missing", "unsupported", "wrap", "nil", "start"} {
		t.Run(test, func(t *testing.T) {
			stopped := 0
			ids := []component.ID{component.MustNewIDWithName("middleware", "outer"), component.MustNewIDWithName("middleware", "inner")}
			inner := &middlewareExtension{WrapSenderFunc: func(_ requestmiddleware.Settings, next sender.Sender[request.Request]) (sender.Sender[request.Request], error) {
				return &middlewareSender{send: next.Send, ShutdownFunc: func(context.Context) error { stopped++; return cleanup }}, nil
			}}
			outer := &middlewareExtension{WrapSenderFunc: func(_ requestmiddleware.Settings, next sender.Sender[request.Request]) (sender.Sender[request.Request], error) {
				switch test {
				case "wrap":
					return nil, failure
				case "nil":
					return nil, nil
				default:
					return &middlewareSender{send: next.Send, StartFunc: func(context.Context, component.Host) error { return failure }, ShutdownFunc: func(context.Context) error { stopped++; return nil }}, nil
				}
			}}
			host := middlewareHost{extensions: map[component.ID]component.Component{ids[0]: outer, ids[1]: inner}}
			if test == "missing" {
				delete(host.extensions, ids[0])
			}
			if test == "unsupported" {
				host.extensions[ids[0]] = &struct {
					component.StartFunc
					component.ShutdownFunc
				}{}
			}
			q := middlewareQueue(t, ids, sender.NewSender(func(context.Context, request.Request) error { return nil }))
			err := q.Start(t.Context(), host)
			require.Error(t, err)
			switch test {
			case "missing", "unsupported":
				require.Zero(t, stopped)
			default:
				require.ErrorIs(t, err, cleanup)
				if test != "nil" {
					require.ErrorIs(t, err, failure)
				}
				expected := 1
				if test == "start" {
					expected = 2
				}
				require.Equal(t, expected, stopped)
			}
			require.NoError(t, q.Shutdown(t.Context()))
		})
	}
}

func TestRequestMiddlewareQueueStartFailure(t *testing.T) {
	enableRequestMiddleware(t)
	storageFailure := errors.New("storage failed")
	cleanupFailure := errors.New("wrapper cleanup failed")
	id := component.MustNewID("middleware")
	storageID := component.MustNewID("storage")
	started, stopped := 0, 0
	ext := &middlewareExtension{WrapSenderFunc: func(_ requestmiddleware.Settings, next sender.Sender[request.Request]) (sender.Sender[request.Request], error) {
		return &middlewareSender{
			send:         next.Send,
			StartFunc:    func(context.Context, component.Host) error { started++; return nil },
			ShutdownFunc: func(context.Context) error { stopped++; return cleanupFailure },
		}, nil
	}}
	cfg := NewDefaultQueueConfig()
	cfg.RequestMiddlewares = []component.ID{id}
	cfg.StorageID = configoptional.Some(configstorage.ID(storageID))
	set := queuebatch.AllSettings[request.Request]{ID: component.MustNewID("otlp"), Signal: pipeline.SignalTraces, Telemetry: componenttest.NewNopTelemetrySettings()}
	next := sender.NewSender(func(context.Context, request.Request) error { return nil })
	q, err := NewQueueSender(set, cfg, "", next)
	require.NoError(t, err)
	host := middlewareHost{extensions: map[component.ID]component.Component{id: ext, storageID: storagetest.NewMockStorageExtension(storageFailure)}}
	err = q.Start(t.Context(), host)
	require.ErrorIs(t, err, storageFailure)
	require.ErrorIs(t, err, cleanupFailure)
	require.Equal(t, 1, started)
	require.Equal(t, 1, stopped)
	require.Same(t, next, q.(*queueSender).next)
	require.NoError(t, q.Shutdown(t.Context()))
	require.Equal(t, 1, stopped)
}

func TestRequestMiddlewareDrainBeforeShutdown(t *testing.T) {
	enableRequestMiddleware(t)
	id := component.MustNewID("middleware")
	entered, release := make(chan struct{}), make(chan struct{})
	var begun, completed atomic.Int64
	stoppedAfter := make(chan int64, 1)
	next := sender.NewSender(func(context.Context, request.Request) error {
		if begun.Add(1) == 1 {
			close(entered)
		}
		<-release
		completed.Add(1)
		return nil
	})
	ext := &middlewareExtension{WrapSenderFunc: func(_ requestmiddleware.Settings, next sender.Sender[request.Request]) (sender.Sender[request.Request], error) {
		return &middlewareSender{send: next.Send, ShutdownFunc: func(context.Context) error { stoppedAfter <- completed.Load(); return nil }}, nil
	}}
	cfg := NewDefaultQueueConfig()
	cfg.RequestMiddlewares = []component.ID{id}
	cfg.NumConsumers = 1
	set := queuebatch.AllSettings[request.Request]{ID: component.MustNewID("otlp"), Signal: pipeline.SignalTraces, Telemetry: componenttest.NewNopTelemetrySettings()}
	q, err := NewQueueSender(set, cfg, "", next)
	require.NoError(t, err)
	require.NoError(t, q.Start(t.Context(), middlewareHost{extensions: map[component.ID]component.Component{id: ext}}))
	require.NoError(t, q.Send(t.Context(), &requesttest.FakeRequest{Items: 1}))
	<-entered
	for range 2 {
		require.NoError(t, q.Send(t.Context(), &requesttest.FakeRequest{Items: 1}))
	}
	invoked := make(chan struct{})
	done := make(chan error, 1)
	go func() { close(invoked); done <- q.Shutdown(t.Context()) }()
	<-invoked
	close(release)
	require.NoError(t, <-done)
	require.Equal(t, int64(3), <-stoppedAfter)
	require.Equal(t, int64(3), completed.Load())
}

func TestRequestMiddlewareSendError(t *testing.T) {
	enableRequestMiddleware(t)
	id := component.MustNewID("middleware")
	expected := errors.New("send failed")
	ext := &middlewareExtension{}
	q := middlewareQueue(t, []component.ID{id}, sender.NewSender(func(context.Context, request.Request) error { return expected }))
	require.NoError(t, q.Start(t.Context(), middlewareHost{extensions: map[component.ID]component.Component{id: ext}}))
	require.ErrorIs(t, q.Send(t.Context(), &requesttest.FakeRequest{Items: 1}), expected)
	require.NoError(t, q.Shutdown(t.Context()))
}

func TestRequestMiddlewareConfiguration(t *testing.T) {
	cfg := NewDefaultQueueConfig()
	conf := confmap.NewFromStringMap(map[string]any{
		"request_middlewares": []any{"middleware/first", "middleware/second"},
		"num_consumers":       3,
	})
	require.NoError(t, conf.Unmarshal(&cfg))
	require.Equal(t, []component.ID{component.MustNewIDWithName("middleware", "first"), component.MustNewIDWithName("middleware", "second")}, cfg.RequestMiddlewares)
	require.ErrorContains(t, cfg.Validate(), "pkg.exporterhelper.RequestMiddleware")
	enableRequestMiddleware(t)
	require.NoError(t, cfg.Validate())
	require.Equal(t, 3, cfg.NumConsumers)
	require.Error(t, confmap.NewFromStringMap(map[string]any{"request_middleware": []any{"middleware"}}).Unmarshal(&cfg))
}

func TestRequestMiddlewareGate(t *testing.T) {
	id := component.MustNewID("middleware")
	cfg := NewDefaultQueueConfig()
	require.False(t, metadata.PkgExporterhelperRequestMiddlewareFeatureGate.IsEnabled())
	require.NoError(t, cfg.Validate())
	cfg.RequestMiddlewares = []component.ID{id}
	require.ErrorContains(t, cfg.Validate(), "pkg.exporterhelper.RequestMiddleware")
	q := middlewareQueue(t, []component.ID{id}, sender.NewSender(func(context.Context, request.Request) error { return nil }))
	require.ErrorContains(t, q.Start(t.Context(), componenttest.NewNopHost()), "pkg.exporterhelper.RequestMiddleware")
	require.NoError(t, q.Shutdown(t.Context()))
	enableRequestMiddleware(t)
	require.NoError(t, cfg.Validate())
	require.Equal(t, 10, cfg.NumConsumers)
	cfg.RequestMiddlewares = append(cfg.RequestMiddlewares, id)
	require.ErrorContains(t, cfg.Validate(), "duplicate request middleware")
}
