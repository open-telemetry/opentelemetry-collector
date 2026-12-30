// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schemagen // import "go.opentelemetry.io/collector/internal/schemagen"

import (
	"errors"
	"fmt"
	"go/token"

	"go.opentelemetry.io/collector/confmap"
)

type SchemaType string

const (
	StringType  SchemaType = "string"
	BoolType    SchemaType = "bool"
	IntType     SchemaType = "int"
	Int8Type    SchemaType = "int8"
	Int16Type   SchemaType = "int16"
	Int32Type   SchemaType = "int32"
	Int64Type   SchemaType = "int64"
	UintType    SchemaType = "uint"
	Uint8Type   SchemaType = "uint8"
	Uint16Type  SchemaType = "uint16"
	Uint32Type  SchemaType = "uint32"
	Uint64Type  SchemaType = "uint64"
	ByteType    SchemaType = "byte"
	RuneType    SchemaType = "rune"
	Float32Type SchemaType = "float32"
	Float64Type SchemaType = "float64"
	AnyType     SchemaType = "any"
	ObjectType  SchemaType = "object"
	SliceType   SchemaType = "slice"
	MapType     SchemaType = "map"
)

// ConfigMetadata represents a component's configuration definition of metadata.yaml
type ConfigMetadata struct {
	Description      string                     `mapstructure:"description,omitempty" json:"description,omitempty" yaml:"description,omitempty"`
	Type             SchemaType                 `mapstructure:"type,omitempty" json:"type,omitempty" yaml:"type,omitempty"`
	Ref              string                     `mapstructure:"$ref,omitempty" json:"-" yaml:"$ref,omitempty"`
	Default          any                        `mapstructure:"default,omitempty" json:"default,omitempty" yaml:"default,omitempty"`
	Deprecated       *DeprecatedConfig          `mapstructure:"deprecated,omitempty" json:"deprecated,omitempty" yaml:"deprecated,omitempty"`
	Enum             []any                      `mapstructure:"enum,omitempty" json:"enum,omitempty" yaml:"enum,omitempty"`
	Properties       map[string]*ConfigMetadata `mapstructure:"properties,omitempty" json:"properties,omitempty" yaml:"properties,omitempty"`
	Values           *ConfigMetadata            `mapstructure:"values,omitempty" json:"values,omitempty" yaml:"values,omitempty"`
	Required         []string                   `mapstructure:"required,omitempty" json:"required,omitempty" yaml:"required,omitempty"`
	MinProperties    *int                       `mapstructure:"minProperties,omitempty" json:"minProperties,omitempty" yaml:"minProperties,omitempty"`
	MaxProperties    *int                       `mapstructure:"maxProperties,omitempty" json:"maxProperties,omitempty" yaml:"maxProperties,omitempty"`
	MinItems         *int                       `mapstructure:"minItems,omitempty" json:"minItems,omitempty" yaml:"minItems,omitempty"`
	MaxItems         *int                       `mapstructure:"maxItems,omitempty" json:"maxItems,omitempty" yaml:"maxItems,omitempty"`
	UniqueItems      bool                       `mapstructure:"uniqueItems,omitempty" json:"uniqueItems,omitempty" yaml:"uniqueItems,omitempty"`
	MaxLength        *int                       `mapstructure:"maxLength,omitempty" json:"maxLength,omitempty" yaml:"maxLength,omitempty"`
	MinLength        *int                       `mapstructure:"minLength,omitempty" json:"minLength,omitempty" yaml:"minLength,omitempty"`
	Pattern          string                     `mapstructure:"pattern,omitempty" json:"pattern,omitempty" yaml:"pattern,omitempty"`
	Format           string                     `mapstructure:"format,omitempty" json:"format,omitempty" yaml:"format,omitempty"`
	Maximum          *float64                   `mapstructure:"maximum,omitempty" json:"maximum,omitempty" yaml:"maximum,omitempty"`
	ExclusiveMaximum *float64                   `mapstructure:"exclusiveMaximum,omitempty" json:"exclusiveMaximum,omitempty" yaml:"exclusiveMaximum,omitempty"`
	Minimum          *float64                   `mapstructure:"minimum,omitempty" json:"minimum,omitempty" yaml:"minimum,omitempty"`
	ExclusiveMinimum *float64                   `mapstructure:"exclusiveMinimum,omitempty" json:"exclusiveMinimum,omitempty" yaml:"exclusiveMinimum,omitempty"`
	// Additional custom fields
	GoStruct   GoStructConfig `mapstructure:"go_struct,omitempty" json:"-" yaml:"go_struct,omitempty"`
	IsPointer  bool           `mapstructure:"pointer,omitempty" json:"-" yaml:"pointer,omitempty"`
	IsOptional bool           `mapstructure:"optional,omitempty" json:"-" yaml:"optional,omitempty"`
	Embed      bool           `mapstructure:"embed,omitempty" json:"-" yaml:"embed,omitempty"`
	// internal
	InternalOnly bool `mapstructure:"-" json:"-" yaml:"-"`
	// propOrder records property names in the order they were declared in the YAML
	// source, so generated output can preserve it instead of the alphabetical order
	propOrder []string
}

