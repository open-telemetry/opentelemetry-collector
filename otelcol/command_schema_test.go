// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
)

func TestPrintSchemaCommand(t *testing.T) {
	tests := []struct {
		name      string
		schema    []byte
		wantOut   string
		wantError string
	}{
		{
			name:    "prints embedded schema",
			schema:  []byte(`{"title":"collector/config","type":"object"}`),
			wantOut: "{\n  \"title\": \"collector/config\",\n  \"type\": \"object\"\n}\n",
		},
		{
			name:      "missing embedded schema",
			wantError: "collector does not have an embedded config schema",
		},
		{
			name:      "invalid embedded schema",
			schema:    []byte(`not-json`),
			wantError: "embedded config schema is not valid JSON",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewCommand(CollectorSettings{
				BuildInfo:    component.NewDefaultBuildInfo(),
				Factories:    nopFactories,
				ConfigSchema: tt.schema,
			})
			cmd.SetArgs([]string{"print-schema"})

			var stdout bytes.Buffer
			cmd.SetOut(&stdout)

			err := cmd.Execute()
			if tt.wantError != "" {
				require.Error(t, err)
				require.ErrorContains(t, err, tt.wantError)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantOut, stdout.String())
		})
	}
}
