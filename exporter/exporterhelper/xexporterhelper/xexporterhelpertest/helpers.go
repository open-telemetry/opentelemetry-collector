// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package xexporterhelpertest provides request middleware test extensions.
package xexporterhelpertest // import "go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper/xexporterhelpertest"

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper"
	"go.opentelemetry.io/collector/extension"
)

type middlewareExtension struct {
	component.StartFunc
	component.ShutdownFunc
	xexporterhelper.WrapSenderFunc
}

var (
	_ extension.Extension               = (*middlewareExtension)(nil)
	_ xexporterhelper.RequestMiddleware = (*middlewareExtension)(nil)
)

// NewNop returns an extension whose WrapSender returns next unchanged.
func NewNop() extension.Extension { return &middlewareExtension{} }

// NewErr returns an extension whose methods return err.
func NewErr(err error) extension.Extension {
	return &middlewareExtension{
		StartFunc:    func(context.Context, component.Host) error { return err },
		ShutdownFunc: func(context.Context) error { return err },
		WrapSenderFunc: func(xexporterhelper.RequestMiddlewareSettings, xexporterhelper.Sender[xexporterhelper.Request]) (xexporterhelper.Sender[xexporterhelper.Request], error) {
			return nil, err
		},
	}
}
