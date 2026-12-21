// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package cfggen

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func defaultValue(value any) any {
	return value
}

func TestMapGoType_BasicTypes(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		propName string
		expected string
	}{
		{
			name:     "string type",
			metadata: &ConfigMetadata{Type: "string"},
			propName: "field",
			expected: "string",
		},
		{
			name:     "int type",
			metadata: &ConfigMetadata{Type: "int"},
			propName: "field",
			expected: "int",
		},
		{
			name:     "float64 type",
			metadata: &ConfigMetadata{Type: "float64"},
			propName: "field",
			expected: "float64",
		},
		{
			name:     "bool type",
			metadata: &ConfigMetadata{Type: "bool"},
			propName: "field",
			expected: "bool",
		},
		{
			name:     "empty type defaults to any",
			metadata: &ConfigMetadata{Type: ""},
			propName: "field",
			expected: "any",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := MapGoType(tt.metadata, tt.propName, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestPrimitiveGoType(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected string
		wantErr  bool
	}{
		{
			name:     "string",
			metadata: &ConfigMetadata{Type: "string"},
			expected: "string",
		},
		{
			name:     "int",
			metadata: &ConfigMetadata{Type: "int"},
			expected: "int",
		},
		{
			name:     "float64",
			metadata: &ConfigMetadata{Type: "float64"},
			expected: "float64",
		},
		{
			name:     "bool",
			metadata: &ConfigMetadata{Type: "bool"},
			expected: "bool",
		},
		{
			name:     "custom primitive Go type",
			metadata: &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "github.com/example/pkg.CustomString"}},
			expected: "pkg.CustomString",
		},
		{
			name:     "non primitive",
			metadata: &ConfigMetadata{Type: "object"},
			wantErr:  true,
		},
		{
			name:    "nil schema",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, !tt.wantErr, IsPrimitiveSchema(tt.metadata))
			result, err := PrimitiveGoType(tt.metadata, GeneratorEnv{rootPackage: "", componentPackage: ""})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_FormattedStrings(t *testing.T) {
	tests := []struct {
		name     string
		goType   string
		expected string
	}{
		{
			name:     "date-time format",
			goType:   "time.Time",
			expected: "time.Time",
		},
		{
			name:     "duration format",
			goType:   "time.Duration",
			expected: "time.Duration",
		},
		{
			name:     "no format",
			goType:   "",
			expected: "string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &ConfigMetadata{
				Type:     "string",
				GoStruct: GoStructConfig{Type: tt.goType},
			}
			result, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_Arrays(t *testing.T) {
	compPkg := "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"

	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected string
	}{
		{
			name: "slice with string value type",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "string"},
			},
			expected: "[]string",
		},
		{
			name: "slice with int value type",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "int"},
			},
			expected: "[]int",
		},
		{
			name: "slice with ref value type",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Ref: "./internal/metadata.custom_type"},
			},
			expected: "[]metadata.CustomType",
		},
		{
			name: "slice with nested object value type",
			metadata: &ConfigMetadata{
				Type: "slice",
				Values: &ConfigMetadata{
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"name": {Type: "string"},
					},
				},
			},
			expected: "[]FieldItem",
		},
		{
			name: "slice without value type defaults to any",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: nil,
			},
			expected: "[]any",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := MapGoType(tt.metadata, "field", GeneratorEnv{rootPackage: "", componentPackage: compPkg})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_Objects(t *testing.T) {
	compPkg := "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"

	tests := []struct {
		name     string
		metadata *ConfigMetadata
		propName string
		expected string
	}{
		{
			name: "map with string value type",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "string"},
			},
			propName: "field",
			expected: "map[string]string",
		},
		{
			name: "map with int value type",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "int"},
			},
			propName: "field",
			expected: "map[string]int",
		},
		{
			name: "map with ref value type",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Ref: "./internal/metadata.custom_type"},
			},
			propName: "field",
			expected: "map[string]metadata.CustomType",
		},
		{
			name: "map without value type defaults to map[string]any",
			metadata: &ConfigMetadata{
				Type: "map",
			},
			propName: "field",
			expected: "map[string]any",
		},
		{
			name: "object with properties",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
			propName: "my_config",
			expected: "MyConfig",
		},
		{
			name: "map of slices of objects",
			metadata: &ConfigMetadata{
				Type: "map",
				Values: &ConfigMetadata{
					Type: "slice",
					Values: &ConfigMetadata{
						Type: "object",
						Properties: map[string]*ConfigMetadata{
							"id": {Type: "integer"},
						},
					},
				},
			},
			propName: "field",
			expected: "map[string][]FieldItem",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := MapGoType(tt.metadata, tt.propName, GeneratorEnv{rootPackage: "", componentPackage: compPkg})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_CustomTypes(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected string
	}{
		{
			name: "custom type with primitive go type — uses type field not go_struct.type",
			metadata: &ConfigMetadata{
				Type: "rune",
			},
			expected: "rune",
		},
		{
			name: "custom type with external package",
			metadata: &ConfigMetadata{
				Type:     "object",
				GoStruct: GoStructConfig{Type: "github.com/example/pkg.CustomType"},
			},
			expected: "pkg.CustomType",
		},
		{
			name: "custom type without package",
			metadata: &ConfigMetadata{
				Type:     "object",
				GoStruct: GoStructConfig{Type: "my_custom_type"},
			},
			expected: "MyCustomType",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := MapGoType(tt.metadata, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_References(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "internal reference",
			ref:      "my_type",
			expected: "MyType",
		},
		{
			name:     "external reference",
			ref:      "go.opentelemetry.io/collector/component.Config",
			expected: "component.Config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &ConfigMetadata{
				Ref: tt.ref,
			}
			result, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_Modifiers(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected string
	}{
		{
			name: "optional type",
			metadata: &ConfigMetadata{
				Type:       "string",
				IsOptional: true,
			},
			expected: "configoptional.Optional[string]",
		},
		{
			name: "pointer type",
			metadata: &ConfigMetadata{
				Type:      "string",
				IsPointer: true,
			},
			expected: "*string",
		},
		{
			name: "optional pointer",
			metadata: &ConfigMetadata{
				Type:       "string",
				IsOptional: true,
				IsPointer:  true,
			},
			expected: "configoptional.Optional[*string]",
		},
		{
			name: "slice of pointers",
			metadata: &ConfigMetadata{
				Type: "slice",
				Values: &ConfigMetadata{
					Type:      "string",
					IsPointer: true,
				},
			},
			expected: "[]*string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := MapGoType(tt.metadata, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestMapGoType_NilInput(t *testing.T) {
	_, err := MapGoType(nil, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "nil ConfigMetadata")
}

func TestMapGoType_UnknownTypePassThrough(t *testing.T) {
	// Unknown types are passed through as-is so metadata.yaml authors can reference
	// custom Go types directly in the type field without a go_struct.type override.
	md := &ConfigMetadata{
		Type: "custom_vendor_type",
	}
	result, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Equal(t, "custom_vendor_type", result)
}

func TestExtractImports_BasicTypes(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []string
	}{
		{
			name:     "no imports for basic types",
			metadata: &ConfigMetadata{Type: "string"},
			expected: []string{},
		},
		{
			name: "time import for date-time format",
			metadata: &ConfigMetadata{
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Time"},
			},
			expected: []string{"time"},
		},
		{
			name: "time import for duration format",
			metadata: &ConfigMetadata{
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
			expected: []string{"time"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExtractImportsFromConfig(tt.metadata, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.ElementsMatch(t, tt.expected, result)
		})
	}
}

func TestExtractImports_CustomTypes(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []string
	}{
		{
			name: "external custom type",
			metadata: &ConfigMetadata{
				Type:     "object",
				GoStruct: GoStructConfig{Type: "github.com/example/pkg.CustomType"},
			},
			expected: []string{"github.com/example/pkg"},
		},
		{
			name: "external reference",
			metadata: &ConfigMetadata{
				Ref: "go.opentelemetry.io/collector/component.Config",
			},
			expected: []string{"go.opentelemetry.io/collector/component"},
		},
		{
			name: "no import for internal reference",
			metadata: &ConfigMetadata{
				Ref: "my_type",
			},
			expected: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExtractImportsFromConfig(tt.metadata, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.ElementsMatch(t, tt.expected, result)
		})
	}
}

func TestExtractImports_LocalRef(t *testing.T) {
	rootPkg := "go.opentelemetry.io/collector"
	compPkg := "go.opentelemetry.io/collector/scraper/scraperhelper"

	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []string
	}{
		{
			name: "local absolute reference",
			metadata: &ConfigMetadata{
				Ref: "/config/confighttp.client_config",
			},
			expected: []string{"go.opentelemetry.io/collector/config/confighttp"},
		},
		{
			name: "local relative reference",
			metadata: &ConfigMetadata{
				Ref: "./internal/metadata.custom_type",
			},
			expected: []string{"go.opentelemetry.io/collector/scraper/scraperhelper/internal/metadata"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExtractImportsFromConfig(tt.metadata, GeneratorEnv{rootPackage: rootPkg, componentPackage: compPkg})
			require.NoError(t, err)
			require.ElementsMatch(t, tt.expected, result)
		})
	}
}

func TestExtractImports_Optional(t *testing.T) {
	md := &ConfigMetadata{
		Type:       "string",
		IsOptional: true,
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "go.opentelemetry.io/collector/config/configoptional")
}

func TestExtractImports_ResolvedReferenceIncludesDefaultOverrideImports(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Ref:  "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
		Properties: map[string]*ConfigMetadata{
			"timeout": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
		},
		Default: defaultValue(map[string]any{"timeout": "30s"}),
	}

	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"go.opentelemetry.io/collector/scraper/scraperhelper", "time"}, result)
}

func TestCollectCustomDefaultImports(t *testing.T) {
	tests := []struct {
		name         string
		metadata     *ConfigMetadata
		defaultValue any
		expected     []string
	}{
		{
			name:         "nil metadata",
			defaultValue: map[string]any{"timeout": "30s"},
		},
		{
			name: "ignored default",
			metadata: &ConfigMetadata{
				Type:     "object",
				GoStruct: GoStructConfig{IgnoreDefault: true},
				Properties: map[string]*ConfigMetadata{
					"timeout": {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
				},
			},
			defaultValue: map[string]any{"timeout": "30s"},
		},
		{
			name: "map schema does not inspect entries",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
			},
			defaultValue: map[string]any{"timeout": "30s"},
		},
		{
			name: "missing property is ignored",
			metadata: &ConfigMetadata{
				Type:       "object",
				Properties: map[string]*ConfigMetadata{},
			},
			defaultValue: map[string]any{"timeout": "30s"},
		},
		{
			name: "map default imports overridden property types",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"timeout": {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
				},
			},
			defaultValue: map[string]any{"timeout": "30s"},
			expected:     []string{"time"},
		},
		{
			name: "slice default imports object value type property types",
			metadata: &ConfigMetadata{
				Type: "slice",
				Values: &ConfigMetadata{
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"timestamp": {Type: "string", GoStruct: GoStructConfig{Type: "time.Time"}},
					},
				},
			},
			defaultValue: []any{map[string]any{"timestamp": "2026-04-30T00:00:00Z"}},
			expected:     []string{"time"},
		},
		{
			name: "slice default with non-object value type does not inspect entries",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
			},
			defaultValue: []any{"30s"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			imports := map[string]bool{}
			env := GeneratorEnv{rootPackage: "", componentPackage: ""}

			require.NoError(t, collectCustomDefaultImports(tt.metadata, tt.defaultValue, imports, env))
			require.ElementsMatch(t, tt.expected, slices.Collect(maps.Keys(imports)))
		})
	}
}

func TestExtractImports_InternalResolvedReferenceIncludesNestedImports(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Ref:  "plain_config",
		Properties: map[string]*ConfigMetadata{
			"timeout": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
		},
	}

	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Equal(t, []string{"time"}, result)
}

