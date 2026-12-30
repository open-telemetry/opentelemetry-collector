// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockLoader is a test helper that returns pre-configured schemas keyed by cache key.
type mockLoader struct {
	schemas map[string]*ConfigsMetadata
}

func (m *mockLoader) Load(ref Ref) (*ConfigsMetadata, error) {
	cacheKey := ref.CacheKey()
	if md, ok := m.schemas[cacheKey]; ok {
		return md, nil
	}
	return nil, fmt.Errorf("schema not found for ref: %s", cacheKey)
}

// nilResultLoader returns (nil, nil) for any ref.
type nilResultLoader struct{}

func (n *nilResultLoader) Load(_ Ref) (*ConfigsMetadata, error) { return nil, nil }

func TestResolver_ResolveSchema_BasicMetadata(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Description: "OTLP receiver configuration",
		Type:        "object",
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	require.Equal(t, "OTLP receiver configuration", result.Config.Description)
	require.Equal(t, SchemaType("object"), result.Config.Type)
}

func TestResolver_ResolveSchema_InternalReference(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"config": {
					Ref: "target_type",
				},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"target_type": {
				Type:        "string",
				Description: "Target type description",
			},
		},
	}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	require.Equal(t, SchemaType("object"), result.Config.Type)
	require.NotNil(t, result.Config.Properties["config"])
	require.Equal(t, SchemaType("string"), result.Config.Properties["config"].Type)
	require.Equal(t, "Target type description", result.Config.Properties["config"].Description)
}

func TestResolver_ResolveSchema_RefGoStructOptions(t *testing.T) {
	resolver := &Resolver{loader: NewLoader("")}
	typeValidator := &CustomValidatorConfig{Name: "validateTarget"}
	refValidator := &CustomValidatorConfig{Name: "validateRef"}
	typeDefault := &CustomDefaultConfig{Name: "NewDefaultTarget"}
	src := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: ObjectType,
			Properties: map[string]*ConfigMetadata{
				"inherited": {Ref: "target_type"},
				"overridden": {
					Ref: "target_type",
					GoStruct: GoStructConfig{
						CustomValidator: refValidator,
					},
				},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"target_type": {
				Type:         ObjectType,
				InternalOnly: true,
				GoStruct: GoStructConfig{
					CustomValidator: typeValidator,
					CustomDefault:   typeDefault,
				},
			},
		},
	}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)

	inherited := result.Config.Properties["inherited"].GoStruct
	assert.Nil(t, inherited.CustomValidator, "definition validator must not become a property validator")
	assert.Equal(t, typeDefault, inherited.CustomDefault, "custom default should carry over from the definition")

	overridden := result.Config.Properties["overridden"].GoStruct
	assert.Equal(t, refValidator, overridden.CustomValidator, "an explicit ref-site validator should be retained")
	assert.Equal(t, typeDefault, overridden.CustomDefault, "custom default should carry over from the definition")

	assert.Equal(t, typeValidator, result.ExportedConfigs["target_type"].GoStruct.CustomValidator,
		"the definition should retain its own validator")
}

func TestResolver_ResolveSchema_UnknownInternalReference(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"config": {
				Ref: "unknown_type",
			},
		},
	}}

	// Should use "any" type because the internal reference doesn't exist
	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	require.Empty(t, result.Config.Properties["config"].Type)
}

func TestResolver_ResolveSchema_NestedStructures(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"nested": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"field1": {Type: "string"},
					"field2": {Type: "integer"},
				},
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	nested := result.Config.Properties["nested"]
	require.NotNil(t, nested)
	require.Equal(t, SchemaType("object"), nested.Type)
	require.Equal(t, SchemaType("string"), nested.Properties["field1"].Type)
	require.Equal(t, SchemaType("integer"), nested.Properties["field2"].Type)
}

