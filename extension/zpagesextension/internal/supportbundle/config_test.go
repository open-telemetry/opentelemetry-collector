// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/confmap"
)

func TestConfigGathererName(t *testing.T) {
	assert.Equal(t, ConfigName, (&ConfigGatherer{}).Name())
}

func TestConfigGatherer(t *testing.T) {
	g := &ConfigGatherer{}
	_, err := g.Gather(context.Background())
	require.ErrorIs(t, err, ErrUnavailable)

	g.SetUnexpanded(confmap.NewFromStringMap(map[string]any{
		"exporters": map[string]any{"otlp": map[string]any{"endpoint": "${env:ENDPOINT}"}},
	}))
	var got map[string]any
	gatherOne(t, g, "config/unexpanded.yaml", &got)
	assert.Equal(t, map[string]any{
		"exporters": map[string]any{"otlp": map[string]any{"endpoint": "${env:ENDPOINT}"}},
	}, got)
}
