// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package zpagesextension

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/extension/extensiontest"
	"go.opentelemetry.io/collector/extension/zpagesextension/internal/metadata"
	"go.opentelemetry.io/collector/internal/testutil"
)

func TestFactory_CreateDefaultConfig(t *testing.T) {
	expectedServerConfig := confighttp.NewDefaultServerConfig()
	expectedServerConfig.NetAddr.Endpoint = "localhost:55679"

	cfg := createDefaultConfig()
	assert.Equal(t, &Config{
		ServerConfig:  expectedServerConfig,
		SupportBundle: configoptional.Default(SupportBundleConfig{Gatherers: defaultGatherers()}),
	}, cfg)

	require.NoError(t, componenttest.CheckConfigStruct(cfg))
	ext, err := create(context.Background(), extensiontest.NewNopSettings(metadata.Type), cfg)
	require.NoError(t, err)
	require.NotNil(t, ext)
}

// defaultGatherers is the expected default gatherer config.
func defaultGatherers() GatherersConfig {
	return GatherersConfig{
		PProf:        configoptional.Some(PProfConfig{}),
		FeatureGates: configoptional.Some(FeatureGatesConfig{}),
		BuildInfo:    configoptional.Some(BuildInfoConfig{}),
		CommandLine:  configoptional.Some(CommandLineConfig{Redact: true}),
	}
}

func TestFactoryCreate(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.ServerConfig.NetAddr.Endpoint = testutil.GetAvailableLocalAddress(t)

	set := extensiontest.NewNopSettings(extensiontest.NopType)
	set.ID = component.NewID(NewFactory().Type())
	ext, err := create(context.Background(), set, cfg)
	require.NoError(t, err)
	require.NotNil(t, ext)
}
