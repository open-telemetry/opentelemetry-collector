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

func TestFromMetadata_OptionalAcceptsNull(t *testing.T) {
	md := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"plain": {Type: "object", Properties: map[string]*ConfigMetadata{"a": {Type: "string"}}},
				"grpc": {
					Type:        "object",
					Description: "gRPC settings",
					Default:     map[string]any{"a": "b"},
					Deprecated:  &DeprecatedConfig{Since: "v0.1.0"},
					IsOptional:  true,
					GoStruct:    GoStructConfig{OptionalMode: OptionalModeDefault},
					Properties:  map[string]*ConfigMetadata{"a": {Type: "string"}},
				},
				"name": {Type: "string", IsOptional: true},
			},
		},
	}

	jsonSchema := FromMetadata("test", "test", md)

	plain := jsonSchema.Properties["plain"]
	assert.Equal(t, "object", plain.Type)
	assert.Empty(t, plain.AnyOf)

	grpc := jsonSchema.Properties["grpc"]
	assert.Empty(t, grpc.Type)
	assert.Equal(t, "gRPC settings", grpc.Description)
	assert.JSONEq(t, `{"a":"b"}`, string(grpc.Default))
	assert.True(t, grpc.Deprecated)
	require.Len(t, grpc.AnyOf, 2)
	assert.Equal(t, "object", grpc.AnyOf[0].Type)
	assert.Contains(t, grpc.AnyOf[0].Properties, "a")
	assert.Empty(t, grpc.AnyOf[0].Description)
	assert.Nil(t, grpc.AnyOf[0].Default)
	assert.False(t, grpc.AnyOf[0].Deprecated)
	assert.Equal(t, "null", grpc.AnyOf[1].Type)

	name := jsonSchema.Properties["name"]
	require.Len(t, name.AnyOf, 2)
	assert.Equal(t, "string", name.AnyOf[0].Type)
	assert.Equal(t, "null", name.AnyOf[1].Type)
}