func TestExtractImports_ResolvedReferenceOptional(t *testing.T) {
	md := &ConfigMetadata{
		Type:       "object",
		Ref:        "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
		IsOptional: true,
	}

	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		"go.opentelemetry.io/collector/config/confighttp",
		"go.opentelemetry.io/collector/config/configoptional",
	}, result)
}

func TestExtractImports_Nested(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"timeout": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
			"nested": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"timestamp": {
						Type:     "string",
						GoStruct: GoStructConfig{Type: "time.Time"},
					},
				},
			},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "time")
}

func TestExtractImports_AllOf(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"time": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "time")
}

func TestExtractImports_SliceValueType(t *testing.T) {
	md := &ConfigMetadata{
		Type: "slice",
		Values: &ConfigMetadata{
			Type:     "string",
			GoStruct: GoStructConfig{Type: "time.Time"},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "time")
}

func TestExtractImports_MapValueType(t *testing.T) {
	md := &ConfigMetadata{
		Type: "map",
		Values: &ConfigMetadata{
			Type:     "string",
			GoStruct: GoStructConfig{Type: "time.Duration"},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "time")
}

func TestExtractImports_Defs(t *testing.T) {
	md := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"CustomType": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Time"},
			},
		},
	}
	result, err := ExtractImports(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "time")
}

func TestExtractImports_NilInput(t *testing.T) {
	result, err := ExtractImportsFromConfig(nil, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Nil(t, result)
}

func TestFormatTypeName_InternalReferences(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "simple name",
			ref:      "my_type",
			expected: "MyType",
		},
		{
			name:     "snake case",
			ref:      "my_custom_type",
			expected: "MyCustomType",
		},
		{
			name:     "already formatted",
			ref:      "MyType",
			expected: "MyType",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := FormatTypeName(tt.ref, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestFormatTypeName_PrimitiveTypes(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "string",
			ref:      "string",
			expected: "string",
		},
		{
			name:     "int",
			ref:      "int",
			expected: "int",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := FormatTypeName(tt.ref, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestFormatTypeName_ExternalReferences(t *testing.T) {
	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "full package path",
			ref:      "go.opentelemetry.io/collector/component.Config",
			expected: "component.Config",
		},
		{
			name:     "nested package",
			ref:      "github.com/example/pkg/subpkg.Type",
			expected: "subpkg.Type",
		},
		{
			name:     "type name needs formatting",
			ref:      "github.com/example/pkg.my_type",
			expected: "pkg.MyType",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := FormatTypeName(tt.ref, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestFormatTypeName_LocalReferences(t *testing.T) {
	rootPkg := "go.opentelemetry.io/collector"
	compPkg := "go.opentelemetry.io/collector/scraper/scraperhelper"

	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "local absolute",
			ref:      "/config/confighttp.client_config",
			expected: "confighttp.ClientConfig",
		},
		{
			name:     "local relative",
			ref:      "./internal/metadata.metrics_builder",
			expected: "metadata.MetricsBuilder",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := FormatTypeName(tt.ref, GeneratorEnv{rootPackage: rootPkg, componentPackage: compPkg})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestFormatTypeName_InvalidInput(t *testing.T) {
	tests := []struct {
		name string
		ref  string
	}{
		{
			name: "empty type name after dot",
			ref:  "github.com/example/pkg.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := FormatTypeName(tt.ref, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.Error(t, err)
		})
	}
}

func TestExtractDefs_Basic(t *testing.T) {
	md := &ConfigsMetadata{
		ExportedConfigs: map[string]*ConfigMetadata{
			"CustomType": {
				Type: "string",
			},
			"AnotherType": {
				Type: "integer",
			},
		},
	}

	result := ExtractDefs(md)
	require.Len(t, result, 2)
	require.Contains(t, result, "CustomType")
	require.Contains(t, result, "AnotherType")
}

func TestExtractDefs_EmbeddedObjects(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"config": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Len(t, result, 1)
	require.Contains(t, result, "config")
	require.Equal(t, SchemaType("object"), result["config"].Type)
}

func TestExtractDefs_MapValueObject(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"labels": {
				Type: "map",
				Values: &ConfigMetadata{
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"name": {Type: "string"},
					},
				},
			},
			"custom": {
				Type:     "object",
				GoStruct: GoStructConfig{Type: "github.com/example/pkg.Custom"},
				Properties: map[string]*ConfigMetadata{
					"ignored": {Type: "string"},
				},
			},
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Len(t, result, 1)
	require.Contains(t, result, "labels_item")
	require.Same(t, md.Properties["labels"].Values, result["labels_item"])
}

func TestExtractDefs_SliceValueObject(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"servers": {
				Type: "slice",
				Values: &ConfigMetadata{
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"host": {Type: "string"},
					},
				},
			},
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Len(t, result, 1)
	require.Contains(t, result, "servers_item")
	require.Equal(t, SchemaType("object"), result["servers_item"].Type)
}

func TestExtractDefs_InternalResolvedReference(t *testing.T) {
	md := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"config": {
					Type: "object",
					Ref:  "plain_config",
					Properties: map[string]*ConfigMetadata{
						"nested": {
							Type: "object",
							Properties: map[string]*ConfigMetadata{
								"name": {Type: "string"},
							},
						},
					},
				},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"nested_def": {Type: "string"},
		},
	}

	result := ExtractDefs(md)
	require.Len(t, result, 3)
	require.Same(t, md.Config.Properties["config"], result["plain_config"])
	require.Contains(t, result, "nested")
	require.Contains(t, result, "nested_def")
}

func TestExtractDefs_PreservesExplicitDefOverResolvedFieldCopy(t *testing.T) {
	aliasMaximum := 65535.0
	fieldMaximum := 10000.0
	md := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"port": {
					Type:    "integer",
					Ref:     "port_number",
					Maximum: &fieldMaximum,
				},
			},
		},
		ExportedConfigs: map[string]*ConfigMetadata{
			"port_number": {
				Type:    "integer",
				Maximum: &aliasMaximum,
			},
		},
	}

	result := ExtractDefs(md)

	require.NotSame(t, md.Config.Properties["port"], result["port_number"])
	require.NotNil(t, result["port_number"].Maximum)
	require.InEpsilon(t, aliasMaximum, *result["port_number"].Maximum, 1e-9)
}

func TestExtractDefs_SkipsExternalResolvedReference(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"config": {
				Type: "object",
				Ref:  "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
				Properties: map[string]*ConfigMetadata{
					"nested": {
						Type: "object",
						Properties: map[string]*ConfigMetadata{
							"name": {Type: "string"},
						},
					},
				},
			},
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Empty(t, result)
}

func TestExtractDefs_NilInput(t *testing.T) {
	result := ExtractDefsFromConfig(nil)
	require.Empty(t, result)
}

func TestExtractDefs_EmptyInput(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
	}
	result := ExtractDefsFromConfig(md)
	require.Empty(t, result)
}

func TestExtractDefs_AllOfInternalRef(t *testing.T) {
	embeddedType := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"field": {Type: "string"},
		},
		Ref: "embedded_type",
	}
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"embedded": embeddedType,
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Len(t, result, 1)
	require.Contains(t, result, "embedded_type")
	require.Same(t, embeddedType, result["embedded_type"])
}

func TestExtractDefs_AllOfMultipleInternalRefs(t *testing.T) {
	// Two allOf entries, each resolving from a distinct internal definition.
	typeA := &ConfigMetadata{
		Type:       "object",
		Ref:        "type_a",
		Properties: map[string]*ConfigMetadata{"x": {Type: "string"}},
	}
	typeB := &ConfigMetadata{
		Type:       "object",
		Ref:        "type_b",
		Properties: map[string]*ConfigMetadata{"y": {Type: "integer"}},
	}
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"a": typeA,
			"b": typeB,
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Len(t, result, 2)
	require.Same(t, typeA, result["type_a"])
	require.Same(t, typeB, result["type_b"])
}

func TestExtractDefs_AllOfExternalRefSkipped(t *testing.T) {
	// An allOf entry that resolved from an external reference must NOT be emitted
	// (there is nothing to generate for it locally).
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"controller": {
				Type:       "object",
				Ref:        "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
				Properties: map[string]*ConfigMetadata{"timeout": {Type: "string"}},
			},
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Empty(t, result)
}

func TestExtractDefs_AllOfInternalRefWithNestedProperties(t *testing.T) {
	// An allOf-referenced type that itself contains an inline nested object must
	// also emit the nested type definition.
	embedded := &ConfigMetadata{
		Type: "object",
		Ref:  "embedded_type",
		Properties: map[string]*ConfigMetadata{
			"nested": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"value": {Type: "string"},
				},
			},
		},
	}
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"embedded": embedded,
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Contains(t, result, "embedded_type")
	require.Contains(t, result, "nested")
}

func TestNewCfgFns_ExtractImports(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/comp"})

	extractImports := fns["extractImports"].(func(*ConfigsMetadata) []string)

	// nil input returns nil
	require.Nil(t, extractImports(nil))

	// valid input returns imports
	md := &ConfigsMetadata{
		Config: &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
	}
	result := extractImports(md)
	require.Contains(t, result, "time")

	// unresolvable go_struct.type: extractImports panics
	errMd := &ConfigsMetadata{
		Config: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
	}
	require.Panics(t, func() { extractImports(errMd) })
}

func TestNewCfgFns_ExtractDefs(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})

	extractDefs := fns["extractDefs"].(func(*ConfigsMetadata) map[string]*ConfigMetadata)

	// nil input returns nil
	require.Nil(t, extractDefs(nil))

	// valid input
	md := &ConfigsMetadata{
		Config: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"my_type": {
					Type: "object",
					Properties: map[string]*ConfigMetadata{
						"name": {Type: "string"},
					},
				},
			},
		},
	}
	result := extractDefs(md)
	require.Contains(t, result, "my_type")
}

func TestNewCfgFns_Entry(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})
	entry := fns["entry"].(func(string, *ConfigMetadata) map[string]any)
	metadata := &ConfigMetadata{Type: ObjectType}

	require.Equal(t, map[string]any{
		"name": "Config",
		"data": metadata,
	}, entry("Config", metadata))
}

func TestNewCfgFns_MapGoType(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})

	mapGoType := fns["mapGoType"].(func(*ConfigMetadata, string) string)

	// nil input returns "any"
	require.Equal(t, "any", mapGoType(nil, "field"))

	// valid input
	require.Equal(t, "string", mapGoType(&ConfigMetadata{Type: "string"}, "field"))
	require.Panics(t, func() {
		mapGoType(&ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}}, "field")
	})
}

func TestNewCfgFns_PublicType(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})

	publicType := fns["publicType"].(func(string) string)

	require.Equal(t, "MyType", publicType("my_type"))
	require.Equal(t, "component.Config", publicType("go.opentelemetry.io/collector/component.Config"))
	require.Panics(t, func() {
		publicType("github.com/pkg.")
	})
}

func TestCamelVar(t *testing.T) {
	require.Equal(t, "controllerConfig",
		CamelVar("go.opentelemetry.io/collector/scraper/scraperhelper.controller_config"))
	require.Equal(t, "plainConfig", CamelVar("plain_config"))
	require.Panics(t, func() { CamelVar("") })
}

func TestNewCfgFns_CamelVar(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})
	camelVar := fns["camelVar"].(func(string) string)
	require.Equal(t, "controllerConfig",
		camelVar("go.opentelemetry.io/collector/scraper/scraperhelper.controller_config"))
	require.Panics(t, func() { camelVar("") })
}

