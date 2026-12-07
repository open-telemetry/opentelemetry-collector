// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle // import "go.opentelemetry.io/collector/extension/zpagesextension/internal/supportbundle"

import (
	"context"
	"fmt"

	"go.yaml.in/yaml/v3"

	"go.opentelemetry.io/collector/featuregate"
)

// FeatureGatesName is the name of the feature_gates gatherer.
const FeatureGatesName = "feature_gates"

// FeatureGatesGatherer collects the state of each feature gate in a registry.
type FeatureGatesGatherer struct {
	Registry *featuregate.Registry
}

func (FeatureGatesGatherer) Name() string { return FeatureGatesName }

type featureGatesFile struct {
	Gates []featureGate `yaml:"gates"`
}

type featureGate struct {
	ID           string `yaml:"id"`
	Enabled      bool   `yaml:"enabled"`
	Stage        string `yaml:"stage"`
	FromVersion  string `yaml:"from_version,omitempty"`
	ToVersion    string `yaml:"to_version,omitempty"`
	Description  string `yaml:"description,omitempty"`
	ReferenceURL string `yaml:"reference_url,omitempty"`
}

func (g FeatureGatesGatherer) Gather(context.Context) ([]File, error) {
	out := featureGatesFile{Gates: []featureGate{}}
	g.Registry.VisitAll(func(gate *featuregate.Gate) {
		out.Gates = append(out.Gates, featureGate{
			ID:           gate.ID(),
			Enabled:      gate.IsEnabled(),
			Stage:        gate.Stage().String(),
			FromVersion:  gateVersion(gate.FromVersion()),
			ToVersion:    gateVersion(gate.ToVersion()),
			Description:  gate.Description(),
			ReferenceURL: gate.ReferenceURL(),
		})
	})
	content, err := yaml.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("marshal feature gates: %w", err)
	}
	return []File{{Path: "feature_gates.yaml", Content: content}}, nil
}

// gateVersion removes the "v<nil>" text that the registry returns for a gate
// with no version, so that the file shows no version.
func gateVersion(v string) string {
	if v == "v<nil>" {
		return ""
	}
	return v
}
