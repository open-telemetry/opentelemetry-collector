// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle // import "go.opentelemetry.io/collector/extension/zpagesextension/internal/supportbundle"

import (
	"context"
	"fmt"
	"sync/atomic"

	"go.yaml.in/yaml/v4"

	"go.opentelemetry.io/collector/confmap"
)

// ConfigName is the name of the config gatherer.
const ConfigName = "config"

// ConfigGatherer collects the unexpanded collector config. The host redacts
// the sensitive fields in it. The gatherer never collects the expanded config,
// because expanded provider references can hold secrets.
type ConfigGatherer struct {
	unexpanded atomic.Pointer[confmap.Conf]
}

func (*ConfigGatherer) Name() string { return ConfigName }

// SetUnexpanded records the latest config from the host. The gatherer owns conf.
func (g *ConfigGatherer) SetUnexpanded(conf *confmap.Conf) {
	g.unexpanded.Store(conf)
}

func (g *ConfigGatherer) Gather(context.Context) ([]File, error) {
	conf := g.unexpanded.Load()
	if conf == nil {
		return nil, fmt.Errorf("the host sent no config: %w", ErrUnavailable)
	}
	content, err := yaml.Marshal(conf.ToStringMap())
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return []File{{Path: "config/unexpanded.yaml", Content: content}}, nil
}