func TestResolver_ResolveSchema_ArrayItems(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "slice",
		Values: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"name": {Type: "string"},
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	require.Equal(t, SchemaType("slice"), result.Config.Type)
	require.NotNil(t, result.Config.Values)
	require.Equal(t, SchemaType("object"), result.Config.Values.Type)
	require.NotNil(t, result.Config.Values.Properties["name"])
}

func TestResolver_LoadExternalRef_Success(t *testing.T) {
	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/scraper/scraperhelper.controller_config": {
				ExportedConfigs: map[string]*ConfigMetadata{
					"controller_config": {
						Type: "object",
						Properties: map[string]*ConfigMetadata{
							"timeout": {Type: "string"},
						},
					},
				},
			},
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	ref := NewRef("go.opentelemetry.io/collector/scraper/scraperhelper.controller_config")
	result, err := resolver.loadExternalRef(ref)
	require.NoError(t, err)
	require.Equal(t, SchemaType("object"), result.Type)
	require.NotNil(t, result.Properties["timeout"])
	require.Equal(t, SchemaType("string"), result.Properties["timeout"].Type)
}

func TestResolver_LoadExternalRef_InvalidPath(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	ref := NewRef("invalid/path/without/namespace")
	result, err := resolver.loadExternalRef(ref)
	require.Error(t, err)
	require.Nil(t, result)
}

func TestResolver_LoadExternalRef_TypeNotFound(t *testing.T) {
	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/scraper/scraperhelper.controller_config": {
				ExportedConfigs: map[string]*ConfigMetadata{
					"other_type": {Type: "string"},
				},
			},
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	ref := NewRef("go.opentelemetry.io/collector/scraper/scraperhelper.controller_config")
	result, err := resolver.loadExternalRef(ref)
	require.Error(t, err)
	require.Contains(t, err.Error(), "type \"controller_config\" not found")
	require.Nil(t, result)
}

func TestResolver_LoadExternalRef_NilResult(t *testing.T) {
	ml := &nilResultLoader{}
	resolver := &Resolver{
		loader: ml,
	}

	ref := NewRef("go.opentelemetry.io/collector/config/confighttp.client_config")
	result, err := resolver.loadExternalRef(ref)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no loader could resolve external reference")
	require.Nil(t, result)
}

func TestResolver_LoadExternalRef_InternalResolutionError(t *testing.T) {
	brokenSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"field": {
						Ref: "/",
					},
				},
			},
		},
	}

	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/config/confighttp.config": brokenSchema,
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	ref := NewRef("go.opentelemetry.io/collector/config/confighttp.config")
	result, err := resolver.loadExternalRef(ref)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve internal references in external schema")
	require.Nil(t, result)
}

func TestResolver_IsExternalRef(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		expected bool
	}{
		{
			name:     "collector external ref - known namespace",
			ref:      "go.opentelemetry.io/collector/scraper/scraperhelper.controller_config",
			expected: true,
		},
		{
			name:     "contrib external ref - known namespace",
			ref:      "github.com/open-telemetry/opentelemetry-collector-contrib/receiver/mysqlreceiver.config",
			expected: true,
		},
		{
			name:     "relative path - local not external",
			ref:      "./internal/metadata.metrics_builder_config",
			expected: false,
		},
		{
			name:     "internal ref - simple name",
			ref:      "target_type",
			expected: false,
		},
		{
			name:     "unsupported namespace - still external (not internal/local)",
			ref:      "github.com/example/custom.config",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRef(tt.ref)
			result := r.IsExternal()
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestNewResolver(t *testing.T) {
	dir := t.TempDir()
	r := NewResolver(dir)
	require.NotNil(t, r)
	require.NotNil(t, r.loader)
}

func TestResolver_ResolveSchema_ExternalReference_Integration(t *testing.T) {
	confighttpSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"client_config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"endpoint": {Type: "string", Description: "HTTP endpoint"},
					"timeout":  {Type: "string", Description: "Request timeout"},
				},
			},
		},
	}

	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/config/confighttp.client_config": confighttpSchema,
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.client_config",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	http := result.Config.Properties["http"]
	require.NotNil(t, http)
	require.Equal(t, SchemaType("object"), http.Type)
	require.Equal(t, "HTTP endpoint", http.Properties["endpoint"].Description)
	require.Equal(t, "Request timeout", http.Properties["timeout"].Description)
}