func TestWithCfgFns(t *testing.T) {
	base := map[string]any{"existing": "value"}
	result := WithCfgFns(base, GeneratorEnv{rootPackage: "", componentPackage: ""})

	require.Equal(t, "value", result["existing"])
	require.Contains(t, result, "mapGoType")
	require.Contains(t, result, "extractImports")
	require.Contains(t, result, "extractDefs")
	require.Contains(t, result, "formatDefaultValue")
	require.Contains(t, result, "mapCustomDefaults")
	require.Contains(t, result, "hasDefaultValue")
	require.Contains(t, result, "publicType")
	require.Contains(t, result, "camelVar")
	require.Contains(t, result, "isRequired")
	require.Contains(t, result, "shouldOmitEmpty")
}

func TestExtractValidators_DurationPattern(t *testing.T) {
	md := &ConfigMetadata{
		Type:     StringType,
		GoStruct: GoStructConfig{Type: "time.Duration"},
		Pattern:  `^duration$`,
	}

	require.Empty(t, ExtractValidators("config", md))
}

func TestExtractValidators_RefDoesNotStopSiblingValidation(t *testing.T) {
	minLength := 1
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"base": {Ref: "base_config"},
			"name": {Type: StringType, MinLength: &minLength},
		},
	}

	validators := ExtractValidators("config", md)
	require.Len(t, validators, 1)
	require.Equal(t, "name", validators[0].FieldName)
}

func TestResolveGoType_CustomTypeFormatError(t *testing.T) {
	// go_struct.type with invalid empty type name after dot triggers FormatTypeName error
	md := &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}}
	_, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to format custom type")
}

func TestResolveGoType_RefFormatError(t *testing.T) {
	// Ref with invalid empty type name after dot triggers FormatTypeName error
	md := &ConfigMetadata{Ref: "github.com/pkg."}
	_, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to format reference type")
}

func TestGeneratorEnvWithOrigin(t *testing.T) {
	env := GeneratorEnv{refOrigin: "go.opentelemetry.io/collector/config/configgrpc"}
	tests := []struct {
		name     string
		md       *ConfigMetadata
		expected string
	}{
		{
			name:     "nil metadata keeps origin",
			md:       nil,
			expected: env.refOrigin,
		},
		{
			name:     "no reference keeps origin",
			md:       &ConfigMetadata{},
			expected: env.refOrigin,
		},
		{
			name:     "invalid reference keeps origin",
			md:       &ConfigMetadata{Ref: "github.com/pkg."},
			expected: env.refOrigin,
		},
		{
			name:     "external reference sets origin",
			md:       &ConfigMetadata{Ref: "go.opentelemetry.io/collector/config/confighttp.client_config"},
			expected: "go.opentelemetry.io/collector/config/confighttp",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, env.withOrigin(tt.md).refOrigin)
		})
	}
}

func TestResolveGoType_SliceValueTypeError(t *testing.T) {
	// Slice whose value type go_struct.type is malformed
	md := &ConfigMetadata{
		Type:   "slice",
		Values: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
	}
	_, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve slice value type")
}

func TestResolveGoType_MapValueTypeError(t *testing.T) {
	// Map whose value type go_struct.type is malformed
	md := &ConfigMetadata{
		Type:   "map",
		Values: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
	}
	_, err := MapGoType(md, "field", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve map value type")
}

func TestResolveGoType_EmbeddedObjectNameError(t *testing.T) {
	// Object with properties but propName that cannot be formatted as an identifier
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"x": {Type: "string"},
		},
	}
	_, err := MapGoType(md, "", GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to format embedded object type name")
}

func TestExtractImports_PropError(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"bad": {GoStruct: GoStructConfig{Type: "github.com/pkg."}, Type: "object"},
		},
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_GoTypeError(t *testing.T) {
	md := &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_RefError(t *testing.T) {
	md := &ConfigMetadata{Ref: "github.com/pkg."}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for reference")
}

func TestExtractImports_SliceValueTypeError(t *testing.T) {
	md := &ConfigMetadata{
		Type:   "slice",
		Values: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_AllOfError(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"bad": {GoStruct: GoStructConfig{Type: "github.com/pkg."}},
		},
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_DefsError(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"bad": {GoStruct: GoStructConfig{Type: "github.com/pkg."}},
		},
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_MapValueTypeError(t *testing.T) {
	md := &ConfigMetadata{
		Type:   "map",
		Values: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_ContentSchemaError(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"bad": {GoStruct: GoStructConfig{Type: "github.com/pkg."}},
		},
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_ExternalRefDefaultsError(t *testing.T) {
	// collectImports on the prop itself fails (line 294-295 in collectCustomDefaultImports)
	md := &ConfigMetadata{
		Ref: "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
		Properties: map[string]*ConfigMetadata{
			"timeout": {GoStruct: GoStructConfig{Type: "github.com/pkg."}},
		},
		Default: defaultValue(map[string]any{"timeout": "30s"}),
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_ExternalRefNestedDefaultsError(t *testing.T) {
	md := &ConfigMetadata{
		Ref: "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
		Properties: map[string]*ConfigMetadata{
			"nested": {
				Ref: "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
				Properties: map[string]*ConfigMetadata{
					"bad": {GoStruct: GoStructConfig{Type: "github.com/pkg."}},
				},
			},
		},
		Default: defaultValue(map[string]any{
			"nested": map[string]any{"bad": "value"},
		}),
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_ExternalRefSliceDefaultsError(t *testing.T) {
	// collectCustomDefaultImports over slice value type fails
	md := &ConfigMetadata{
		Ref:  "go.opentelemetry.io/collector/scraper/scraperhelper.ControllerConfig",
		Type: "slice",
		Values: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"bad": {GoStruct: GoStructConfig{Type: "github.com/pkg."}},
			},
		},
		Default: defaultValue([]any{map[string]any{"bad": "value"}}),
	}
	_, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to resolve import for custom type")
}

func TestExtractImports_SliceValueTypePath(t *testing.T) {
	md := &ConfigMetadata{
		Type: "slice",
		Values: &ConfigMetadata{
			Type:       "string",
			IsOptional: true,
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "go.opentelemetry.io/collector/config/configoptional")
}

func TestExtractImports_DefsPath(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"T": {
				Type:       "string",
				IsOptional: true,
			},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "go.opentelemetry.io/collector/config/configoptional")
}

func TestExtractImports_ContentSchema(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"content": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.Contains(t, result, "time")
}

func TestExtractImports_Pattern(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
	}{
		{
			name:     "direct pattern field",
			metadata: &ConfigMetadata{Type: "string", Pattern: `^[a-z]+$`},
		},
		{
			name: "pattern in nested property",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", Pattern: `^[a-z]+$`},
				},
			},
		},
		{
			name: "pattern in slice value type",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "string", Pattern: `^[a-z]+$`},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExtractImportsFromConfig(tt.metadata, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Contains(t, result, "regexp")
		})
	}
}

func TestExtractImports_NoPatternNoRegexpImport(t *testing.T) {
	md := &ConfigMetadata{Type: "string"}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.NotContains(t, result, "regexp")
}

func TestExtractImports_ErrorsImportForValidators(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
	}{
		{
			name: "required field triggers errors import",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"name"},
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
		},
		{
			name: "minLength triggers errors import",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", MinLength: new(1)},
				},
			},
		},
		{
			name: "maxLength triggers errors import",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", MaxLength: new(64)},
				},
			},
		},
		{
			name: "custom validator triggers errors import",
			metadata: &ConfigMetadata{
				Type:     "object",
				GoStruct: GoStructConfig{CustomValidator: &CustomValidatorConfig{}},
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
		},
		{
			name: "maximum triggers errors import",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"count": {Type: "integer", Maximum: new(100.0)},
				},
			},
		},
		{
			name: "enum triggers errors import",
			metadata: &ConfigMetadata{
				Type: "string",
				Enum: []any{"a", "b"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExtractImportsFromConfig(tt.metadata, GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.NoError(t, err)
			require.Contains(t, result, "errors")
		})
	}
}

func TestExtractImports_NoErrorsImportWithoutValidators(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"name": {Type: "string"},
		},
	}
	result, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.NoError(t, err)
	require.NotContains(t, result, "errors")
}

func TestValidationRules_Enabled(t *testing.T) {
	tests := []struct {
		name     string
		rules    ValidationRules
		expected bool
	}{
		{
			name:     "empty rules",
			rules:    ValidationRules{},
			expected: false,
		},
		{
			name:     "required only",
			rules:    ValidationRules{Required: true},
			expected: true,
		},
		{
			name:     "maxLength only",
			rules:    ValidationRules{MaxLength: new(64)},
			expected: true,
		},
		{
			name:     "minLength only",
			rules:    ValidationRules{MinLength: new(1)},
			expected: true,
		},
		{
			name:     "pattern only",
			rules:    ValidationRules{Pattern: new(`^[a-z]+$`)},
			expected: true,
		},
		{
			name:     "enum only",
			rules:    ValidationRules{Enum: []any{"a", "b"}},
			expected: true,
		},
		{
			name:     "item enum only",
			rules:    ValidationRules{ItemEnum: []any{"a", "b"}, ItemType: StringType},
			expected: true,
		},
		{
			name:     "required with value rule",
			rules:    ValidationRules{Required: true, MaxLength: new(64)},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.rules.Enabled())
		})
	}
}

func TestExtractValidators(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []Validator
	}{
		{
			name: "no validators",
			metadata: &ConfigMetadata{
				Type: "string",
			},
			expected: []Validator{},
		},
		{
			name:     "nil config",
			metadata: nil,
			expected: []Validator{},
		},
		{
			name: "required string field",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"name"},
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
			expected: []Validator{
				{
					FieldName:  "name",
					FieldType:  "string",
					IsOptional: false,
					IsPointer:  false,
					Rules:      ValidationRules{Required: true},
				},
			},
		},
		{
			name: "required optional field",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"name"},
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", IsOptional: true},
				},
			},
			expected: []Validator{
				{
					FieldName:  "name",
					FieldType:  "string",
					IsOptional: true,
					IsPointer:  false,
					Rules:      ValidationRules{Required: true},
				},
			},
		},
		{
			name: "required pointer field",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"name"},
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", IsPointer: true},
				},
			},
			expected: []Validator{
				{
					FieldName:  "name",
					FieldType:  "string",
					IsOptional: false,
					IsPointer:  true,
					Rules:      ValidationRules{Required: true},
				},
			},
		},
		{
			name: "map type but no required children emits nothing",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"labels": {
						Type:   "map",
						Values: &ConfigMetadata{Type: "string"},
					},
				},
			},
			expected: []Validator{},
		},
		{
			name: "GoName overrides propName in FieldName",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"storage"},
				Properties: map[string]*ConfigMetadata{
					"storage": {Type: "string", GoStruct: GoStructConfig{FieldName: "storage_id"}},
				},
			},
			expected: []Validator{
				{
					FieldName: "storage_id",
					FieldType: "string",
					Rules:     ValidationRules{Required: true},
				},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := ExtractValidators("config", test.metadata)
			require.Equal(t, test.expected, result)
		})
	}
}

