// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"go.opentelemetry.io/collector/confmap"
)

func defaultValue(value any) any {
	return value
}

// toSchemaJSON converts a single config metadata node into its JSON Schema
// representation and marshals it with indentation.
func toSchemaJSON(t *testing.T, md *ConfigMetadata) []byte {
	t.Helper()
	schema := FromMetadata("test", "test", &ConfigsMetadata{Config: md})
	data, err := json.MarshalIndent(schema, "", "  ")
	require.NoError(t, err)
	return data
}

func TestConfigMetadata_ToJSON(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"endpoint": {Type: "string", Description: "The endpoint"},
		},
	}

	data := toSchemaJSON(t, md)
	assert.Contains(t, string(data), `"$schema"`)
	assert.Contains(t, string(data), `"endpoint"`)
	assert.Contains(t, string(data), `"The endpoint"`)
}

func TestConfigMetadata_MarshalJSON_NoSpecialFieldsUsesStructLayout(t *testing.T) {
	t.Parallel()

	metadata := &ConfigMetadata{
		Description: "Example schema",
		Type:        "object",
		Properties: map[string]*ConfigMetadata{
			"value": {Type: "string"},
		},
		Required: []string{"value"},
	}

	type alias ConfigMetadata

	expected, err := json.Marshal((*alias)(metadata))
	require.NoError(t, err)

	actual, err := json.Marshal(metadata)
	require.NoError(t, err)

	require.JSONEq(t, string(expected), string(actual))
	require.Equal(t, string(expected), string(actual))
}

func TestConfigMetadata_UnmarshalYAMLDefaultValue(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want any
	}{
		{
			name: "absent default",
			yaml: `
type: string
`,
			want: nil,
		},
		{
			name: "scalar",
			yaml: `
type: string
default: localhost
`,
			want: "localhost",
		},
		{
			name: "map",
			yaml: `
type: object
default:
  enabled: true
  label: prod
`,
			want: map[string]any{
				"enabled": true,
				"label":   "prod",
			},
		},
		{
			name: "list",
			yaml: `
type: array
default:
  - one
  - two
`,
			want: []any{"one", "two"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var md ConfigMetadata
			require.NoError(t, yaml.Unmarshal([]byte(tt.yaml), &md))

			require.Equal(t, tt.want, md.Default)
		})
	}
}

func TestConfigMetadata_UnmarshalYAMLPointerAndOptional(t *testing.T) {
	var md ConfigMetadata
	require.NoError(t, yaml.Unmarshal([]byte(`
type: object
pointer: true
optional: true
`), &md))

	require.True(t, md.IsPointer)
	require.True(t, md.IsOptional)
}

func TestConfigMetadata_ToJSONDefaultValue(t *testing.T) {
	absent := &ConfigMetadata{Type: "string"}

	jsonData := toSchemaJSON(t, absent)
	require.NotContains(t, string(jsonData), `"default"`)

	withDefault := &ConfigMetadata{Type: "string", Default: defaultValue("localhost")}

	jsonData = toSchemaJSON(t, withDefault)
	require.Contains(t, string(jsonData), `"default": "localhost"`)
}

func TestConfigMetadata_UnmarshalConfMapDefaultValue(t *testing.T) {
	parser := confmap.NewFromStringMap(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"endpoint": map[string]any{
				"type":    "string",
				"default": nil,
			},
			"headers": map[string]any{
				"type": "object",
				"default": map[string]any{
					"env": "prod",
				},
			},
		},
	})

	var md ConfigMetadata
	require.NoError(t, parser.Unmarshal(&md))

	require.Nil(t, md.Properties["endpoint"].Default)
	require.Equal(t, map[string]any{"env": "prod"}, md.Properties["headers"].Default)
}

func TestConfigMetadata_UnmarshalConfMapError(t *testing.T) {
	parser := confmap.NewFromStringMap(map[string]any{
		"type":       "object",
		"properties": "invalid",
	})

	var md ConfigMetadata
	require.Error(t, parser.Unmarshal(&md))
}