func TestResolver_ResolveSchema_DurationFormat(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"timeout": {
				Type:        "duration",
				Description: "Request timeout",
			},
			"interval": {
				Type: "duration",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)

	timeout := result.Config.Properties["timeout"]
	require.Equal(t, SchemaType("string"), timeout.Type)
	require.Empty(t, timeout.Format, "format should be cleared")
	require.Equal(t, "time.Duration", timeout.GoStruct.Type)
	require.Equal(t, `^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`, timeout.Pattern)
	require.Equal(t, "Request timeout", timeout.Description)

	interval := result.Config.Properties["interval"]
	require.Equal(t, SchemaType("string"), interval.Type)
	require.Empty(t, interval.Format)
	require.Equal(t, "time.Duration", interval.GoStruct.Type)
	require.Equal(t, `^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`, interval.Pattern)
}

func TestResolver_ResolveSchema_OriginConvertsLocalRefToExternal(t *testing.T) {
	configauthSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"config": {
				Type:        "object",
				Description: "Auth configuration",
				Properties: map[string]*ConfigMetadata{
					"token": {Type: "string"},
				},
			},
		},
	}

	confighttpSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"client_config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"endpoint": {Type: "string"},
					"auth": {
						Ref: "/config/configauth.config",
					},
				},
			},
		},
	}

	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/config/confighttp.client_config": confighttpSchema,
			"go.opentelemetry.io/collector/config/configauth.config":        configauthSchema,
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.client_config",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	http := result.Config.Properties["http"]
	require.NotNil(t, http)
	require.Equal(t, SchemaType("object"), http.Type)
	require.Equal(t, SchemaType("string"), http.Properties["endpoint"].Type)
	auth := http.Properties["auth"]
	require.NotNil(t, auth)
	require.Equal(t, SchemaType("object"), auth.Type)
	require.Equal(t, "Auth configuration", auth.Description)
	require.NotNil(t, auth.Properties["token"])
}

func TestResolver_ResolveSchema_NestedOriginPropagation(t *testing.T) {
	// Schema A (remote) → local ref → Schema B (also remote) → local ref → Schema C
	schemaC := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"tls_config": {
				Type:        "object",
				Description: "TLS configuration",
			},
		},
	}

	schemaB := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"auth_config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"tls": {
						Ref: "/config/configtls.tls_config",
					},
				},
			},
		},
	}

	schemaA := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"client_config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"auth": {
						Ref: "/config/configauth.auth_config",
					},
				},
			},
		},
	}

	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/config/confighttp.client_config": schemaA,
			"go.opentelemetry.io/collector/config/configauth.auth_config":   schemaB,
			"go.opentelemetry.io/collector/config/configtls.tls_config":     schemaC,
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.client_config",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	auth := result.Config.Properties["http"].Properties["auth"]
	require.NotNil(t, auth)
	require.Equal(t, SchemaType("object"), auth.Type)
	tls := auth.Properties["tls"]
	require.NotNil(t, tls)
	require.Equal(t, SchemaType("object"), tls.Type)
	require.Equal(t, "TLS configuration", tls.Description)
}