func TestExtractValidators_StringValidators(t *testing.T) {
	maxLen := 64
	minLen := 3

	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []Validator
	}{
		{
			name: "maxLength only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", MaxLength: &maxLen},
				},
			},
			expected: []Validator{
				{
					FieldName: "name",
					FieldType: "string",
					Rules:     ValidationRules{MaxLength: &maxLen},
				},
			},
		},
		{
			name: "minLength only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", MinLength: &minLen},
				},
			},
			expected: []Validator{
				{
					FieldName: "name",
					FieldType: "string",
					Rules:     ValidationRules{MinLength: &minLen},
				},
			},
		},
		{
			name: "pattern only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", Pattern: `^[a-z]+$`},
				},
			},
			expected: []Validator{
				{
					FieldName: "name",
					FieldType: "string",
					Rules:     ValidationRules{Pattern: new(`^[a-z]+$`)},
				},
			},
		},
		{
			name: "all string validators without required",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", MinLength: &minLen, MaxLength: &maxLen, Pattern: `^[a-z]+$`},
				},
			},
			expected: []Validator{
				{
					FieldName: "name",
					FieldType: "string",
					Rules:     ValidationRules{MinLength: &minLen, MaxLength: &maxLen, Pattern: new(`^[a-z]+$`)},
				},
			},
		},
		{
			name: "required combined with string validators",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"name"},
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", MinLength: &minLen, MaxLength: &maxLen, Pattern: `^[a-z]+$`},
				},
			},
			expected: []Validator{
				{
					FieldName: "name",
					FieldType: "string",
					Rules:     ValidationRules{Required: true, MinLength: &minLen, MaxLength: &maxLen, Pattern: new(`^[a-z]+$`)},
				},
			},
		},
		{
			name: "nil minLength and maxLength produces no validator",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
			expected: []Validator{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractValidators("config", tt.metadata)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestExtractValidators_NumericValidators(t *testing.T) {
	minVal := 0.0
	maxVal := 100.0
	exclMinVal := 5.0
	exclMaxVal := 10.0

	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []Validator
	}{
		{
			name: "minimum only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"count": {Type: "number", Minimum: &minVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "count",
					FieldType: "number",
					Rules:     ValidationRules{Minimum: &minVal},
				},
			},
		},
		{
			name: "maximum only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"count": {Type: "number", Maximum: &maxVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "count",
					FieldType: "number",
					Rules:     ValidationRules{Maximum: &maxVal},
				},
			},
		},
		{
			name: "exclusiveMinimum only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"score": {Type: "number", ExclusiveMinimum: &exclMinVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "score",
					FieldType: "number",
					Rules:     ValidationRules{ExclusiveMinimum: &exclMinVal},
				},
			},
		},
		{
			name: "exclusiveMaximum only",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"score": {Type: "number", ExclusiveMaximum: &exclMaxVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "score",
					FieldType: "number",
					Rules:     ValidationRules{ExclusiveMaximum: &exclMaxVal},
				},
			},
		},
		{
			name: "all numeric validators",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"value": {Type: "number", Minimum: &minVal, Maximum: &maxVal, ExclusiveMinimum: &exclMinVal, ExclusiveMaximum: &exclMaxVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "value",
					FieldType: "number",
					Rules:     ValidationRules{Minimum: &minVal, Maximum: &maxVal, ExclusiveMinimum: &exclMinVal, ExclusiveMaximum: &exclMaxVal},
				},
			},
		},
		{
			name: "integer type with numeric validators",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"retry_count": {Type: "integer", Minimum: &minVal, Maximum: &maxVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "retry_count",
					FieldType: "integer",
					Rules:     ValidationRules{Minimum: &minVal, Maximum: &maxVal},
				},
			},
		},
		{
			name: "nil numeric validators produces no validator",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"value": {Type: "number"},
				},
			},
			expected: []Validator{},
		},
		{
			name: "required combined with numeric validators",
			metadata: &ConfigMetadata{
				Type:     "object",
				Required: []string{"threshold"},
				Properties: map[string]*ConfigMetadata{
					"threshold": {Type: "number", Minimum: &minVal, Maximum: &maxVal},
				},
			},
			expected: []Validator{
				{
					FieldName: "threshold",
					FieldType: "number",
					Rules:     ValidationRules{Required: true, Minimum: &minVal, Maximum: &maxVal},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractValidators("config", tt.metadata)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestExtractValidators_InternalRefFromDefs_NoValidators(t *testing.T) {
	md := &ConfigMetadata{
		Ref: "plain_config",
	}

	result := ExtractValidators("config", md)
	require.Empty(t, result)
}

func TestExtractValidators_InternalRefFromDefs_RefNotFound(t *testing.T) {
	md := &ConfigMetadata{
		Ref: "missing_def",
	}

	result := ExtractValidators("config", md)
	require.Empty(t, result)
}

func TestExtractValidators_AllOf_NoRef(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"base": {
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"host": {Type: "string"},
				},
			},
		},
	}

	result := ExtractValidators("config", md)
	require.Empty(t, result)
}

func TestExtractValidators_AllOf_RefWithNoValidators(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"base": {Ref: "empty_base"},
		},
	}

	result := ExtractValidators("config", md)
	require.Empty(t, result)
}

func TestExtractValidators_CustomValidator(t *testing.T) {
	nonNil := new(CustomValidatorConfig)
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"http_client": {
				Ref:       "/config/confighttp.client_config",
				IsPointer: true,
				GoStruct:  GoStructConfig{CustomValidator: nonNil},
			},
		},
	}

	result := ExtractValidators("config", md)
	require.Len(t, result, 1)
	require.Equal(t, "http_client", result[0].FieldName)
	require.Equal(t, "validateHTTPClient", result[0].CustomValidator)
	require.Empty(t, result[0].Rules)
	require.True(t, result[0].IsPointer)
}

func TestExtractValidators_RequiredAndCustomValidator(t *testing.T) {
	nonNil := new(CustomValidatorConfig)
	md := &ConfigMetadata{
		Type:     "object",
		Required: []string{"http_client"},
		Properties: map[string]*ConfigMetadata{
			"http_client": {
				Ref:       "/config/confighttp.client_config",
				IsPointer: true,
				GoStruct:  GoStructConfig{CustomValidator: nonNil},
			},
		},
	}

	result := ExtractValidators("config", md)
	require.Len(t, result, 2)

	// First validator is the required check
	require.Equal(t, "http_client", result[0].FieldName)
	require.NotNil(t, result[0].Rules.Required)
	require.True(t, result[0].Rules.Required)
	require.Empty(t, result[0].CustomValidator)

	// Second validator is the custom validator
	require.Equal(t, "http_client", result[1].FieldName)
	require.Empty(t, result[1].Rules)
	require.Equal(t, "validateHTTPClient", result[1].CustomValidator)
}

func TestExtractValidators_NestedObjectPropertyCustomValidatorNotDuplicated(t *testing.T) {
	nonNil := new(CustomValidatorConfig)
	protocols := &ConfigMetadata{
		Type:     ObjectType,
		GoStruct: GoStructConfig{CustomValidator: nonNil},
		Properties: map[string]*ConfigMetadata{
			"grpc": {Type: "string"},
		},
	}
	md := &ConfigMetadata{
		Type:     "object",
		Required: []string{"protocols"},
		Properties: map[string]*ConfigMetadata{
			"protocols": protocols,
		},
	}

	result := ExtractValidators("config", md)
	require.Len(t, result, 1)
	require.Equal(t, "protocols", result[0].FieldName)
	require.True(t, result[0].Rules.Required)
	require.Empty(t, result[0].CustomValidator)

	defResult := ExtractValidators("protocols", protocols)
	require.Len(t, defResult, 1)
	require.Equal(t, "validateProtocols", defResult[0].CustomValidator)
	require.True(t, defResult[0].IsType)

	// Regression check for the bug this test's scenario reproduces: the
	// "protocols" entry is Required on a non-pointer object field, which the
	// requiredValidator template has no branch for, so it renders no code.
	require.False(t, AnyValidatorEmits(result), "required-only validator on a non-pointer object field must not be treated as emitting code")
	require.True(t, AnyValidatorEmits(defResult), "custom validator must be treated as emitting code")
}

func TestValidator_RequiredCheckEmitted(t *testing.T) {
	tests := []struct {
		name      string
		validator Validator
		expected  bool
	}{
		{
			name:      "pointer field",
			validator: Validator{IsPointer: true, FieldType: ObjectType},
			expected:  true,
		},
		{
			name:      "string field",
			validator: Validator{FieldType: StringType},
			expected:  true,
		},
		{
			name:      "slice field",
			validator: Validator{FieldType: SliceType},
			expected:  true,
		},
		{
			name:      "map field",
			validator: Validator{FieldType: MapType},
			expected:  true,
		},
		{
			name:      "non-pointer object field",
			validator: Validator{FieldType: ObjectType},
			expected:  false,
		},
		{
			name:      "non-pointer numeric field",
			validator: Validator{FieldType: IntType},
			expected:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.validator.RequiredCheckEmitted())
		})
	}
}

func TestValidator_Emits(t *testing.T) {
	tests := []struct {
		name      string
		validator Validator
		expected  bool
	}{
		{
			name:      "custom validator always emits",
			validator: Validator{CustomValidator: "validateFoo"},
			expected:  true,
		},
		{
			name:      "value rule emits regardless of field type",
			validator: Validator{FieldType: ObjectType, Rules: ValidationRules{MinLength: new(1)}},
			expected:  true,
		},
		{
			name:      "required string field emits",
			validator: Validator{FieldType: StringType, Rules: ValidationRules{Required: true}},
			expected:  true,
		},
		{
			name:      "required non-pointer object field does not emit",
			validator: Validator{FieldType: ObjectType, Rules: ValidationRules{Required: true}},
			expected:  false,
		},
		{
			name:      "required pointer object field emits",
			validator: Validator{FieldType: ObjectType, IsPointer: true, Rules: ValidationRules{Required: true}},
			expected:  true,
		},
		{
			name:      "no rules and no custom validator does not emit",
			validator: Validator{FieldType: ObjectType},
			expected:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.validator.Emits())
		})
	}
}

func TestAnyValidatorEmits(t *testing.T) {
	require.False(t, AnyValidatorEmits(nil))
	require.False(t, AnyValidatorEmits([]Validator{}))

	require.False(t, AnyValidatorEmits([]Validator{
		{FieldName: "protocols", FieldType: ObjectType, Rules: ValidationRules{Required: true}},
	}), "a slice with only no-op validators must report no emission")

	require.True(t, AnyValidatorEmits([]Validator{
		{FieldName: "protocols", FieldType: ObjectType, Rules: ValidationRules{Required: true}},
		{FieldName: "endpoint", FieldType: StringType, Rules: ValidationRules{Required: true}},
	}), "a slice mixing a no-op validator with an emitting one must report emission")
}

func TestNewCfgFns_AnyValidatorEmits(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})
	anyValidatorEmits := fns["anyValidatorEmits"].(func([]Validator) bool)

	require.False(t, anyValidatorEmits(nil))
	require.False(t, anyValidatorEmits([]Validator{
		{FieldType: ObjectType, Rules: ValidationRules{Required: true}},
	}))
	require.True(t, anyValidatorEmits([]Validator{
		{FieldType: StringType, Rules: ValidationRules{Required: true}},
	}))
}

func TestExtractValidators_RootCustomValidatorLast(t *testing.T) {
	md := &ConfigMetadata{
		Type:     "object",
		Required: []string{"http_client"},
		GoStruct: GoStructConfig{CustomValidator: &CustomValidatorConfig{Name: "validateConfig"}},
		Properties: map[string]*ConfigMetadata{
			"http_client": {
				Ref:       "/config/confighttp.client_config",
				IsPointer: true,
			},
		},
	}

	result := ExtractValidators("config", md)
	require.Len(t, result, 2)
	require.NotNil(t, result[1].Rules.Required)
	require.True(t, result[1].Rules.Required)
	require.Empty(t, result[1].CustomValidator)
	require.Equal(t, "config", result[0].FieldName)
	require.Equal(t, "validateConfig", result[0].CustomValidator)
}

func TestExtractValidators_NoCustomValidator(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"endpoint": {
				Type:     "string",
				GoStruct: GoStructConfig{}, // CustomValidator is nil
			},
		},
	}

	result := ExtractValidators("config", md)
	require.Empty(t, result)
}

