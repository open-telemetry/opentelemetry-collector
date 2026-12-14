// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/featuregate"
)

func TestFeatureGatesGathererName(t *testing.T) {
	assert.Equal(t, FeatureGatesName, FeatureGatesGatherer{}.Name())
}

func TestFeatureGatesGatherer(t *testing.T) {
	reg := featuregate.NewRegistry()
	reg.MustRegister("b.gate", featuregate.StageBeta,
		featuregate.WithRegisterDescription("A beta gate."),
		featuregate.WithRegisterFromVersion("v0.100.0"),
		featuregate.WithRegisterReferenceURL("https://example.com/b"))
	reg.MustRegister("a.gate", featuregate.StageAlpha)
	require.NoError(t, reg.Set("a.gate", true))

	var got featureGatesFile
	gatherOne(t, FeatureGatesGatherer{Registry: reg}, "feature_gates.yaml", &got)
	assert.Equal(t, []featureGate{
		{ID: "a.gate", Enabled: true, Stage: "Alpha"},
		{
			ID:           "b.gate",
			Enabled:      true,
			Stage:        "Beta",
			FromVersion:  "v0.100.0",
			Description:  "A beta gate.",
			ReferenceURL: "https://example.com/b",
		},
	}, got.Gates)
}