func TestResolver_ResolveSchema_RelativeRefWithOrigin(t *testing.T) {
	metadataSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"metrics_config": {
				Type:        "object",
				Description: "Metrics configuration",
			},
		},
	}

	confighttpSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"client_config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"metrics": {
						Ref: "./internal/metadata.metrics_config",
					},
				},
			},
		},
	}

	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/config/confighttp.client_config":                    confighttpSchema,
			"go.opentelemetry.io/collector/config/confighttp/internal/metadata.metrics_config": metadataSchema,
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.client_config",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	metrics := result.Config.Properties["http"].Properties["metrics"]
	require.NotNil(t, metrics)
	require.Equal(t, SchemaType("object"), metrics.Type)
	require.Equal(t, "Metrics configuration", metrics.Description)
}

func TestResolver_ResolveSchema_ParentRelativeRefWithOrigin(t *testing.T) {
	configtlsSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"tls_config": {
				Type:        "object",
				Description: "TLS settings",
			},
		},
	}

	confighttpSchema := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"client_config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"tls": {
						Ref: "../configtls.tls_config",
					},
				},
			},
		},
	}

	ml := &mockLoader{
		schemas: map[string]*ConfigsMetadata{
			"go.opentelemetry.io/collector/config/confighttp.client_config": confighttpSchema,
			"go.opentelemetry.io/collector/config/configtls.tls_config":     configtlsSchema,
		},
	}

	resolver := &Resolver{
		loader: ml,
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.client_config",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	tls := result.Config.Properties["http"].Properties["tls"]
	require.NotNil(t, tls)
	require.Equal(t, SchemaType("object"), tls.Type)
	require.Equal(t, "TLS settings", tls.Description)
}

func TestResolver_ResolveSchema_LoaderError(t *testing.T) {
	ml := &mockLoader{schemas: map[string]*ConfigsMetadata{}}

	resolver := &Resolver{
		loader: ml,
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.client_config",
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.Error(t, err)
	require.Nil(t, result)
}

func TestResolver_ResolveRef_InvalidRefFormat(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"bad": {
				Ref: "/",
			},
		},
	}}
	_, err := resolver.ResolveSchema(src)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid reference format")
}

func TestResolver_ResolveSchema_PointerFields(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	minItems := 1
	maxItems := 10
	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"tags": {
				Type:     "slice",
				Values:   &ConfigMetadata{Type: "string"},
				MinItems: &minItems,
				MaxItems: &maxItems,
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	tags := result.Config.Properties["tags"]
	require.NotNil(t, tags)
	require.Equal(t, SchemaType("slice"), tags.Type)
	require.NotNil(t, tags.Values)
	require.Equal(t, SchemaType("string"), tags.Values.Type)
}

func TestResolver_ResolveSchema_PreservesIntAndFloatPointers(t *testing.T) {
	// Regression test: *int and *float64 pointer fields must be copied by the resolver.
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	minLen, maxLen := 1, 255
	minItems, maxItems := 2, 10
	minProps, maxProps := 1, 5
	minimum, maximum := 0.5, 100.0
	exclMin, exclMax := 0.0, 101.0

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"name": {
				Type:      "string",
				MinLength: &minLen,
				MaxLength: &maxLen,
			},
			"tags": {
				Type:     "array",
				MinItems: &minItems,
				MaxItems: &maxItems,
			},
			"meta": {
				Type:          "object",
				MinProperties: &minProps,
				MaxProperties: &maxProps,
			},
			"score": {
				Type:             "number",
				Minimum:          &minimum,
				Maximum:          &maximum,
				ExclusiveMinimum: &exclMin,
				ExclusiveMaximum: &exclMax,
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)

	name := result.Config.Properties["name"]
	require.NotNil(t, name.MinLength)
	require.Equal(t, minLen, *name.MinLength)
	require.NotNil(t, name.MaxLength)
	require.Equal(t, maxLen, *name.MaxLength)

	tags := result.Config.Properties["tags"]
	require.NotNil(t, tags.MinItems)
	require.Equal(t, minItems, *tags.MinItems)
	require.NotNil(t, tags.MaxItems)
	require.Equal(t, maxItems, *tags.MaxItems)

	meta := result.Config.Properties["meta"]
	require.NotNil(t, meta.MinProperties)
	require.Equal(t, minProps, *meta.MinProperties)
	require.NotNil(t, meta.MaxProperties)
	require.Equal(t, maxProps, *meta.MaxProperties)

	score := result.Config.Properties["score"]
	require.NotNil(t, score.Minimum)
	require.InEpsilon(t, minimum, *score.Minimum, 1e-9)
	require.NotNil(t, score.Maximum)
	require.InEpsilon(t, maximum, *score.Maximum, 1e-9)
	require.NotNil(t, score.ExclusiveMinimum)
	require.InDelta(t, exclMin, *score.ExclusiveMinimum, 1e-9)
	require.NotNil(t, score.ExclusiveMaximum)
	require.InEpsilon(t, exclMax, *score.ExclusiveMaximum, 1e-9)
}

func TestResolver_ResolveSchema_DecoratesPropNames(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"endpoint": {Type: "string"},
			"storage": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "go.opentelemetry.io/collector/component.ID"},
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)

	require.Equal(t, "endpoint", result.Config.Properties["endpoint"].GoStruct.FieldName)
	require.Equal(t, "storage", result.Config.Properties["storage"].GoStruct.FieldName)
}