func TestValidationRules_HasValueRule(t *testing.T) {
	tests := []struct {
		name     string
		rules    ValidationRules
		expected bool
	}{
		{
			name:     "empty validators map",
			rules:    ValidationRules{},
			expected: false,
		},
		{
			name:     "only required",
			rules:    ValidationRules{Required: true},
			expected: false,
		},
		{
			name:     "maxLength",
			rules:    ValidationRules{MaxLength: new(64)},
			expected: true,
		},
		{
			name:     "minLength",
			rules:    ValidationRules{MinLength: new(1)},
			expected: true,
		},
		{
			name:     "pattern",
			rules:    ValidationRules{Pattern: new(`^[a-z]+$`)},
			expected: true,
		},
		{
			name:     "required and pattern",
			rules:    ValidationRules{Required: true, Pattern: new(`^[a-z]+$`)},
			expected: true,
		},
		{
			name:     "nil validators map",
			rules:    ValidationRules{},
			expected: false,
		},
		{
			name:     "minimum",
			rules:    ValidationRules{Minimum: new(0.0)},
			expected: true,
		},
		{
			name:     "maximum",
			rules:    ValidationRules{Maximum: new(100.0)},
			expected: true,
		},
		{
			name:     "exclusiveMinimum",
			rules:    ValidationRules{ExclusiveMinimum: new(5.0)},
			expected: true,
		},
		{
			name:     "exclusiveMaximum",
			rules:    ValidationRules{ExclusiveMaximum: new(10.0)},
			expected: true,
		},
		{
			name:     "all numeric validators",
			rules:    ValidationRules{Minimum: new(0.0), Maximum: new(100.0), ExclusiveMinimum: new(5.0), ExclusiveMaximum: new(10.0)},
			expected: true,
		},
		{
			name:     "empty numeric validators",
			rules:    ValidationRules{},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.rules.HasValueRule())
		})
	}
}

func TestNewCfgFns_ExtractValidators(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})
	extractValidators := fns["extractValidators"].(func(string, *ConfigMetadata) []Validator)

	require.Nil(t, extractValidators("", nil))

	md := &ConfigMetadata{
		Type:     "object",
		Required: []string{"name"},
		Properties: map[string]*ConfigMetadata{
			"name": {Type: "string"},
		},
	}
	result := extractValidators("config", md)
	require.Len(t, result, 1)
	require.Equal(t, "name", result[0].FieldName)
	require.NotNil(t, result[0].Rules.Required)
	require.True(t, result[0].Rules.Required)
}

//go:fix inline
func Ptr[T any](v T) *T {
	return new(v)
}

func TestExternalDefaultCall(t *testing.T) {
	rootPkg := "go.opentelemetry.io/collector"
	compPkg := "go.opentelemetry.io/collector/scraper/scraperhelper"

	tests := []struct {
		name     string
		ref      string
		expected string
	}{
		{
			name:     "fully qualified external ref",
			ref:      "go.opentelemetry.io/collector/scraper/scraperhelper/internal/controller.controller_config",
			expected: "controller.NewDefaultControllerConfig()",
		},
		{
			name:     "relative local ref",
			ref:      "./internal/controller.controller_config",
			expected: "controller.NewDefaultControllerConfig()",
		},
		{
			name:     "absolute local ref",
			ref:      "/config/confighttp.client_config",
			expected: "confighttp.NewDefaultClientConfig()",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ExternalDefaultCall(tt.ref, GeneratorEnv{rootPackage: rootPkg, componentPackage: compPkg})
			require.NoError(t, err)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestNewCfgFns_ExternalDefaultCall(t *testing.T) {
	rootPkg := "go.opentelemetry.io/collector"
	compPkg := "go.opentelemetry.io/collector/scraper/scraperhelper"
	fns := NewCfgFns(GeneratorEnv{rootPackage: rootPkg, componentPackage: compPkg})
	externalDefaultCall := fns["externalDefaultCall"].(func(string) string)

	require.Equal(t, "controller.NewDefaultControllerConfig()", externalDefaultCall("./internal/controller.controller_config"))
	require.Panics(t, func() { externalDefaultCall("github.com/pkg.") })
}

func TestFormatDefaultValue_ScalarDefaults(t *testing.T) {
	tests := []struct {
		name         string
		schema       *ConfigMetadata
		propName     string
		defaultValue any
		expected     string
	}{
		{
			name:         "string",
			schema:       &ConfigMetadata{Type: "string"},
			propName:     "endpoint",
			defaultValue: defaultValue("http://localhost:8080"),
			expected:     `"http://localhost:8080"`,
		},
		{
			name:         "duration",
			schema:       &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
			propName:     "timeout",
			defaultValue: defaultValue("30s"),
			expected:     "30*time.Second",
		},
		{
			name:         "duration zero int",
			schema:       &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
			propName:     "timeout",
			defaultValue: defaultValue(0),
			expected:     "0",
		},
		{
			name:         "duration zero float",
			schema:       &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
			propName:     "timeout",
			defaultValue: defaultValue(float64(0)),
			expected:     "0",
		},
		{
			name:         "optional duration",
			schema:       &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}, IsOptional: true},
			propName:     "interval",
			defaultValue: defaultValue("10s"),
			expected:     "configoptional.Some[time.Duration](10*time.Second)",
		},
		{
			name:         "optional zero duration",
			schema:       &ConfigMetadata{Type: StringType, GoStruct: GoStructConfig{Type: "time.Duration"}, IsOptional: true},
			propName:     "interval",
			defaultValue: defaultValue("0s"),
			expected:     "configoptional.Some[time.Duration](0)",
		},
		{
			name:         "optional int",
			schema:       &ConfigMetadata{Type: IntType, IsOptional: true},
			propName:     "count",
			defaultValue: defaultValue(1),
			expected:     "configoptional.Some[int](1)",
		},
		{
			name:         "optional int64",
			schema:       &ConfigMetadata{Type: Int64Type, IsOptional: true},
			propName:     "max_bytes",
			defaultValue: defaultValue(1_000_000),
			expected:     "configoptional.Some[int64](1000000)",
		},
		{
			name: "optional uint16 in some mode",
			schema: &ConfigMetadata{
				Type:       Uint16Type,
				IsOptional: true,
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeSome},
			},
			propName:     "port",
			defaultValue: defaultValue(4317),
			expected:     "configoptional.Some[uint16](4317)",
		},
		{
			name:         "optional float32 with whole number default",
			schema:       &ConfigMetadata{Type: Float32Type, IsOptional: true},
			propName:     "ratio",
			defaultValue: defaultValue(1),
			expected:     "configoptional.Some[float32](1)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, FormatDefaultValue(tt.schema, tt.propName, tt.defaultValue, GeneratorEnv{rootPackage: "", componentPackage: ""}))
		})
	}
}

func TestFormatDefaultValue_CustomDefault(t *testing.T) {
	tests := []struct {
		name     string
		schema   *ConfigMetadata
		expected string
	}{
		{
			name:     "bare custom_default on an inline scalar property derives getDefault<PropName>",
			schema:   &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "int", CustomDefault: &CustomDefaultConfig{}}},
			expected: "getDefaultProtocol()",
		},
		{
			name:     "bare custom_default on an object schema derives NewDefault<TypeName>",
			schema:   &ConfigMetadata{Type: "object", GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{}}},
			expected: "NewDefaultProtocol()",
		},
		{
			name:     "custom_default with explicit name ignores the derivation rules",
			schema:   &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "int", CustomDefault: &CustomDefaultConfig{Name: "newProtocol"}}},
			expected: "newProtocol()",
		},
		{
			name: "custom_default takes precedence over a pointer wrapper",
			schema: &ConfigMetadata{
				Type:      "string",
				IsPointer: true,
				GoStruct:  GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "defaultProtocol"}},
			},
			expected: "&defaultProtocol()",
		},
		{
			name: "custom_default takes precedence over an optional wrapper",
			schema: &ConfigMetadata{
				Type:       "string",
				IsOptional: true,
				GoStruct:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "defaultProtocol"}},
			},
			expected: "configoptional.Some(defaultProtocol())",
		},
		{
			name: "optional numeric custom_default uses the return type",
			schema: &ConfigMetadata{
				Type:       Int64Type,
				IsOptional: true,
				GoStruct:   GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "defaultProtocol"}},
			},
			expected: "configoptional.Some(defaultProtocol())",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, FormatDefaultValue(tt.schema, "protocol", nil, GeneratorEnv{rootPackage: "", componentPackage: ""}))
		})
	}
}

