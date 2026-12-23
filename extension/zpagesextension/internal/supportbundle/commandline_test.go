// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommandLineGathererName(t *testing.T) {
	assert.Equal(t, CommandLineName, CommandLineGatherer{}.Name())
}

func TestCommandLineGatherer(t *testing.T) {
	args := []string{"otelcol", "--set=a::b=secret"}

	var got commandLineFile
	gatherOne(t, CommandLineGatherer{Args: args, Redact: true}, "command_line.yaml", &got)
	assert.Equal(t, []string{"otelcol", "--set=[REDACTED]"}, got.Args)

	gatherOne(t, CommandLineGatherer{Args: args}, "command_line.yaml", &got)
	assert.Equal(t, args, got.Args)
}

func TestRedactArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "no args", args: []string{}, want: []string{}},
		{name: "program name only", args: []string{"--set=a=b"}, want: []string{"--set=a=b"}},
		{
			name: "set forms",
			args: []string{"otelcol", "--set=a.b=x", "-set=c=y", "--set", "d=z", "-set", "e=w"},
			want: []string{"otelcol", "--set=[REDACTED]", "-set=[REDACTED]", "--set", "[REDACTED]", "-set", "[REDACTED]"},
		},
		{
			name: "config forms",
			args: []string{"otelcol", "--config=/etc/otelcol/config.yaml", "--config", "yaml:a::b: c", "-config=env:CFG"},
			want: []string{"otelcol", "--config=[REDACTED]", "--config", "[REDACTED]", "-config=[REDACTED]"},
		},
		{
			name: "other flags",
			args: []string{"otelcol", "--feature-gates=a.gate", "validate", "-v", "--settings=x"},
			want: []string{"otelcol", "--feature-gates=a.gate", "validate", "-v", "--settings=x"},
		},
		{
			name: "after terminator",
			args: []string{"otelcol", "--", "--set=a=b"},
			want: []string{"otelcol", "--", "--set=a=b"},
		},
		{
			name: "flag value at end",
			args: []string{"otelcol", "--set"},
			want: []string{"otelcol", "--set"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, redactArgs(tt.args))
		})
	}
}

func TestRedactArgsKeepsInput(t *testing.T) {
	args := []string{"otelcol", "--set=a=b"}
	redactArgs(args)
	assert.Equal(t, []string{"otelcol", "--set=a=b"}, args)
}