// ---------------------------------------------------------------------------
// Extended type alias tests
// ---------------------------------------------------------------------------

func TestResolver_ResolveSchema_ExtendedTypes_InProperties(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"count":     {Type: "int64"},
			"ratio":     {Type: "float32"},
			"timeout":   {Type: "duration"},
			"ts":        {Type: "time"},
			"token":     {Type: "opaque_string"},
			"component": {Type: "component_id"},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)

	count := result.Config.Properties["count"]
	require.NotNil(t, count)
	assert.Equal(t, SchemaType("int64"), count.Type)
	assert.Empty(t, count.GoStruct.Type)

	ratio := result.Config.Properties["ratio"]
	require.NotNil(t, ratio)
	assert.Equal(t, SchemaType("float32"), ratio.Type)
	assert.Empty(t, ratio.GoStruct.Type)

	timeout := result.Config.Properties["timeout"]
	require.NotNil(t, timeout)
	assert.Equal(t, SchemaType("string"), timeout.Type)
	assert.Equal(t, "time.Duration", timeout.GoStruct.Type)
	assert.Equal(t, goDurationPattern, timeout.Pattern)
	assert.Empty(t, timeout.Format)

	ts := result.Config.Properties["ts"]
	require.NotNil(t, ts)
	assert.Equal(t, SchemaType("string"), ts.Type)
	assert.Equal(t, "time.Time", ts.GoStruct.Type)

	token := result.Config.Properties["token"]
	require.NotNil(t, token)
	assert.Equal(t, SchemaType("string"), token.Type)
	assert.Equal(t, "go.opentelemetry.io/collector/config/configopaque.String", token.GoStruct.Type)

	comp := result.Config.Properties["component"]
	require.NotNil(t, comp)
	assert.Equal(t, SchemaType("string"), comp.Type)
	assert.Equal(t, "go.opentelemetry.io/collector/component.ID", comp.GoStruct.Type)
}

func TestResolver_ResolveSchema_ExtendedType_InArrayItems(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"ids": {
				Type:   "slice",
				Values: &ConfigMetadata{Type: "component_id"},
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	ids := result.Config.Properties["ids"]
	require.NotNil(t, ids)
	assert.Equal(t, SchemaType("slice"), ids.Type)
	require.NotNil(t, ids.Values)
	assert.Equal(t, SchemaType("string"), ids.Values.Type)
	assert.Equal(t, "go.opentelemetry.io/collector/component.ID", ids.Values.GoStruct.Type)
}

func TestResolver_ResolveSchema_ExtendedType_InAdditionalProperties(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"secrets": {
				Type:   "map",
				Values: &ConfigMetadata{Type: "opaque_string"},
			},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	secrets := result.Config.Properties["secrets"]
	require.NotNil(t, secrets)
	require.NotNil(t, secrets.Values)
	assert.Equal(t, SchemaType("string"), secrets.Values.Type)
	assert.Equal(t, "go.opentelemetry.io/collector/config/configopaque.String", secrets.Values.GoStruct.Type)
}

func TestResolver_ResolveSchema_ExtendedType_InDefs_ViaRef(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"count": {Ref: "counter"},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"counter": {Type: "int64", InternalOnly: true},
		},
	}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	count := result.Config.Properties["count"]
	require.NotNil(t, count)
	assert.Equal(t, SchemaType("int64"), count.Type)
	assert.Empty(t, count.GoStruct.Type)
}

