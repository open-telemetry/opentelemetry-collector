// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/otelcol/internal/metadata"
)

func setPrintSchemaGate(t *testing.T, enabled bool) {
	gateID := metadata.PkgOtelcolPrintSchemaFeatureGate.ID()
	require.NoError(t, featuregate.GlobalRegistry().Set(gateID, enabled))
	t.Cleanup(func() {
		require.NoError(t, featuregate.GlobalRegistry().Set(gateID, false))
	})
}

func TestPrintSchemaCommand(t *testing.T) {
	setPrintSchemaGate(t, true)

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

func TestPrintSchemaCommandFeatureGate(t *testing.T) {
	schema := []byte(`{"type":"object"}`)

	t.Run("disabled", func(t *testing.T) {
		setPrintSchemaGate(t, false)
		cmd := NewCommand(CollectorSettings{
			BuildInfo:    component.NewDefaultBuildInfo(),
			Factories:    nopFactories,
			ConfigSchema: schema,
		})
		cmd.SetArgs([]string{"print-schema"})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)

		err := cmd.Execute()
		require.ErrorContains(t, err, "--feature-gates=pkg.otelcol.printSchema")
		assert.Empty(t, stdout.String())
	})

	t.Run("enabled with flag", func(t *testing.T) {
		// Reset the gate after the flag enables it.
		setPrintSchemaGate(t, false)
		cmd := NewCommand(CollectorSettings{
			BuildInfo:    component.NewDefaultBuildInfo(),
			Factories:    nopFactories,
			ConfigSchema: schema,
		})
		cmd.SetArgs([]string{"print-schema", "--feature-gates=pkg.otelcol.printSchema"})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)

		require.NoError(t, cmd.Execute())
		assert.JSONEq(t, `{"type":"object"}`, stdout.String())
	})
}
