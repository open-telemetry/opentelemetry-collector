// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package test18

import "go.opentelemetry.io/collector/cmd/schemagen/internal/testdata/test18/internal"

// Marshaler is a named interface type that no field refers to.
type Marshaler interface {
	Marshal() ([]byte, error)
}

// Handler is a named interface type that a field refers to.
type Handler interface {
	Handle() error
}

// Extras has a remain field and is squashed into RemainConfig.
type Extras struct {
	Name string         `mapstructure:"name"`
	Rest map[string]int `mapstructure:",remain"`
}

type RemainConfig struct {
	Extras   `mapstructure:",squash"`
	Handler  Handler `mapstructure:"handler"`
	Endpoint string  `mapstructure:"endpoint"`
}

// HeadersConfig has a remain field of a named map type of another package.
type HeadersConfig struct {
	Headers internal.Headers `mapstructure:",remain"`
}

// Common has a remain field and a field of its own type.
type Common struct {
	Extra map[string]int `mapstructure:",remain"`
	Self  *Common        `mapstructure:"self"`
}

// SelfRemainConfig squashes a struct that has a remain field and refers to
// itself.
type SelfRemainConfig struct {
	Common `mapstructure:",squash"`
	Name   string `mapstructure:"name"`
}