func TestFormatDefaultValue_CustomDefaultResolvesRefTypeName(t *testing.T) {
	// Simulates two properties that each $ref the same shared definition, which carries
	// go_struct.custom_default (merged in by schema resolution). The derived function name must
	// come from the referenced type, not the local field name, so both call sites resolve to the
	// same hand-written function instead of needing one per field name.
	customDefault := &CustomDefaultConfig{}
	proto := &ConfigMetadata{Type: "string", Ref: "protocol", GoStruct: GoStructConfig{Type: "int", CustomDefault: customDefault}}
	sourceProtocol := &ConfigMetadata{Type: "string", Ref: "protocol", GoStruct: GoStructConfig{Type: "int", CustomDefault: customDefault}}

	require.Equal(t, "NewDefaultProtocol()", FormatDefaultValue(proto, "proto", nil, GeneratorEnv{rootPackage: "", componentPackage: ""}))
	require.Equal(t, "NewDefaultProtocol()", FormatDefaultValue(sourceProtocol, "source_protocol", nil, GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestFormatDefaultValue_CustomDefaultExternalRefIsQualified(t *testing.T) {
	// An unnamed custom_default on a property that $refs an external package's definition must
	// call the exported, package-qualified constructor, the same way the ordinary (non-custom)
	// default path already qualifies NewDefault<TypeName>() for external refs.
	md := &ConfigMetadata{
		Type:     "object",
		Ref:      "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{}},
	}

	require.Equal(t,
		"confighttp.NewDefaultClientConfig()",
		FormatDefaultValue(md, "client", nil, GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"}),
	)
}

func TestFormatDefaultValue_CustomDefaultExplicitNameIsQualifiedForExternalRef(t *testing.T) {
	// An explicit go_struct.custom_default.name must still get the target package prepended for
	// an external $ref - the explicit name is written unqualified, exactly like the derived one.
	md := &ConfigMetadata{
		Type:     "object",
		Ref:      "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "NewCustomClientConfig"}},
	}

	require.Equal(t,
		"confighttp.NewCustomClientConfig()",
		FormatDefaultValue(md, "client", nil, GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"}),
	)
}

func TestFormatDefaultValue_CustomDefaultExplicitlyQualifiedNameIsNotDoubleQualified(t *testing.T) {
	// If the author already wrote a fully qualified name themselves, don't prepend the resolved
	// $ref qualifier on top of it.
	md := &ConfigMetadata{
		Type:     "object",
		Ref:      "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{Name: "otherpkg.NewCustomClientConfig"}},
	}

	require.Equal(t,
		"otherpkg.NewCustomClientConfig()",
		FormatDefaultValue(md, "client", nil, GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"}),
	)
}

func TestRenderDurationExpr_InvalidInputs(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{
			name:  "invalid duration string",
			value: "not-a-duration",
		},
		{
			name:  "unsupported type",
			value: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, ok := renderDurationExpr(tt.value)
			require.False(t, ok)
			require.Empty(t, expr)
		})
	}
}

func TestFormatDefaultValue_MapDefault(t *testing.T) {
	md := &ConfigMetadata{
		Type:   "map",
		Values: &ConfigMetadata{Type: "string"},
	}

	val := FormatDefaultValue(md, "labels", defaultValue(map[string]any{"env": "prod"}), GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Equal(t, `map[string]string{"env": "prod"}`, val)
}

func TestFormatDefaultValue_OptionalObjectDefault(t *testing.T) {
	md := &ConfigMetadata{
		Type:       "object",
		IsOptional: true,
		Properties: map[string]*ConfigMetadata{
			"endpoint": {Type: "string", Default: defaultValue("localhost")},
		},
	}

	val := FormatDefaultValue(md, "client", defaultValue(map[string]any{"endpoint": "localhost"}), GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Equal(t, "configoptional.Some(NewDefaultClient())", val)
}

func TestFormatDefaultValue_OptionalObjectDefaultMode(t *testing.T) {
	md := &ConfigMetadata{
		Type:       "object",
		IsOptional: true,
		Properties: map[string]*ConfigMetadata{
			"endpoint": {Type: "string", Default: defaultValue("localhost")},
		},
		GoStruct: GoStructConfig{OptionalMode: OptionalModeDefault},
	}

	val := FormatDefaultValue(md, "client", defaultValue(map[string]any{"endpoint": "localhost"}),
		GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Equal(t, "configoptional.Default(NewDefaultClient())", val)
}

func TestFormatDefaultValue_OptionalObjectDefaultModeWithoutSchemaDefault(t *testing.T) {
	md := &ConfigMetadata{
		Type:       "object",
		IsOptional: true,
		Properties: map[string]*ConfigMetadata{"endpoint": {Type: "string"}},
		GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
	}

	val := FormatDefaultValue(md, "client", nil, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Equal(t, "configoptional.Default(Client{})", val)
}

func TestFormatDefaultValue_PointerSliceOfObjects(t *testing.T) {
	md := &ConfigMetadata{
		Type:      "slice",
		IsPointer: true,
		Values: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"url": {Type: "string", Default: defaultValue("http://example.com")},
			},
		},
	}

	val := FormatDefaultValue(md, "targets", defaultValue([]any{map[string]any{}}), GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Equal(t, "&[]TargetsItem{NewDefaultTargetsItem()}", val)
}

func TestFormatDefaultValue_NilDefault(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected string
	}{
		{
			name:     "plain",
			metadata: &ConfigMetadata{Type: "string"},
			expected: "",
		},
		{
			name:     "pointer",
			metadata: &ConfigMetadata{Type: "string", IsPointer: true},
			expected: "nil",
		},
		{
			name:     "optional",
			metadata: &ConfigMetadata{Type: "string", IsOptional: true},
			expected: "configoptional.None[string]()",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			val := FormatDefaultValue(tt.metadata, "endpoint", defaultValue(nil), GeneratorEnv{rootPackage: "", componentPackage: ""})
			require.Equal(t, tt.expected, val)
		})
	}
}

func TestFormatBaseValue(t *testing.T) {
	md := &ConfigMetadata{
		Type:       "string",
		IsPointer:  true,
		IsOptional: true,
	}

	require.Equal(t, `"localhost"`, FormatBaseValue(md, "endpoint", defaultValue("localhost"), GeneratorEnv{rootPackage: "", componentPackage: ""}))
	require.Empty(t, FormatBaseValue(&ConfigMetadata{Type: "string", GoStruct: GoStructConfig{IgnoreDefault: true}}, "endpoint", defaultValue("localhost"), GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestFormatDefaultValue_UnsetDefault(t *testing.T) {
	require.Empty(t, FormatDefaultValue(&ConfigMetadata{Type: "integer"}, "port", nil, GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestFormatDefaultValue_Panics(t *testing.T) {
	tests := []struct {
		name         string
		metadata     *ConfigMetadata
		defaultValue any
	}{
		{
			name: "invalid optional primitive type with a default",
			metadata: &ConfigMetadata{
				Type:       Int64Type,
				IsOptional: true,
				GoStruct:   GoStructConfig{Type: "github.com/pkg."},
			},
			defaultValue: defaultValue(1),
		},
		{
			name: "invalid optional primitive type without a default",
			metadata: &ConfigMetadata{
				Type:       Int64Type,
				IsOptional: true,
				GoStruct:   GoStructConfig{Type: "github.com/pkg."},
			},
		},
		{
			name: "invalid reference",
			metadata: &ConfigMetadata{
				Ref:     "github.com/pkg.",
				Default: defaultValue(map[string]any{}),
			},
			defaultValue: defaultValue(map[string]any{}),
		},
		{
			name: "invalid slice default value",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{Type: "string"},
			},
			defaultValue: defaultValue("localhost"),
		},
		{
			name: "invalid slice value type go_struct.type",
			metadata: &ConfigMetadata{
				Type:   "slice",
				Values: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
			},
			defaultValue: defaultValue([]any{"localhost"}),
		},
		{
			name: "invalid map default value",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "string"},
			},
			defaultValue: defaultValue("localhost"),
		},
		{
			name: "invalid map value type go_struct.type",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{GoStruct: GoStructConfig{Type: "github.com/pkg."}},
			},
			defaultValue: defaultValue(map[string]any{"endpoint": "localhost"}),
		},
		{
			name:         "invalid duration default value",
			metadata:     &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
			defaultValue: defaultValue("invalid-duration"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Panics(t, func() {
				FormatDefaultValue(tt.metadata, "endpoint", tt.defaultValue, GeneratorEnv{rootPackage: "", componentPackage: ""})
			})
		})
	}
}

func TestWrapDefaultValue(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected string
	}{
		{
			name:     "plain value",
			metadata: &ConfigMetadata{},
			expected: "defaultValue",
		},
		{
			name:     "pointer",
			metadata: &ConfigMetadata{IsPointer: true},
			expected: "&defaultValue",
		},
		{
			name:     "optional",
			metadata: &ConfigMetadata{IsOptional: true},
			expected: "configoptional.Some(defaultValue)",
		},
		{
			name:     "pointer optional",
			metadata: &ConfigMetadata{IsPointer: true, IsOptional: true},
			expected: "&defaultValue",
		},
		{
			name: "optional object",
			metadata: &ConfigMetadata{
				Type:       "object",
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string"},
				},
			},
			expected: "configoptional.Some(defaultValue)",
		},
		{
			name: "optional object default mode",
			metadata: &ConfigMetadata{
				Type:       "object",
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{"name": {Type: "string"}},
				GoStruct:   GoStructConfig{OptionalMode: OptionalModeDefault},
			},
			expected: "configoptional.Default(defaultValue)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, WrapDefaultValue(tt.metadata, "defaultValue"))
		})
	}
}

func TestFormatDefaultValue_ResolvedReferenceWithDefaults(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Ref:  "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
		Properties: map[string]*ConfigMetadata{
			"timeout": {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}, Default: defaultValue("30s")},
		},
	}

	env := GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"}
	require.Equal(t,
		"confighttp.NewDefaultClientConfig()",
		FormatDefaultValue(md, "client", defaultValue(map[string]any{"timeout": "30s"}), env),
	)
}

func TestFormatDefaultValue_ResolvedPrimitiveReferenceWithDefault(t *testing.T) {
	md := &ConfigMetadata{
		Type:    "int",
		Ref:     "port_number",
		Default: defaultValue(8080),
	}

	require.Equal(t, "8080", FormatDefaultValue(md, "port", defaultValue(8080), GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestFormatDefaultValue_ResolvedReferenceWithoutDefaults(t *testing.T) {
	// An external ref with no property defaults must not generate a NewDefault... call.
	md := &ConfigMetadata{
		Type: "object",
		Ref:  "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
	}

	env := GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"}
	require.Empty(t,
		FormatDefaultValue(md, "client", defaultValue(map[string]any{}), env),
	)
}

func TestHasDefaultValue(t *testing.T) {
	require.False(t, hasDefaultValue(&ConfigMetadata{Type: "object"}))
	require.True(t, hasDefaultValue(&ConfigMetadata{Type: "string", Default: defaultValue("value")}))
	require.True(t, hasDefaultValue(&ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"timeout": {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}, Default: defaultValue("30s")},
		},
	}))
	require.True(t, hasDefaultValue(&ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"base": {Type: "object", Default: defaultValue(map[string]any{"enabled": true})},
		},
	}))
	require.False(t, hasDefaultValue(&ConfigMetadata{
		Type:     "string",
		Default:  defaultValue("value"),
		GoStruct: GoStructConfig{IgnoreDefault: true},
	}))
	require.False(t, hasDefaultValue(&ConfigMetadata{
		Type:     "object",
		GoStruct: GoStructConfig{IgnoreDefault: true},
		Properties: map[string]*ConfigMetadata{
			"timeout": {Type: "string", Default: defaultValue("30s")},
		},
	}))
	require.False(t, hasDefaultValue(&ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"ignored": {
				Type:     "object",
				GoStruct: GoStructConfig{IgnoreDefault: true},
				Properties: map[string]*ConfigMetadata{
					"timeout": {Type: "string", Default: defaultValue("30s")},
				},
			},
		},
	}))
	// External ref without any property defaults must not be treated as having defaults.
	require.False(t, hasDefaultValue(&ConfigMetadata{
		Type: "object",
		Ref:  "go.opentelemetry.io/collector/config/confighttp.ClientConfig",
	}))
	// go_struct.custom_default alone (no literal "default") still counts as having a default.
	require.True(t, hasDefaultValue(&ConfigMetadata{
		Type:     "string",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{}},
	}))
	require.False(t, hasDefaultValue(&ConfigMetadata{
		Type:     "string",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{}, IgnoreDefault: true},
	}))
}

func TestHasNonZeroDefault(t *testing.T) {
	require.False(t, hasNonZeroDefault(&ConfigMetadata{Type: "object"}))
	require.True(t, hasNonZeroDefault(&ConfigMetadata{Type: "string", Default: defaultValue("value")}))
	// A default of the Go zero value should not count as a non-zero default.
	require.False(t, hasNonZeroDefault(&ConfigMetadata{Type: "object", Default: defaultValue(map[string]any{})}))
	require.True(t, hasNonZeroDefault(&ConfigMetadata{Type: "object", Default: defaultValue(map[string]any{"enabled": true})}))
	// GoStruct.IgnoreDefault means the default is not surfaced, but nested properties are still checked.
	require.False(t, hasNonZeroDefault(&ConfigMetadata{
		Type:     "string",
		Default:  defaultValue("value"),
		GoStruct: GoStructConfig{IgnoreDefault: true},
	}))
	require.True(t, hasNonZeroDefault(&ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"timeout": {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}, Default: defaultValue("30s")},
		},
	}))
	require.False(t, hasNonZeroDefault(&ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"base": {Type: "object", Default: defaultValue(map[string]any{})},
		},
	}))
	require.False(t, hasNonZeroDefault(&ConfigMetadata{
		Type:       "object",
		IsOptional: true,
		Properties: map[string]*ConfigMetadata{
			"base": {Type: "object", Default: defaultValue(map[string]any{})},
		},
	}))
	require.False(t, hasNonZeroDefault(&ConfigMetadata{
		Type:      "object",
		IsPointer: true,
		Properties: map[string]*ConfigMetadata{
			"base": {Type: "object", Default: defaultValue(map[string]any{})},
		},
	}))
	// go_struct.custom_default is always treated as a non-zero default, since the actual
	// runtime value cannot be inspected statically.
	require.True(t, hasNonZeroDefault(&ConfigMetadata{
		Type:     "string",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{}},
	}))
	require.False(t, hasNonZeroDefault(&ConfigMetadata{
		Type:     "string",
		GoStruct: GoStructConfig{CustomDefault: &CustomDefaultConfig{}, IgnoreDefault: true},
	}))
}

func TestIsRequired(t *testing.T) {
	md := &ConfigMetadata{Required: []string{"endpoint", "timeout"}}

	require.True(t, isRequired(md, "endpoint"))
	require.True(t, isRequired(md, "timeout"))
	require.False(t, isRequired(md, "optional_field"))
	require.False(t, isRequired(&ConfigMetadata{}, "endpoint"))
}

func TestNewCfgFns_ShouldOmitEmpty(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})
	shouldOmitEmpty := fns["shouldOmitEmpty"].(func(*ConfigMetadata, string, *ConfigMetadata) bool)

	md := &ConfigMetadata{Required: []string{"endpoint"}}

	// Required fields never get omitempty, even with a non-zero default.
	require.False(t, shouldOmitEmpty(md, "endpoint", &ConfigMetadata{Type: "string", Default: defaultValue("localhost")}))
	// Optional fields with a non-zero default don't need omitempty either.
	require.False(t, shouldOmitEmpty(md, "timeout", &ConfigMetadata{Type: "string", Default: defaultValue("30s")}))
	// Optional fields without a non-zero default get omitempty.
	require.True(t, shouldOmitEmpty(md, "timeout", &ConfigMetadata{Type: "string"}))
}