type ConfigsMetadata struct {
	Config          *ConfigMetadata            `mapstructure:"config,omitempty" json:"config,omitempty" yaml:"config,omitempty"`
	ExportedConfigs map[string]*ConfigMetadata `mapstructure:"exported_configs,omitempty" json:"exported_configs,omitempty" yaml:"exported_configs,omitempty"`
}

type DeprecatedConfig struct {
	Since string `mapstructure:"since,omitempty" yaml:"since,omitempty"`
	Note  string `mapstructure:"note,omitempty" yaml:"note,omitempty"`
}

type GoStructConfig struct {
	CustomValidator *CustomValidatorConfig `mapstructure:"custom_validator" json:"-" yaml:"custom_validator,omitempty"`
	CustomDefault   *CustomDefaultConfig   `mapstructure:"custom_default" json:"-" yaml:"custom_default,omitempty"`
	Anonymous       bool                   `mapstructure:"anonymous" json:"-" yaml:"anonymous,omitempty"`
	IgnoreDefault   bool                   `mapstructure:"ignore_default" json:"-" yaml:"ignore_default,omitempty"`
	FieldName       string                 `mapstructure:"field_name" json:"-" yaml:"field_name,omitempty"`
	OptionalMode    string                 `mapstructure:"optional_mode" json:"-" yaml:"optional_mode,omitempty"`
	PrivateFields   bool                   `mapstructure:"private_fields" json:"-" yaml:"private_fields,omitempty"`
	Type            string                 `mapstructure:"type" json:"-" yaml:"type,omitempty"`
}

const (
	OptionalModeSome    = "some"
	OptionalModeDefault = "default"
)

type CustomValidatorConfig struct {
	Name string `mapstructure:"name,omitempty" json:"-" yaml:"name,omitempty"`
}

type CustomDefaultConfig struct {
	Name string `mapstructure:"name,omitempty" json:"-" yaml:"name,omitempty"`
	Ref  string `mapstructure:"$ref,omitempty" json:"-" yaml:"$ref,omitempty"`

	// rebased prevents rebasing Ref again further up a $ref chain.
	rebased bool
}

func (g *GoStructConfig) Unmarshal(parser *confmap.Conf) error {
	type goStructConfig GoStructConfig
	if err := parser.Unmarshal((*goStructConfig)(g), confmap.WithIgnoreUnused()); err != nil {
		return err
	}
	if parser.IsSet("custom_validator") && g.CustomValidator == nil {
		sub, err := parser.Sub("custom_validator")
		if err != nil {
			return fmt.Errorf("invalid custom_validator: %w", err)
		}
		g.CustomValidator = &CustomValidatorConfig{}
		if err := sub.Unmarshal(g.CustomValidator); err != nil {
			return err
		}
	}
	if parser.IsSet("custom_default") && g.CustomDefault == nil {
		sub, err := parser.Sub("custom_default")
		if err != nil {
			return fmt.Errorf("invalid custom_default: %w", err)
		}
		g.CustomDefault = &CustomDefaultConfig{}
		if err := sub.Unmarshal(g.CustomDefault); err != nil {
			return err
		}
	}
	return nil
}

func (md *ConfigsMetadata) Validate() error {
	if md.Config != nil {
		if md.Config.Type != ObjectType && md.Config.Type != "" {
			return fmt.Errorf("config type must be \"object\", got %q", md.Config.Type)
		}
		if err := md.Config.Validate(); err != nil {
			return err
		}
	}
	if md.ExportedConfigs != nil {
		if len(md.ExportedConfigs) == 0 {
			return errors.New("empty exported_configs section")
		}
		for _, config := range md.ExportedConfigs {
			if err := config.Validate(); err != nil {
				return err
			}
		}
	}
	return nil
}

// MergeFrom copies any field from other that is not already set on md.
// For maps (Properties, PatternProperties), missing keys are merged in individually.
// Calling MergeFrom on a zero-value ConfigMetadata is equivalent to a deep clone of other.
func (md *ConfigMetadata) MergeFrom(other *ConfigMetadata) {
	md.mergeFrom(other, false)
}

