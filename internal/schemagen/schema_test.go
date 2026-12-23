// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFromMetadata_Deprecated(t *testing.T) {
	md := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"endpoint": {Type: "string"},
				"interval": {
					Type:       "string",
					Deprecated: &DeprecatedConfig{Since: "v0.160.0", Note: "will be removed"},
				},
			},
		},
	}

	jsonSchema := FromMetadata("test", "test", md)

	require.NotNil(t, jsonSchema.Properties["endpoint"])
	assert.False(t, jsonSchema.Properties["endpoint"].Deprecated)
	require.NotNil(t, jsonSchema.Properties["interval"])
	assert.True(t, jsonSchema.Properties["interval"].Deprecated)
}

func TestFromMetadata_EmptyObject(t *testing.T) {
	md := &ConfigsMetadata{Config: &ConfigMetadata{Type: "object", Description: "No options."}}

	jsonSchema := FromMetadata("test", "test", md)

	assert.Equal(t, "object", jsonSchema.Type)
	assert.Empty(t, jsonSchema.Properties)
	require.NotNil(t, jsonSchema.AdditionalProperties)
	assert.Equal(t, &JSONSchema{Not: &JSONSchema{}}, jsonSchema.AdditionalProperties)

	withProps := &ConfigsMetadata{Config: &ConfigMetadata{
		Type:       "object",
		Properties: map[string]*ConfigMetadata{"endpoint": {Type: "string"}},
	}}
	assert.Nil(t, FromMetadata("test", "test", withProps).AdditionalProperties)
}
