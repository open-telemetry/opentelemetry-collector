// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xexporterhelpertest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper"
	"go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper/xexporterhelpertest"
)

type testSender struct {
	component.StartFunc
	component.ShutdownFunc
}

func (*testSender) Send(context.Context, xexporterhelper.Request) error { return nil }

func TestHelpers(t *testing.T) {
	expected := errors.New("wrap failed")
	for _, err := range []error{nil, expected} {
		ext := xexporterhelpertest.NewNop()
		if err != nil {
			ext = xexporterhelpertest.NewErr(err)
		}
		require.ErrorIs(t, ext.Start(t.Context(), nil), err)
		next := &testSender{}
		wrapped, gotErr := ext.(xexporterhelper.RequestMiddleware).WrapSender(nil, next)
		require.ErrorIs(t, gotErr, err)
		if err == nil {
			require.Same(t, next, wrapped)
		} else {
			require.Nil(t, wrapped)
		}
		require.ErrorIs(t, ext.Shutdown(t.Context()), err)
	}
}