func (md *ConfigMetadata) mergeResolvedRef(other *ConfigMetadata) {
	md.mergeFrom(other, true)
}

func (md *ConfigMetadata) mergeFrom(other *ConfigMetadata, isRef bool) {
	if other == nil {
		return
	}

	// strings
	if md.Description == "" {
		md.Description = other.Description
	}
	if md.Type == "" {
		md.Type = other.Type
	}
	if md.Ref == "" {
		md.Ref = other.Ref
	}
	if md.Pattern == "" {
		md.Pattern = other.Pattern
	}
	if md.Format == "" {
		md.Format = other.Format
	}

	// any
	if md.Default == nil {
		md.Default = cloneAny(other.Default)
	}

	// booleans — false is treated as "not set"
	if !md.UniqueItems {
		md.UniqueItems = other.UniqueItems
	}
	if !md.IsPointer {
		md.IsPointer = other.IsPointer
	}
	if !md.IsOptional {
		md.IsOptional = other.IsOptional
	}
	if !md.Embed {
		md.Embed = other.Embed
	}
	if !md.InternalOnly {
		md.InternalOnly = other.InternalOnly
	}

	// slices — only fill if nil on md (no partial merge)
	if md.Enum == nil && other.Enum != nil {
		md.Enum = make([]any, len(other.Enum))
		for i, v := range other.Enum {
			md.Enum[i] = cloneAny(v)
		}
	}
	if md.Required == nil && other.Required != nil {
		md.Required = make([]string, len(other.Required))
		copy(md.Required, other.Required)
	}
	// maps — merge missing keys individually
	if other.Properties != nil {
		if md.Properties == nil {
			md.Properties = make(map[string]*ConfigMetadata, len(other.Properties))
		}
		for k, v := range other.Properties {
			if _, exists := md.Properties[k]; !exists {
				md.Properties[k] = v.Clone()
			}
		}
	}
	// property declaration order: keep md's own order first, then append any names
	// inherited from other that aren't already present
	if other.propOrder != nil {
		seen := make(map[string]bool, len(md.propOrder))
		for _, name := range md.propOrder {
			seen[name] = true
		}
		for _, name := range other.propOrder {
			if !seen[name] {
				md.propOrder = append(md.propOrder, name)
				seen[name] = true
			}
		}
	}

	// *ConfigMetadata
	if md.Values == nil {
		md.Values = other.Values.Clone()
	}

	// *int
	if md.MinProperties == nil {
		md.MinProperties = clonePtr(other.MinProperties)
	}
	if md.MaxProperties == nil {
		md.MaxProperties = clonePtr(other.MaxProperties)
	}
	if md.MinItems == nil {
		md.MinItems = clonePtr(other.MinItems)
	}
	if md.MaxItems == nil {
		md.MaxItems = clonePtr(other.MaxItems)
	}
	if md.MaxLength == nil {
		md.MaxLength = clonePtr(other.MaxLength)
	}
	if md.MinLength == nil {
		md.MinLength = clonePtr(other.MinLength)
	}

	// *float64
	if md.Maximum == nil {
		md.Maximum = clonePtr(other.Maximum)
	}
	if md.ExclusiveMaximum == nil {
		md.ExclusiveMaximum = clonePtr(other.ExclusiveMaximum)
	}
	if md.Minimum == nil {
		md.Minimum = clonePtr(other.Minimum)
	}
	if md.ExclusiveMinimum == nil {
		md.ExclusiveMinimum = clonePtr(other.ExclusiveMinimum)
	}

	// deprecated config
	if md.Deprecated == nil && other.Deprecated != nil {
		md.Deprecated = clonePtr(other.Deprecated)
	}

	// GoStructConfig — merge field by field
	if !isRef && md.GoStruct.CustomValidator == nil && other.GoStruct.CustomValidator != nil {
		cv := *other.GoStruct.CustomValidator
		md.GoStruct.CustomValidator = &cv
	}
	if md.GoStruct.CustomDefault == nil && other.GoStruct.CustomDefault != nil {
		cd := *other.GoStruct.CustomDefault
		md.GoStruct.CustomDefault = &cd
	}
	if !md.GoStruct.Anonymous {
		md.GoStruct.Anonymous = other.GoStruct.Anonymous
	}
	if !isRef && !md.GoStruct.IgnoreDefault {
		md.GoStruct.IgnoreDefault = other.GoStruct.IgnoreDefault
	}
	if md.GoStruct.FieldName == "" {
		md.GoStruct.FieldName = other.GoStruct.FieldName
	}
	if md.GoStruct.OptionalMode == "" {
		md.GoStruct.OptionalMode = other.GoStruct.OptionalMode
	}
	if !md.GoStruct.PrivateFields {
		md.GoStruct.PrivateFields = other.GoStruct.PrivateFields
	}
	if md.GoStruct.Type == "" {
		md.GoStruct.Type = other.GoStruct.Type
	}
}