func TestMapCustomDefaults_NestedObjectOverrides(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"host": {Type: "string"},
			"port": {Type: "integer"},
		},
	}

	exprs := MapCustomDefaults(md, defaultValue(map[string]any{
		"host": "localhost",
		"port": float64(9090),
	}), GeneratorEnv{rootPackage: "", componentPackage: ""})

	require.ElementsMatch(t, []string{
		`.Host = "localhost"`,
		`.Port = 9090`,
	}, exprs)
}

func TestMapCustomDefaults_StableOrderAcrossRuns(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"zulu":  {Type: "string"},
			"alpha": {Type: "string"},
			"mike":  {Type: "string"},
			"bravo": {Type: "string"},
		},
	}
	input := defaultValue(map[string]any{
		"zulu":  "z",
		"alpha": "a",
		"mike":  "m",
		"bravo": "b",
	})

	want := []string{`.Alpha = "a"`, `.Bravo = "b"`, `.Mike = "m"`, `.Zulu = "z"`}
	for range 20 {
		require.Equal(t, want, MapCustomDefaults(md, input, GeneratorEnv{rootPackage: "", componentPackage: ""}))
	}
}

func TestMapCustomDefaults_NestedStructFieldOverride(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"server_config": {
				Type: "object",
				Ref:  "go.opentelemetry.io/collector/config/confighttp.server_config",
				Properties: map[string]*ConfigMetadata{
					"read_header_timeout": {
						Type:     "string",
						Default:  "1m",
						GoStruct: GoStructConfig{Type: "time.Duration"},
					},
					"write_timeout": {
						Type:     "string",
						Default:  "30s",
						GoStruct: GoStructConfig{Type: "time.Duration"},
					},
				},
			},
		},
	}

	exprs := MapCustomDefaults(md, defaultValue(map[string]any{
		"server_config": map[string]any{"read_header_timeout": "0s"},
	}), GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: ""})

	require.Equal(t, []string{
		".ServerConfig.ReadHeaderTimeout = 0",
	}, exprs)
}

func TestMapCustomDefaults_ExplicitNullOverride(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"tls": {
				Type:       "object",
				Ref:        "go.opentelemetry.io/collector/config/configtls.server_config",
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{
					"min_version": {Type: "string", Default: "1.2"},
				},
			},
		},
	}

	exprs := MapCustomDefaults(md, defaultValue(map[string]any{"tls": nil}), GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: ""})

	require.Equal(t, []string{".TLS = configoptional.None[configtls.ServerConfig]()"}, exprs)
}

func TestMapCustomDefaults_ExplicitNullOverride_RequiredFieldPanics(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"host": {Type: "string"},
		},
	}

	require.Panics(t, func() {
		MapCustomDefaults(md, defaultValue(map[string]any{"host": nil}), GeneratorEnv{rootPackage: "", componentPackage: ""})
	})
}

func TestMapCustomDefaults_SliceOfObjectsOverrides(t *testing.T) {
	md := &ConfigMetadata{
		Type: "slice",
		Values: &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"url": {Type: "string"},
			},
		},
	}

	exprs := MapCustomDefaults(md, defaultValue([]any{
		map[string]any{"url": "http://example.com"},
	}), GeneratorEnv{rootPackage: "", componentPackage: ""})

	require.Equal(t, []string{`[0].URL = "http://example.com"`}, exprs)
}

func TestMapCustomDefaults_Panics(t *testing.T) {
	tests := []struct {
		name         string
		metadata     *ConfigMetadata
		defaultValue any
	}{
		{
			name: "missing property",
			metadata: &ConfigMetadata{
				Type:       "object",
				Properties: map[string]*ConfigMetadata{},
			},
			defaultValue: defaultValue(map[string]any{"missing": "value"}),
		},
		{
			name: "map of structs",
			metadata: &ConfigMetadata{
				Type:   "map",
				Values: &ConfigMetadata{Type: "object"},
			},
			defaultValue: defaultValue(map[string]any{"entry": map[string]any{}}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Panics(t, func() {
				MapCustomDefaults(tt.metadata, tt.defaultValue, GeneratorEnv{rootPackage: "", componentPackage: ""})
			})
		})
	}
}

func TestMapCustomDefaults_EmptyInput(t *testing.T) {
	require.Empty(t, MapCustomDefaults(&ConfigMetadata{Type: "string"}, nil, GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestMapCustomDefaults_ScalarSlice(t *testing.T) {
	md := &ConfigMetadata{
		Type:   "slice",
		Values: &ConfigMetadata{Type: "string"},
	}

	require.Empty(t, MapCustomDefaults(md, defaultValue([]any{"value"}), GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestMapCustomDefaults_IgnoreDefault(t *testing.T) {
	md := &ConfigMetadata{
		Type:     "object",
		GoStruct: GoStructConfig{IgnoreDefault: true},
		Properties: map[string]*ConfigMetadata{
			"host": {Type: "string"},
		},
	}

	require.Empty(t, MapCustomDefaults(md, defaultValue(map[string]any{"host": "localhost"}), GeneratorEnv{rootPackage: "", componentPackage: ""}))
}

func TestIsExternalRef(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/cmd/mdatagen/internal/samplescraper"})
	isExternalRef := fns["isExternalRef"].(func(string) bool)

	tests := []struct {
		name     string
		ref      string
		expected bool
	}{
		{
			name:     "empty ref",
			ref:      "",
			expected: false,
		},
		{
			name:     "internal def name",
			ref:      "plain_config",
			expected: false,
		},
		{
			name:     "external ref with namespace",
			ref:      "go.opentelemetry.io/collector/scraper/scraperhelper.controller_config",
			expected: true,
		},
		{
			name:     "local absolute ref",
			ref:      "/scraper/scraperhelper.controller_config",
			expected: true,
		},
		{
			name:     "local relative ref",
			ref:      "./internal/metadata.metrics_builder_config",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, isExternalRef(tt.ref))
		})
	}
}

func TestMapCustomDefaults_ExternalRefWithProperties(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Ref:  "go.opentelemetry.io/collector/scraper/scraperhelper.controller_config",
		Properties: map[string]*ConfigMetadata{
			"timeout": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "time.Duration"},
			},
		},
	}

	exprs := MapCustomDefaults(md, map[string]any{"timeout": "30s"}, GeneratorEnv{rootPackage: "", componentPackage: ""})
	require.Len(t, exprs, 1)
	require.Equal(t, ".Timeout = 30*time.Second", exprs[0])
}

func TestNewCfgFns_DefaultHelpers(t *testing.T) {
	fns := NewCfgFns(GeneratorEnv{rootPackage: "", componentPackage: ""})

	formatDefaultValue := fns["formatDefaultValue"].(func(*ConfigMetadata, string, any) string)
	formatBaseValue := fns["formatBaseValue"].(func(*ConfigMetadata, string, any) string)
	mapCustomDefaults := fns["mapCustomDefaults"].(func(*ConfigMetadata, any) []string)
	hasDefaultValue := fns["hasDefaultValue"].(func(*ConfigMetadata) bool)

	require.Equal(t, `"localhost"`, formatDefaultValue(&ConfigMetadata{Type: "string"}, "endpoint", defaultValue("localhost")))
	require.Equal(t, `"localhost"`, formatBaseValue(
		&ConfigMetadata{Type: "string", IsPointer: true, IsOptional: true},
		"endpoint",
		defaultValue("localhost"),
	))
	require.Equal(t, []string{`[0].URL = "http://example.com"`}, mapCustomDefaults(
		&ConfigMetadata{
			Type: "slice",
			Values: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"url": {Type: "string"},
				},
			},
		},
		defaultValue([]any{map[string]any{"url": "http://example.com"}}),
	))
	require.True(t, hasDefaultValue(&ConfigMetadata{Type: "string", Default: defaultValue("localhost")}))
	require.False(t, hasDefaultValue(&ConfigMetadata{Type: "string"}))
}

// TestExtractDefs_DefsNotOverwrittenByRefSite verifies that when a type is registered both
// via md.Defs (the authoritative definition) and again as a property's Ref (the ref-site
// node carrying a property-level GoStruct), ExtractDefsFromConfig keeps the Defs entry and does not
// overwrite it with the ref-site node.
func TestExtractDefs_DefsNotOverwrittenByRefSite(t *testing.T) {
	authoritativeDef := &ConfigMetadata{
		Type: "object",
		GoStruct: GoStructConfig{
			CustomValidator: &CustomValidatorConfig{Name: "validateBatchConfig"},
		},
		Properties: map[string]*ConfigMetadata{
			"size": {Type: "integer"},
		},
	}
	// Simulates what the resolver produces for a property that $refs batch_config:
	// the ref-site node copies the property's go_struct (validateBatchProp) over the
	// resolved type's go_struct (validateBatchConfig).
	refSiteNode := &ConfigMetadata{
		Type: "object",
		Ref:  "batch_config",
		GoStruct: GoStructConfig{
			CustomValidator: &CustomValidatorConfig{Name: "validateBatchProp"},
		},
		Properties: map[string]*ConfigMetadata{
			"size": {Type: "integer"},
		},
	}
	md := &ConfigMetadata{
		Properties: map[string]*ConfigMetadata{
			"batch_config": authoritativeDef,
			"batch":        refSiteNode,
		},
	}

	result := ExtractDefsFromConfig(md)
	require.Contains(t, result, "batch_config")
	require.Same(t, authoritativeDef, result["batch_config"], "Defs entry must not be overwritten by the ref-site node")
}

// TestExtractValidators_DefsValidatorNotOverwrittenByRefSite verifies that ExtractValidators on
// a def collected via md.Defs uses the type-level custom validator (validateBatchConfig), not
// the property-level one (validateBatchProp) that the resolver copies onto the ref-site node.
func TestExtractValidators_DefsValidatorNotOverwrittenByRefSite(t *testing.T) {
	authoritativeDef := &ConfigMetadata{
		Type: "object",
		GoStruct: GoStructConfig{
			CustomValidator: &CustomValidatorConfig{Name: "validateBatchConfig"},
		},
		Properties: map[string]*ConfigMetadata{
			"size": {Type: "integer"},
		},
	}
	refSiteNode := &ConfigMetadata{
		Type: "object",
		Ref:  "batch_config",
		GoStruct: GoStructConfig{
			CustomValidator: &CustomValidatorConfig{Name: "validateBatchProp"},
		},
		IsOptional: true,
		Properties: map[string]*ConfigMetadata{
			"size": {Type: "integer"},
		},
	}
	md := &ConfigMetadata{
		Properties: map[string]*ConfigMetadata{
			"batch_config": authoritativeDef,
			"batch":        refSiteNode,
		},
	}

	defs := ExtractDefsFromConfig(md)
	require.Contains(t, defs, "batch_config")

	validators := ExtractValidators("batch_config", defs["batch_config"])
	require.Len(t, validators, 1)
	require.Equal(t, "batch_config", validators[0].FieldName)
	require.Equal(t, "validateBatchConfig", validators[0].CustomValidator,
		"struct-level validator must come from the type definition, not the ref-site property")
}