func TestConfigMetadata_Validate_Valid(t *testing.T) {
	tests := []struct {
		name string
		md   *ConfigMetadata
	}{
		{
			name: "valid with properties",
			md: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"endpoint": {Type: "string"},
				},
			},
		},
		{
			name: "valid with multiple properties",
			md: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"endpoint": {Type: "string"},
					"timeout":  {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
					"port":     {Type: "integer"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			assert.NoError(t, err)
		})
	}
}

func TestConfigsMetadata_Validate_InvalidType(t *testing.T) {
	tests := []struct {
		name    string
		md      *ConfigsMetadata
		wantErr string
	}{
		{
			name: "type is string instead of object",
			md: &ConfigsMetadata{Config: &ConfigMetadata{
				Type: "string",
				Properties: map[string]*ConfigMetadata{
					"endpoint": {Type: "string"},
				},
			}},
			wantErr: `config type must be "object", got "string"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestConfigMetadata_Validate_EmptyConfig(t *testing.T) {
	md := &ConfigMetadata{Type: ""}
	err := md.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "config must specify at least one property")
}

func TestConfigMetadata_Validate_Deprecated(t *testing.T) {
	tests := []struct {
		name    string
		md      *ConfigMetadata
		wantErr string
	}{
		{
			name: "missing since",
			md: &ConfigMetadata{
				Type:       "object",
				Properties: map[string]*ConfigMetadata{"endpoint": {Type: "string"}},
				Deprecated: &DeprecatedConfig{Note: "no since set"},
			},
			wantErr: "deprecated.since must be set",
		},
		{
			name: "missing note",
			md: &ConfigMetadata{
				Type:       "object",
				Properties: map[string]*ConfigMetadata{"endpoint": {Type: "string"}},
				Deprecated: &DeprecatedConfig{Since: "v0.160.0"},
			},
			wantErr: "deprecated.note must be set",
		},
		{
			name: "since set is valid",
			md: &ConfigMetadata{
				Type:       "object",
				Properties: map[string]*ConfigMetadata{"endpoint": {Type: "string"}},
				Deprecated: &DeprecatedConfig{Since: "v0.160.0", Note: "will be removed"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestGoStructConfig_Unmarshal(t *testing.T) {
	tests := []struct {
		name  string
		input map[string]any
		want  GoStructConfig
	}{
		{
			name:  "custom_validator present with empty map",
			input: map[string]any{"custom_validator": map[string]any{}},
			want:  GoStructConfig{CustomValidator: &CustomValidatorConfig{}},
		},
		{
			name:  "custom_validator present with nil value",
			input: map[string]any{"custom_validator": nil},
			want:  GoStructConfig{CustomValidator: &CustomValidatorConfig{}},
		},
		{
			name:  "custom_validator absent",
			input: map[string]any{},
			want:  GoStructConfig{},
		},
		{
			name:  "custom_default present with empty map",
			input: map[string]any{"custom_default": map[string]any{}},
			want:  GoStructConfig{CustomDefault: &CustomDefaultConfig{}},
		},
		{
			name:  "custom_default present with nil value",
			input: map[string]any{"custom_default": nil},
			want:  GoStructConfig{CustomDefault: &CustomDefaultConfig{}},
		},
		{
			name:  "custom_default absent",
			input: map[string]any{},
			want:  GoStructConfig{},
		},
		{
			name: "custom_validator and custom_default both present",
			input: map[string]any{
				"custom_validator": map[string]any{"name": "validateConfig"},
				"custom_default":   map[string]any{"name": "defaultConfig"},
			},
			want: GoStructConfig{
				CustomValidator: &CustomValidatorConfig{Name: "validateConfig"},
				CustomDefault:   &CustomDefaultConfig{Name: "defaultConfig"},
			},
		},
		{
			name: "go_struct fields decode through mapstructure",
			input: map[string]any{
				"anonymous":      true,
				"ignore_default": true,
				"optional_mode":  "default",
				"private_fields": true,
				"custom_validator": map[string]any{
					"name": "validateConfig",
				},
				"custom_default": map[string]any{
					"name": "defaultConfig",
				},
			},
			want: GoStructConfig{
				Anonymous:       true,
				IgnoreDefault:   true,
				OptionalMode:    OptionalModeDefault,
				PrivateFields:   true,
				CustomValidator: &CustomValidatorConfig{Name: "validateConfig"},
				CustomDefault:   &CustomDefaultConfig{Name: "defaultConfig"},
			},
		},
		{
			name:  "unrelated keys only",
			input: map[string]any{"something_else": true},
			want:  GoStructConfig{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parser := confmap.NewFromStringMap(tt.input)
			var g GoStructConfig
			err := g.Unmarshal(parser)
			require.NoError(t, err)
			assert.Equal(t, tt.want, g)
		})
	}
}

func TestGoStructConfig_UnmarshalError(t *testing.T) {
	parser := confmap.NewFromStringMap(map[string]any{
		"anonymous": "not-a-bool",
	})

	var g GoStructConfig
	require.Error(t, g.Unmarshal(parser))
}

func TestConfigMetadata_Validate_EnumOnComplexType(t *testing.T) {
	tests := []struct {
		name    string
		md      *ConfigMetadata
		wantErr string
	}{
		{
			name: "enum on object",
			md: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					// Ref satisfies the "must have properties" check; Enum triggers the type check.
					"nested": {Type: "object", Ref: "some_type", Enum: []any{"a"}},
				},
			},
			wantErr: `property "nested" is invalid: enum is not supported for type "object"`,
		},
		{
			name: "enum on slice",
			md: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"items": {Type: "slice", Enum: []any{"a"}},
				},
			},
			wantErr: `property "items" is invalid: enum is not supported for type "slice"`,
		},
		{
			name: "enum on string is valid",
			md: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"level": {Type: "string", Enum: []any{"a", "b"}},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestConfigMetadata_ValidateOptionalMode(t *testing.T) {
	tests := []struct {
		name    string
		md      *ConfigMetadata
		wantErr string
	}{
		{
			name: "empty mode",
			md:   &ConfigMetadata{Type: ObjectType, Properties: map[string]*ConfigMetadata{"field": {Type: StringType}}},
		},
		{
			name: "some mode",
			md: &ConfigMetadata{
				Type:       ObjectType,
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{"field": {Type: StringType}},
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeSome},
			},
		},
		{
			name: "default mode on object",
			md: &ConfigMetadata{
				Type:       ObjectType,
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{"field": {Type: StringType}},
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
			},
		},
		{
			name: "default mode on unresolved reference",
			md: &ConfigMetadata{
				Ref:        "example.config",
				IsOptional: true,
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
			},
		},
		{
			name: "unknown mode",
			md: &ConfigMetadata{
				Type:       ObjectType,
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{"field": {Type: StringType}},
				GoStruct:   GoStructConfig{OptionalMode: "invalid"},
			},
			wantErr: "go_struct.optional_mode must be",
		},
		{
			name: "mode without optional",
			md: &ConfigMetadata{
				Type:       ObjectType,
				Properties: map[string]*ConfigMetadata{"field": {Type: StringType}},
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
			},
			wantErr: "requires optional: true",
		},
		{
			name: "default mode with pointer",
			md: &ConfigMetadata{
				Type:       ObjectType,
				IsOptional: true,
				IsPointer:  true,
				Properties: map[string]*ConfigMetadata{"field": {Type: StringType}},
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
			},
			wantErr: "cannot be used with pointer: true",
		},
		{
			name: "default mode with scalar",
			md: &ConfigMetadata{
				Type:       StringType,
				IsOptional: true,
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
			},
			wantErr: "requires an object type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestConfigMetadata_Validate_NestedContainers(t *testing.T) {
	tests := []struct {
		name    string
		md      *ConfigMetadata
		wantErr string
	}{
		{
			name: "invalid map value type",
			md: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "object", Enum: []any{"a"}},
			},
			wantErr: `enum is not supported for type "object"`,
		},
		{
			name: "valid map value type",
			md: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "string"},
			},
		},
		{
			name: "invalid slice value type",
			md: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "slice", Enum: []any{"a"}},
			},
			wantErr: `enum is not supported for type "slice"`,
		},
		{
			name: "valid slice value type",
			md: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "string"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestConfigsMetadata_Validate(t *testing.T) {
	tests := []struct {
		name    string
		md      *ConfigsMetadata
		wantErr string
	}{
		{
			name: "nil config and exported_configs",
			md:   &ConfigsMetadata{},
		},
		{
			name: "empty config type is allowed with properties",
			md: &ConfigsMetadata{Config: &ConfigMetadata{
				Type: "",
				Properties: map[string]*ConfigMetadata{
					"endpoint": {Type: "string"},
				},
			}},
		},
		{
			name: "config validation error propagates",
			md: &ConfigsMetadata{Config: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"nested": {Type: "object", Enum: []any{"a"}},
				},
			}},
			wantErr: `enum is not supported for type "object"`,
		},
		{
			name: "empty exported_configs section",
			md:   &ConfigsMetadata{ExportedConfigs: map[string]*ConfigMetadata{}},
			// a non-nil but empty map is required to be non-empty
			wantErr: "empty exported_configs section",
		},
		{
			name: "valid exported_configs",
			md: &ConfigsMetadata{ExportedConfigs: map[string]*ConfigMetadata{
				"sample": {
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"endpoint": {Type: "string"},
					},
				},
			}},
		},
		{
			name: "exported_configs validation error propagates",
			md: &ConfigsMetadata{ExportedConfigs: map[string]*ConfigMetadata{
				"sample": {
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"nested": {Type: "slice", Enum: []any{"a"}},
					},
				},
			}},
			wantErr: `enum is not supported for type "slice"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.md.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestConfigMetadata_Clone(t *testing.T) {
	minProps := 1
	maximum := 10.5
	orig := &ConfigMetadata{
		Description:   "root",
		Type:          "map",
		Default:       map[string]any{"nested": []any{"a", "b"}, "flag": true},
		Enum:          []any{"x", "y"},
		Required:      []string{"endpoint"},
		MinProperties: &minProps,
		Maximum:       &maximum,
		UniqueItems:   true,
		Deprecated:    &DeprecatedConfig{Since: "v0.160.0", Note: "The note"},
		IsPointer:     true,
		IsOptional:    true,
		Embed:         true,
		InternalOnly:  true,
		Pattern:       "^a$",
		Format:        "duration",
		Properties: map[string]*ConfigMetadata{
			"endpoint": {Type: "string", Description: "the endpoint"},
		},
		Values: &ConfigMetadata{Type: "string"},
		GoStruct: GoStructConfig{
			Anonymous:       true,
			IgnoreDefault:   true,
			FieldName:       "Endpoint",
			CustomValidator: &CustomValidatorConfig{Name: "validate"},
			CustomDefault:   &CustomDefaultConfig{Name: "defaultEndpoint"},
			Type:            "time.Duration",
		},
	}

	clone := orig.Clone()

	require.NotSame(t, orig, clone)
	assert.Equal(t, orig, clone)

	// Mutating the clone must not affect the original (deep copy).
	clone.Description = "changed"
	clone.Properties["endpoint"].Type = "integer"
	clone.Required[0] = "other"
	clone.Enum[0] = "z"
	*clone.MinProperties = 99
	clone.Default.(map[string]any)["flag"] = false
	clone.Default.(map[string]any)["nested"].([]any)[0] = "changed"
	clone.GoStruct.CustomValidator.Name = "other"
	clone.GoStruct.CustomDefault.Name = "other"
	clone.Values.Type = "changed"

	assert.Equal(t, "root", orig.Description)
	assert.Equal(t, SchemaType("string"), orig.Properties["endpoint"].Type)
	assert.Equal(t, "endpoint", orig.Required[0])
	assert.Equal(t, "x", orig.Enum[0])
	assert.Equal(t, 1, *orig.MinProperties)
	assert.Equal(t, true, orig.Default.(map[string]any)["flag"])
	assert.Equal(t, "a", orig.Default.(map[string]any)["nested"].([]any)[0])
	assert.Equal(t, "validate", orig.GoStruct.CustomValidator.Name)
	assert.Equal(t, "defaultEndpoint", orig.GoStruct.CustomDefault.Name)
	assert.Equal(t, SchemaType("string"), orig.Values.Type)
}

func TestConfigMetadata_Clone_Nil(t *testing.T) {
	var md *ConfigMetadata
	assert.Nil(t, md.Clone())
}

func TestConfigsMetadata_Clone(t *testing.T) {
	orig := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"endpoint": {Type: "string"},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"sample": {Type: "object", Properties: map[string]*ConfigMetadata{"a": {Type: "string"}}},
		},
	}

	clone := orig.Clone()
	require.NotSame(t, orig, clone)
	assert.Equal(t, orig, clone)

	clone.Config.Type = "changed"
	clone.ExportedConfigs["sample"].Type = "changed"
	assert.Equal(t, SchemaType("object"), orig.Config.Type)
	assert.Equal(t, SchemaType("object"), orig.ExportedConfigs["sample"].Type)
}

func TestConfigsMetadata_Clone_Nil(t *testing.T) {
	var md *ConfigsMetadata
	assert.Nil(t, md.Clone())
}

func TestConfigMetadata_MergeFrom(t *testing.T) {
	t.Run("nil other is a no-op", func(t *testing.T) {
		md := &ConfigMetadata{Type: "string"}
		md.MergeFrom(nil)
		assert.Equal(t, SchemaType("string"), md.Type)
	})

	t.Run("existing fields are preserved", func(t *testing.T) {
		md := &ConfigMetadata{
			Description: "mine",
			Type:        "string",
			Enum:        []any{"keep"},
			Required:    []string{"keep"},
			Properties: map[string]*ConfigMetadata{
				"shared": {Type: "integer"},
			},
		}
		other := &ConfigMetadata{
			Description: "theirs",
			Type:        "object",
			Enum:        []any{"drop"},
			Required:    []string{"drop"},
			Properties: map[string]*ConfigMetadata{
				"shared": {Type: "string"},
				"extra":  {Type: "boolean"},
			},
		}

		md.MergeFrom(other)

		assert.Equal(t, "mine", md.Description)
		assert.Equal(t, SchemaType("string"), md.Type)
		assert.Equal(t, []any{"keep"}, md.Enum)
		assert.Equal(t, []string{"keep"}, md.Required)
		// shared property is kept, missing one is merged in
		assert.Equal(t, SchemaType("integer"), md.Properties["shared"].Type)
		require.Contains(t, md.Properties, "extra")
		assert.Equal(t, SchemaType("boolean"), md.Properties["extra"].Type)
	})

	t.Run("missing fields are filled from other", func(t *testing.T) {
		md := &ConfigMetadata{}
		other := &ConfigMetadata{
			Description: "theirs",
			Deprecated:  &DeprecatedConfig{Since: "v0.160.0"},
			UniqueItems: true,
			IsPointer:   true,
			IsOptional:  true,
			Embed:       true,
			GoStruct: GoStructConfig{
				Anonymous:     true,
				IgnoreDefault: true,
				FieldName:     "Field",
				OptionalMode:  OptionalModeDefault,
				PrivateFields: true,
			},
		}

		md.MergeFrom(other)

		assert.Equal(t, "theirs", md.Description)
		assert.NotNil(t, md.Deprecated)
		assert.True(t, md.UniqueItems)
		assert.True(t, md.IsPointer)
		assert.True(t, md.IsOptional)
		assert.True(t, md.Embed)
		assert.True(t, md.GoStruct.Anonymous)
		assert.True(t, md.GoStruct.IgnoreDefault)
		assert.Equal(t, "Field", md.GoStruct.FieldName)
		assert.Equal(t, OptionalModeDefault, md.GoStruct.OptionalMode)
		assert.True(t, md.GoStruct.PrivateFields)
	})

	t.Run("ignore_default is not inherited across a ref boundary", func(t *testing.T) {
		md := &ConfigMetadata{Ref: "/config/confighttp.server_config"}
		other := &ConfigMetadata{
			GoStruct: GoStructConfig{IgnoreDefault: true},
			Properties: map[string]*ConfigMetadata{
				"read_header_timeout": {Type: "string", Default: "1m"},
			},
		}

		md.mergeResolvedRef(other)

		assert.False(t, md.GoStruct.IgnoreDefault)
	})

	t.Run("explicit optional mode is preserved", func(t *testing.T) {
		md := &ConfigMetadata{
			GoStruct: GoStructConfig{OptionalMode: OptionalModeSome},
		}
		other := &ConfigMetadata{
			GoStruct: GoStructConfig{OptionalMode: OptionalModeDefault},
		}

		md.MergeFrom(other)

		assert.Equal(t, OptionalModeSome, md.GoStruct.OptionalMode)
	})

	t.Run("existing deprecated is preserved", func(t *testing.T) {
		md := &ConfigMetadata{Deprecated: &DeprecatedConfig{Since: "v0.100.0", Note: "mine"}}
		other := &ConfigMetadata{Deprecated: &DeprecatedConfig{Since: "v0.200.0", Note: "theirs"}}

		md.MergeFrom(other)

		assert.Equal(t, &DeprecatedConfig{Since: "v0.100.0", Note: "mine"}, md.Deprecated)
	})

	t.Run("merged deprecated is a deep copy", func(t *testing.T) {
		md := &ConfigMetadata{}
		other := &ConfigMetadata{Deprecated: &DeprecatedConfig{Since: "v0.160.0", Note: "theirs"}}

		md.MergeFrom(other)
		require.NotSame(t, other.Deprecated, md.Deprecated)
		md.Deprecated.Note = "mutated"
		assert.Equal(t, "theirs", other.Deprecated.Note)
	})
}

func TestConfigMetadata_ValidateCustomDefault(t *testing.T) {
	tests := []struct {
		name    string
		goCfg   GoStructConfig
		wantErr string
	}{
		{name: "derived name", goCfg: GoStructConfig{CustomDefault: &CustomDefaultConfig{}}},
		{name: "valid name", goCfg: GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "getDefaultTimeout"}}},
		{name: "valid relative ref", goCfg: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "../samplepkg.NewDefaultTimeout"}}},
		{name: "valid root relative ref", goCfg: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "/config/confighttp.NewDefaultTimeout"}}},
		{name: "valid external ref", goCfg: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "example.com/mod/otherpkg.NewDefaultTimeout"}}},
		{
			name:    "qualified name",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "metadata.NewDefaultTimeout"}},
			wantErr: "go_struct.custom_default.name must be a valid Go identifier",
		},
		{
			name:    "name with path",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "../samplepkg.NewDefaultTimeout"}},
			wantErr: "go_struct.custom_default.name must be a valid Go identifier",
		},
		{
			name:    "name starting with digit",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "1default"}},
			wantErr: "go_struct.custom_default.name must be a valid Go identifier",
		},
		{
			name:    "name and ref",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "getDefaultTimeout", Ref: "../samplepkg.NewDefaultTimeout"}},
			wantErr: "mutually exclusive",
		},
		{
			name:    "ref without function name",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "./internal/metadata"}},
			wantErr: "go_struct.custom_default.$ref must have the form",
		},
		{
			name:    "ref without package",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: ".NewDefaultTimeout"}},
			wantErr: "go_struct.custom_default.$ref must have the form",
		},
		{
			name:    "ref with function name only",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "getDefaultTimeout"}},
			wantErr: "go_struct.custom_default.$ref must have the form",
		},
		{
			name:    "ref with package name but no path",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "metadata.NewDefaultTimeout"}},
			wantErr: "go_struct.custom_default.$ref must have the form",
		},
		{
			name:    "external ref without function name",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "example.com/mod/otherpkg"}},
			wantErr: "go_struct.custom_default.$ref must have the form",
		},
		{
			name:    "ref with invalid function name",
			goCfg:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "../samplepkg.New-Default"}},
			wantErr: "go_struct.custom_default.$ref must have the form",
		},
		{
			name:    "ignore_default",
			goCfg:   GoStructConfig{IgnoreDefault: true, CustomDefault: &CustomDefaultConfig{}},
			wantErr: "cannot be used with go_struct.ignore_default",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &ConfigMetadata{Type: StringType, GoStruct: tt.goCfg}
			err := md.Validate()
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}