func TestResolver_ResolveSchema_ExtendedType_OpaqueMap(t *testing.T) {
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"headers": {Type: "opaque_map"},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	headers := result.Config.Properties["headers"]
	require.NotNil(t, headers)
	assert.Equal(t, SchemaType("map"), headers.Type)
	assert.Equal(t, "go.opentelemetry.io/collector/config/configopaque.MapList", headers.GoStruct.Type)
	require.NotNil(t, headers.Values)
	assert.Equal(t, SchemaType("string"), headers.Values.Type)
}

func TestResolver_ResolveSchema_ExtendedType_UnknownAlias_PassThrough(t *testing.T) {
	// expandType is a no-op for unknown types; the generator handles them in resolveGoType.
	resolver := &Resolver{
		loader: NewLoader(""),
	}

	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"custom": {Type: "not_a_known_alias"},
		},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	assert.Equal(t, SchemaType("not_a_known_alias"), result.Config.Properties["custom"].Type)
}

func TestResolver_ResolveSchema_RebasesCustomDefaultRef(t *testing.T) {
	definition := func(customDefaultRef string) *ConfigsMetadata {
		return &ConfigsMetadata{
			ExportedConfigs: map[string]*ConfigMetadata{
				"protocol": {
					Type:     "string",
					GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: customDefaultRef}},
				},
			},
		}
	}

	tests := []struct {
		name             string
		propRef          string
		customDefaultRef string
		expected         string
	}{
		{
			name:             "sibling package, relative to definition",
			propRef:          "../samplepkg.protocol",
			customDefaultRef: "./internal/metadata.NewDefaultProtocol",
			expected:         "../samplepkg/internal/metadata.NewDefaultProtocol",
		},
		{
			name:             "sibling package, parent relative",
			propRef:          "../samplepkg.protocol",
			customDefaultRef: "../otherpkg.NewDefaultProtocol",
			expected:         "../otherpkg.NewDefaultProtocol",
		},
		{
			name:             "subpackage keeps relative prefix",
			propRef:          "./sub.protocol",
			customDefaultRef: "./internal/metadata.NewDefaultProtocol",
			expected:         "./sub/internal/metadata.NewDefaultProtocol",
		},
		{
			name:             "local definition, root relative",
			propRef:          "../samplepkg.protocol",
			customDefaultRef: "/config/confighttp.NewDefaultProtocol",
			expected:         "/config/confighttp.NewDefaultProtocol",
		},
		{
			name:             "external definition, relative to definition",
			propRef:          "go.opentelemetry.io/collector/config/confighttp.protocol",
			customDefaultRef: "./internal/metadata.NewDefaultProtocol",
			expected:         "go.opentelemetry.io/collector/config/confighttp/internal/metadata.NewDefaultProtocol",
		},
		{
			name:             "external definition, root relative",
			propRef:          "go.opentelemetry.io/collector/config/confighttp.protocol",
			customDefaultRef: "/config/configauth.NewDefaultProtocol",
			expected:         "go.opentelemetry.io/collector/config/configauth.NewDefaultProtocol",
		},
		{
			name:             "full import path",
			propRef:          "go.opentelemetry.io/collector/config/confighttp.protocol",
			customDefaultRef: "example.com/mod/otherpkg.NewDefaultProtocol",
			expected:         "example.com/mod/otherpkg.NewDefaultProtocol",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := &Resolver{loader: &mockLoader{schemas: map[string]*ConfigsMetadata{
				tt.propRef: definition(tt.customDefaultRef),
			}}}
			src := &ConfigsMetadata{Config: &ConfigMetadata{
				Type:       "object",
				Properties: map[string]*ConfigMetadata{"proto": {Ref: tt.propRef}},
			}}

			result, err := resolver.ResolveSchema(src)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result.Config.Properties["proto"].GoStruct.CustomDefault.Ref)
		})
	}
}