func TestExtractValidators_EnumValidators(t *testing.T) {
	tests := []struct {
		name     string
		metadata *ConfigMetadata
		expected []Validator
	}{
		{
			name: "enum on string field",
			metadata: &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"name": {Type: "string", Enum: []any{"foo", "bar", "baz"}},
				},
			},
			expected: []Validator{
				{
					FieldName: "name",
					FieldType: "string",
					Rules:     ValidationRules{Enum: []any{"foo", "bar", "baz"}},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractValidators("config", tt.metadata)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestExtractValidators_SliceItemEnum(t *testing.T) {
	tests := []struct {
		name     string
		items    *ConfigMetadata
		goType   string
		expected []Validator
	}{
		{
			name:  "string items with enum",
			items: &ConfigMetadata{Type: "string", Enum: []any{"platform", "function"}},
			expected: []Validator{
				{
					FieldName: "types",
					FieldType: "slice",
					Rules: ValidationRules{
						ItemEnum: []any{"platform", "function"},
						ItemType: "string",
					},
				},
			},
		},
		{
			name:     "items without enum",
			items:    &ConfigMetadata{Type: "string"},
			expected: []Validator{},
		},
		{
			name:     "items with different custom type",
			items:    &ConfigMetadata{Type: "string", GoStruct: GoStructConfig{Type: "int"}, Enum: []any{"a"}},
			expected: []Validator{},
		},
		{
			name:     "slice with custom type",
			items:    &ConfigMetadata{Type: "string", Enum: []any{"a"}},
			goType:   "mySlice",
			expected: []Validator{},
		},
		{
			name:     "items with ref",
			items:    &ConfigMetadata{Ref: "item_type", Enum: []any{"a"}},
			expected: []Validator{},
		},
		{
			name:     "pointer items",
			items:    &ConfigMetadata{Type: "string", IsPointer: true, Enum: []any{"a"}},
			expected: []Validator{},
		},
		{
			name:     "optional items",
			items:    &ConfigMetadata{Type: "string", IsOptional: true, Enum: []any{"a"}},
			expected: []Validator{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &ConfigMetadata{
				Type: "object",
				Properties: map[string]*ConfigMetadata{
					"types": {Type: "slice", Values: tt.items, GoStruct: GoStructConfig{Type: tt.goType}},
				},
			}
			require.Equal(t, tt.expected, ExtractValidators("config", md))
		})
	}
}

func TestExtractImports_SliceItemEnumAddsSlicesAndErrors(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"types": {Type: "slice", Values: &ConfigMetadata{Type: "string", Enum: []any{"a", "b"}}},
		},
	}
	imports, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "example.com/root", componentPackage: "example.com/component"})
	require.NoError(t, err)
	require.Contains(t, imports, "slices")
	require.Contains(t, imports, "errors")
}

func TestInvalidTestSlice(t *testing.T) {
	tests := []struct {
		name     string
		enum     []any
		itemType SchemaType
		expected string
	}{
		{name: "string", enum: []any{"a", "b"}, itemType: StringType, expected: `[]string{"__invalid__"}`},
		{name: "string enum contains sentinel", enum: []any{"__invalid__"}, itemType: StringType, expected: `[]string{"__invalid___"}`},
		{name: "int", enum: []any{-1, 2}, itemType: IntType, expected: `[]int{3}`},
		{name: "int at max", enum: []any{126, 127}, itemType: Int8Type, expected: `[]int8{125}`},
		{name: "uint", enum: []any{1, 2}, itemType: Uint8Type, expected: `[]uint8{3}`},
		{name: "uint8 all but one", enum: allUint8Except(7), itemType: Uint8Type, expected: `[]uint8{7}`},
		{name: "float", enum: []any{0.5, 1.5}, itemType: Float64Type, expected: `[]float64{2.5}`},
		{name: "bool missing false", enum: []any{true}, itemType: BoolType, expected: `[]bool{false}`},
		{name: "bool missing true", enum: []any{false}, itemType: BoolType, expected: `[]bool{true}`},
		{name: "bool full", enum: []any{true, false}, itemType: BoolType, expected: ""},
		{name: "uint8 full", enum: allUint8Except(-1), itemType: Uint8Type, expected: ""},
		{name: "int without numeric values", enum: []any{"a"}, itemType: Int16Type, expected: `[]int16{-32768}`},
		{name: "int64 and uint64 values", enum: []any{int64(1), uint64(2)}, itemType: Int64Type, expected: `[]int64{3}`},
		{name: "any", enum: []any{"a"}, itemType: AnyType, expected: `[]any{"__invalid__"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, invalidTestSlice(tt.enum, tt.itemType))
		})
	}
}

func allUint8Except(skip int) []any {
	values := make([]any, 0, 255)
	for v := 0; v <= 255; v++ {
		if v != skip {
			values = append(values, v)
		}
	}
	return values
}

func TestConfigTestImports(t *testing.T) {
	sliceWithItemEnum := func(optional bool, enum ...any) *ConfigMetadata {
		return &ConfigMetadata{
			Type: "object",
			Properties: map[string]*ConfigMetadata{
				"types": {Type: "slice", IsOptional: optional, Values: &ConfigMetadata{Type: "bool", Enum: enum}},
			},
		}
	}
	require.Equal(t,
		[]string{"go.opentelemetry.io/collector/config/configoptional"},
		ConfigTestImports(&ConfigsMetadata{Config: sliceWithItemEnum(true, true)}))
	require.Empty(t, ConfigTestImports(&ConfigsMetadata{Config: sliceWithItemEnum(false, true)}))
	require.Empty(t, ConfigTestImports(&ConfigsMetadata{Config: sliceWithItemEnum(true, true, false)}),
		"no test is generated when every value is in the enum")

	nested := &ConfigMetadata{
		Type:       "object",
		Properties: map[string]*ConfigMetadata{"nested": sliceWithItemEnum(true, true)},
	}
	require.Equal(t,
		[]string{"go.opentelemetry.io/collector/config/configoptional"},
		ConfigTestImports(&ConfigsMetadata{Config: nested}),
		"optional slices in nested types need the import too")
}

func TestExtractValidators_EnumWithDifferentCustomTypeIsOmitted(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"protocol": {
				Type:     "string",
				GoStruct: GoStructConfig{Type: "int"},
				Enum:     []any{"http", "tcp"},
			},
		},
	}

	validators := ExtractValidators("config", md)
	require.Empty(t, validators)
}

func TestExtractImports_EnumAddsSlices(t *testing.T) {
	md := &ConfigMetadata{
		Type: "object",
		Properties: map[string]*ConfigMetadata{
			"level": {Type: "string", Enum: []any{"a", "b"}},
		},
	}
	imports, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "example.com/root", componentPackage: "example.com/component"})
	require.NoError(t, err)
	require.Contains(t, imports, "slices")
}

func TestExtractImports_EnumWithMatchingCustomTypeAddsSlices(t *testing.T) {
	md := &ConfigMetadata{
		Type:     "string",
		GoStruct: GoStructConfig{Type: "string"},
		Enum:     []any{"a", "b"},
	}
	imports, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "example.com/root", componentPackage: "example.com/component"})
	require.NoError(t, err)
	require.Contains(t, imports, "slices")
}

func TestExtractImports_EnumWithDifferentCustomTypeOmitsSlices(t *testing.T) {
	md := &ConfigMetadata{
		Type:     "string",
		GoStruct: GoStructConfig{Type: "int"},
		Enum:     []any{"a", "b"},
	}
	imports, err := ExtractImportsFromConfig(md, GeneratorEnv{rootPackage: "example.com/root", componentPackage: "example.com/component"})
	require.NoError(t, err)
	require.NotContains(t, imports, "slices")
}

func TestFormatEnumSlice(t *testing.T) {
	tests := []struct {
		name      string
		values    []any
		fieldType SchemaType
		expected  string
	}{
		{
			name:      "string values",
			values:    []any{"a", "b", "c"},
			fieldType: StringType,
			expected:  `[]string{"a", "b", "c"}`,
		},
		{
			name:      "integer values",
			values:    []any{1, 2, 3},
			fieldType: IntType,
			expected:  "[]int{1, 2, 3}",
		},
		{
			name:      "number values",
			values:    []any{1.5, 2.5},
			fieldType: Float64Type,
			expected:  "[]float64{1.5, 2.5}",
		},
		{
			name:      "boolean values",
			values:    []any{true, false},
			fieldType: BoolType,
			expected:  "[]bool{true, false}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, formatEnumSlice(tt.values, tt.fieldType))
		})
	}
}

func TestFormatEnumValues(t *testing.T) {
	require.Equal(t, "[a, b, c]", formatEnumValues([]any{"a", "b", "c"}))
	require.Equal(t, "[1, 2]", formatEnumValues([]any{1, 2}))
}

func TestInvalidTestValue(t *testing.T) {
	require.Equal(t, `"__invalid__"`, invalidTestValue(StringType))
	require.Equal(t, "-1", invalidTestValue(IntType))
	require.Equal(t, "-1.0", invalidTestValue(Float64Type))
	require.Equal(t, `"__invalid__"`, invalidTestValue(ObjectType))
}

// clientConfigLikeSchema mimics a resolved reference to an external client
// config. Its properties come from the external schema, so references between
// them (keepalive_client_config) are internal to that package.
func clientConfigLikeSchema(def map[string]any) *ConfigMetadata {
	return &ConfigMetadata{
		Type:    "object",
		Ref:     "/config/configgrpc.client_config",
		Default: def,
		Properties: map[string]*ConfigMetadata{
			"compression": {
				Type: "string",
				Ref:  "/config/configcompression.type",
			},
			"keepalive": {
				Type:       "object",
				Ref:        "keepalive_client_config",
				IsOptional: true,
				Properties: map[string]*ConfigMetadata{
					"time": {Type: "string", GoStruct: GoStructConfig{Type: "time.Duration"}},
				},
			},
		},
	}
}

func TestExtractImports_NestedDefaultOverrideOfExternalSchema(t *testing.T) {
	env := GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/exporter/foo"}
	md := clientConfigLikeSchema(map[string]any{"compression": "gzip", "keepalive": nil})

	result, err := ExtractImportsFromConfig(md, env)
	require.NoError(t, err)
	// time must not be imported: the keepalive properties are not rendered.
	require.ElementsMatch(t, []string{
		"go.opentelemetry.io/collector/config/configgrpc",
		"go.opentelemetry.io/collector/config/configcompression",
		"go.opentelemetry.io/collector/config/configoptional",
	}, result)
}

func TestMapCustomDefaults_TypedStringFromOtherPackage(t *testing.T) {
	env := GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/exporter/foo"}
	md := clientConfigLikeSchema(map[string]any{"compression": "gzip"})

	exprs := MapCustomDefaults(md, md.Default, env)
	require.Equal(t, []string{`.Compression = configcompression.Type("gzip")`}, exprs)
}

func TestMapCustomDefaults_NoneOfTypeFromExternalSchema(t *testing.T) {
	env := GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/exporter/foo"}
	md := clientConfigLikeSchema(map[string]any{"keepalive": nil})

	exprs := MapCustomDefaults(md, md.Default, env)
	require.Equal(t, []string{".Keepalive = configoptional.None[configgrpc.KeepaliveClientConfig]()"}, exprs)
}

func TestExtractImports_NestedStructOverrideDoesNotImportStructPackage(t *testing.T) {
	env := GeneratorEnv{rootPackage: "go.opentelemetry.io/collector", componentPackage: "go.opentelemetry.io/collector/exporter/foo"}
	md := clientConfigLikeSchema(map[string]any{"tls": map[string]any{"insecure": true}})
	md.Properties["tls"] = &ConfigMetadata{
		Type: "object",
		Ref:  "/config/configtls.client_config",
		Properties: map[string]*ConfigMetadata{
			"insecure": {Type: "boolean"},
		},
	}

	exprs := MapCustomDefaults(md, md.Default, env)
	require.Equal(t, []string{".TLS.Insecure = true"}, exprs)

	result, err := ExtractImportsFromConfig(md, env)
	require.NoError(t, err)
	// configtls must not be imported: the override never names configtls.ClientConfig.
	require.NotContains(t, result, "go.opentelemetry.io/collector/config/configtls")
	require.Contains(t, result, "go.opentelemetry.io/collector/config/configgrpc")
}