func (md *ConfigMetadata) Clone() *ConfigMetadata {
	if md == nil {
		return nil
	}
	clone := &ConfigMetadata{}
	clone.MergeFrom(md)
	return clone
}

func (md *ConfigsMetadata) Clone() *ConfigsMetadata {
	if md == nil {
		return nil
	}
	clone := &ConfigsMetadata{
		Config: md.Config.Clone(),
	}
	if md.ExportedConfigs != nil {
		clone.ExportedConfigs = make(map[string]*ConfigMetadata, len(md.ExportedConfigs))
		for k, v := range md.ExportedConfigs {
			clone.ExportedConfigs[k] = v.Clone()
		}
	}
	return clone
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneAny(v any) any {
	switch val := v.(type) {
	case map[string]any:
		result := make(map[string]any, len(val))
		for k, v2 := range val {
			result[k] = cloneAny(v2)
		}
		return result
	case []any:
		result := make([]any, len(val))
		for i, v2 := range val {
			result[i] = cloneAny(v2)
		}
		return result
	default:
		return val
	}
}

func (md *ConfigMetadata) Validate() error {
	var errs error

	errs = errors.Join(errs, validateCustomDefaults(md))

	switch md.GoStruct.OptionalMode {
	case "":
		// The empty value preserves the existing Some behavior.
	case OptionalModeSome:
		if !md.IsOptional {
			errs = errors.Join(errs, errors.New("go_struct.optional_mode requires optional: true"))
		}
	case OptionalModeDefault:
		if !md.IsOptional {
			errs = errors.Join(errs, errors.New("go_struct.optional_mode requires optional: true"))
		}
		if md.IsPointer {
			errs = errors.Join(errs, errors.New("go_struct.optional_mode cannot be used with pointer: true"))
		}
		if md.Type != "" && md.Type != ObjectType {
			errs = errors.Join(errs, fmt.Errorf("go_struct.optional_mode %q requires an object type, got %q", OptionalModeDefault, md.Type))
		}
	default:
		errs = errors.Join(errs, fmt.Errorf("go_struct.optional_mode must be %q or %q, got %q", OptionalModeSome, OptionalModeDefault, md.GoStruct.OptionalMode))
	}

	if md.Type == "" || md.Type == ObjectType {
		if len(md.Properties) == 0 && md.Ref == "" {
			errs = errors.Join(errs, errors.New("config must specify at least one property"))
		}
	}
	if len(md.Enum) > 0 && (md.Type == ObjectType || md.Type == "array" || md.Type == SliceType || md.Type == MapType) {
		errs = errors.Join(errs, fmt.Errorf("enum is not supported for type %q", md.Type))
	}
	for name, prop := range md.Properties {
		if err := prop.Validate(); err != nil {
			errs = errors.Join(errs, fmt.Errorf("property %q is invalid: %w", name, err))
		}
	}
	if md.Values != nil {
		if err := md.Values.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if md.Deprecated != nil {
		if md.Deprecated.Since == "" {
			errs = errors.Join(errs, errors.New("deprecated.since must be set"))
		}
		if md.Deprecated.Note == "" {
			errs = errors.Join(errs, errors.New("deprecated.note must be set"))
		}
	}
	return errs
}

func isValidGoID(s string) bool {
	return s != "_" && token.IsIdentifier(s)
}

func validateCustomDefaults(md *ConfigMetadata) error {
	cd := md.GoStruct.CustomDefault
	if cd == nil {
		return nil
	}
	var errs error
	if md.GoStruct.IgnoreDefault {
		errs = errors.Join(errs, errors.New("go_struct.custom_default cannot be used with go_struct.ignore_default: true"))
	}
	if cd.Name != "" && cd.Ref != "" {
		errs = errors.Join(errs, errors.New("go_struct.custom_default.name and go_struct.custom_default.$ref are mutually exclusive"))
	}
	if cd.Name != "" && !isValidGoID(cd.Name) {
		errs = errors.Join(errs, fmt.Errorf("go_struct.custom_default.name must be a valid Go identifier, got %q", cd.Name))
	}
	if cd.Ref != "" {
		ref := NewRef(cd.Ref)
		if ref.Validate() != nil || ref.IsInternal() || ref.SchemaID() == "" || !isValidGoID(ref.ConfigName()) {
			errs = errors.Join(errs, fmt.Errorf("go_struct.custom_default.$ref must have the form <package path>.<function name>, got %q", cd.Ref))
		}
	}
	return errs
}
