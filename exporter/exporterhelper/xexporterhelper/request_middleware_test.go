// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xexporterhelper_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper"
	"go.opentelemetry.io/collector/pipeline"
)

func TestWrapSenderFunc(t *testing.T) {
	set := xexporterhelper.NewRequestMiddlewareSettings(component.MustNewIDWithName("otlp", "test"), pipeline.SignalTraces, componenttest.NewNopTelemetrySettings())
	next := &testMiddlewareSender{}
	var f xexporterhelper.WrapSenderFunc
	got, err := f.WrapSender(set, next)
	require.NoError(t, err)
	require.Same(t, next, got)
	expected := errors.New("wrap failed")
	f = func(settings xexporterhelper.RequestMiddlewareSettings, sender xexporterhelper.Sender[xexporterhelper.Request]) (xexporterhelper.Sender[xexporterhelper.Request], error) {
		require.Equal(t, component.MustNewIDWithName("otlp", "test"), xexporterhelper.RequestMiddlewareID(settings))
		require.Equal(t, pipeline.SignalTraces, xexporterhelper.RequestMiddlewareSignal(settings))
		require.NotNil(t, xexporterhelper.RequestMiddlewareTelemetrySettings(settings).Logger)
		require.Same(t, next, sender)
		return nil, expected
	}
	got, err = f.WrapSender(set, next)
	require.ErrorIs(t, err, expected)
	require.Nil(t, got)
}

type testMiddlewareSender struct {
	component.StartFunc
	component.ShutdownFunc
}

func (*testMiddlewareSender) Send(context.Context, xexporterhelper.Request) error { return nil }

func TestRequestMiddlewareInterfaceSignatures(t *testing.T) {
	for _, typ := range []reflect.Type{
		reflect.TypeFor[xexporterhelper.RequestMiddleware](),
		reflect.TypeFor[xexporterhelper.RequestMiddlewareSettings](),
		reflect.TypeFor[xexporterhelper.Sender[xexporterhelper.Request]](),
	} {
		for method := range typ.Methods() {
			if !method.IsExported() {
				continue
			}
			for i := 0; i < method.Type.NumIn(); i++ {
				require.Equal(t, reflect.Interface, method.Type.In(i).Kind(), "%s.%s input %d", typ, method.Name, i)
			}
			for i := 0; i < method.Type.NumOut(); i++ {
				require.Equal(t, reflect.Interface, method.Type.Out(i).Kind(), "%s.%s output %d", typ, method.Name, i)
			}
		}
	}
}

func TestSendFunc(t *testing.T) {
	var f xexporterhelper.SendFunc[xexporterhelper.Request]
	require.NoError(t, f.Send(t.Context(), nil))
	expected := errors.New("send failed")
	f = func(context.Context, xexporterhelper.Request) error { return expected }
	require.ErrorIs(t, f.Send(t.Context(), nil), expected)
}

var (
	_ xexporterhelper.RequestMiddleware               = xexporterhelper.WrapSenderFunc(nil)
	_ xexporterhelper.Sender[xexporterhelper.Request] = (*testMiddlewareSender)(nil)
)