func TestResolver_ResolveSchema_RebasesCustomDefaultRefOnceThroughRefChain(t *testing.T) {
	samplepkg := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"protocol": {Ref: "base_protocol"},
			"base_protocol": {
				Type:     "string",
				GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "./internal/metadata.NewDefaultProtocol"}},
			},
		},
	}
	resolver := &Resolver{loader: &mockLoader{schemas: map[string]*ConfigsMetadata{"./sub.protocol": samplepkg}}}
	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type:       "object",
		Properties: map[string]*ConfigMetadata{"proto": {Ref: "./sub.protocol"}},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	assert.Equal(t, "./sub/internal/metadata.NewDefaultProtocol", result.Config.Properties["proto"].GoStruct.CustomDefault.Ref)
	assert.Equal(t, "./internal/metadata.NewDefaultProtocol", samplepkg.ExportedConfigs["base_protocol"].GoStruct.CustomDefault.Ref)
}

func TestResolver_ResolveSchema_RebasesCustomDefaultRefOnceThroughCrossPackageRefChain(t *testing.T) {
	sub := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{"protocol": {Ref: "./nested.base_protocol"}},
	}
	nested := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"base_protocol": {
				Type:     "string",
				GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "./internal/metadata.NewDefaultProtocol"}},
			},
		},
	}
	resolver := &Resolver{loader: &mockLoader{schemas: map[string]*ConfigsMetadata{
		"./sub.protocol":           sub,
		"sub/nested.base_protocol": nested,
	}}}
	src := &ConfigsMetadata{Config: &ConfigMetadata{
		Type:       "object",
		Properties: map[string]*ConfigMetadata{"proto": {Ref: "./sub.protocol"}},
	}}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	assert.Equal(t, "./sub/nested/internal/metadata.NewDefaultProtocol", result.Config.Properties["proto"].GoStruct.CustomDefault.Ref)
	assert.Equal(t, "./internal/metadata.NewDefaultProtocol", nested.ExportedConfigs["base_protocol"].GoStruct.CustomDefault.Ref)
}

func TestResolver_ResolveSchema_DoesNotRebaseCustomDefaultRef(t *testing.T) {
	samplepkg := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"protocol": {
				Type:     "string",
				GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "./internal/metadata.NewDefaultProtocol"}},
			},
		},
	}
	resolver := &Resolver{loader: &mockLoader{schemas: map[string]*ConfigsMetadata{"../samplepkg.protocol": samplepkg}}}
	src := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"internal": {Ref: "local_protocol"},
				"own": {
					Ref:      "../samplepkg.protocol",
					GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "./internal/metadata.NewOwnProtocol"}},
				},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"local_protocol": {
				Type:     "string",
				GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Ref: "./internal/metadata.NewDefaultProtocol"}},
			},
		},
	}

	result, err := resolver.ResolveSchema(src)
	require.NoError(t, err)
	assert.Equal(t, "./internal/metadata.NewDefaultProtocol", result.Config.Properties["internal"].GoStruct.CustomDefault.Ref)
	assert.Equal(t, "./internal/metadata.NewOwnProtocol", result.Config.Properties["own"].GoStruct.CustomDefault.Ref)
}
