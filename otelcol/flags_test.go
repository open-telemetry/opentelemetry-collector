// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/featuregate"
)

func TestSetFlag(t *testing.T) {
	tests := []struct {
		name            string
		args            []string
		expectedConfigs []string
		expectedErr     string
	}{
		{
			name:            "simple set",
			args:            []string{"--set=key=value"},
			expectedConfigs: []string{"yaml:key: value"},
		},
		{
			name:            "null value",
			args:            []string{"--set=key=null"},
			expectedConfigs: []string{"yaml:key: null"},
		},
		{
			name:            "zero value",
			args:            []string{"--set=key=0"},
			expectedConfigs: []string{"yaml:key: 0"},
		},
		{
			name:            "negative value",
			args:            []string{"--set=key=-1"},
			expectedConfigs: []string{"yaml:key: -1"},
		},
		{
			name:            "float value",
			args:            []string{"--set=key=3.14"},
			expectedConfigs: []string{"yaml:key: 3.14"},
		},
		{
			name:            "boolean value",
			args:            []string{"--set=key=true"},
			expectedConfigs: []string{"yaml:key: true"},
		},
		{
			name:            "false value",
			args:            []string{"--set=key=false"},
			expectedConfigs: []string{"yaml:key: false"},
		},
		{
			name:            "complex nested key",
			args:            []string{"--set=outer.inner=value"},
			expectedConfigs: []string{"yaml:outer::inner: value"},
		},
		{
			name:            "set array",
			args:            []string{"--set=key=[a, b, c]"},
			expectedConfigs: []string{"yaml:key: [a, b, c]"},
		},
		{
			name:            "set map",
			args:            []string{"--set=key={a: c}"},
			expectedConfigs: []string{"yaml:key: {a: c}"},
		},
		{
			name:            "set and config",
			args:            []string{"--set=key=value", "--config=file:testdata/otelcol-nop.yaml"},
			expectedConfigs: []string{"file:testdata/otelcol-nop.yaml", "yaml:key: value"},
		},
		{
			name:            "config and set",
			args:            []string{"--config=file:testdata/otelcol-nop.yaml", "--set=key=value"},
			expectedConfigs: []string{"file:testdata/otelcol-nop.yaml", "yaml:key: value"},
		},
		{
			name:            "set trims surrounding whitespace",
			args:            []string{"--set= key = value with spaces "},
			expectedConfigs: []string{"yaml:key: value with spaces"},
		},
		{
			name:            "set preserves equals signs in value",
			args:            []string{"--set=key=a=b"},
			expectedConfigs: []string{"yaml:key: a=b"},
		},
		{
			name:            "set with special characters",
			args:            []string{"--set=key=hello@world.com"},
			expectedConfigs: []string{"yaml:key: hello@world.com"},
		},
		{
			name:            "set with unicode characters",
			args:            []string{"--set=key=café"},
			expectedConfigs: []string{"yaml:key: café"},
		},
		{
			name:            "set with emojis",
			args:            []string{"--set=key=😀😃😄"},
			expectedConfigs: []string{"yaml:key: 😀😃😄"},
		},
		{
			name:            "set with multiple special characters",
			args:            []string{"--set=key=hello@world.com!"},
			expectedConfigs: []string{"yaml:key: hello@world.com!"},
		},
		{
			name:            "set with multiple emojis",
			args:            []string{"--set=key=😀😃😄😁😆"},
			expectedConfigs: []string{"yaml:key: 😀😃😄😁😆"},
		},
		{
			name:            "set with mixed content",
			args:            []string{"--set=key=hello@world.com!😀😃😄"},
			expectedConfigs: []string{"yaml:key: hello@world.com!😀😃😄"},
		},
		{
			name:        "invalid set",
			args:        []string{"--set=key:name"},
			expectedErr: `invalid value "key:name" for flag -set: missing equal sign`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flgs := flags(featuregate.NewRegistry())
			err := flgs.Parse(tt.args)
			if tt.expectedErr != "" {
				assert.EqualError(t, err, tt.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expectedConfigs, getConfigFlag(flgs))
		})
	}
}
