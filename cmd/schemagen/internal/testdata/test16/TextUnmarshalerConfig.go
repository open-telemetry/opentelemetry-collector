// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package test16

import "time"

// Level is parsed from text.
type Level int32

func (l *Level) UnmarshalText(_ []byte) error { return nil }

type Mode uint8

func (m Mode) UnmarshalText(_ []byte) error { return nil }

// Name is parsed from text and is a string.
type Name string

func (n *Name) UnmarshalText(_ []byte) error { return nil }

// Timeout is parsed from text and is a duration.
type Timeout time.Duration

func (t *Timeout) UnmarshalText(_ []byte) error { return nil }

// ID is parsed from text and is a struct.
type ID struct {
	name string
}

func (id *ID) UnmarshalText(_ []byte) error { return nil }

type Plain int32

type TextUnmarshalerConfig struct {
	Level   Level   `mapstructure:"level"`
	Mode    Mode    `mapstructure:"mode"`
	Name    Name    `mapstructure:"name"`
	ID      ID      `mapstructure:"id"`
	Plain   Plain   `mapstructure:"plain"`
	Timeout Timeout `mapstructure:"timeout"`
}
