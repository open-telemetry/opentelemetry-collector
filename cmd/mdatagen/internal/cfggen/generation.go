// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package cfggen // import "go.opentelemetry.io/collector/cmd/mdatagen/internal/cfggen"

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/collector/cmd/mdatagen/internal/helpers"
)

// NewCfgFns returns template functions for config generation with GeneratorEnv
// baked into closures. This way the template itself never needs to pass these
// context values around.
func NewCfgFns(env GeneratorEnv) map[string]any {
	return map[string]any{
		"extractImports": func(md *ConfigsMetadata) []string {
			if md == nil {
				return nil
			}
			imports, err := ExtractImports(md, env)
			if err != nil {
				panic(err)
			}
			return imports
		},
		"extractDefs": func(md *ConfigsMetadata) map[string]*ConfigMetadata {
			if md == nil {
				return nil
			}
			return ExtractDefs(md)
		},
		"extractValidators": func(name string, cfg *ConfigMetadata) []Validator {
			if cfg == nil {
				return nil
			}
			return ExtractValidators(name, cfg)
		},
		"anyValidatorEmits": AnyValidatorEmits,
		"mapGoType": func(cfg *ConfigMetadata, propName string) string {
			if cfg == nil {
				return "any"
			}
			goType, err := MapGoType(cfg, propName, env)
			if err != nil {
				panic(err)
			}
			return goType
		},
		"isPrimitiveSchema": IsPrimitiveSchema,
		"primitiveGoType": func(cfg *ConfigMetadata) string {
			goType, err := PrimitiveGoType(cfg, env)
			if err != nil {
				panic(err)
			}
			return goType
		},
		"publicType": func(ref string) string {
			typeName, err := FormatTypeName(ref, env)
			if err != nil {
				panic(err)
			}
			return typeName
		},
		"camelVar": CamelVar,
		"formatDefaultValue": func(md *ConfigMetadata, name string, defaultValue any) string {
			return FormatDefaultValue(md, name, defaultValue, env)
		},
		"formatBaseValue": func(md *ConfigMetadata, name string, defaultValue any) string {
			return FormatBaseValue(md, name, defaultValue, env)
		},
		"wrapDefaultValue": WrapDefaultValue,
		"mapCustomDefaults": func(schema *ConfigMetadata, defaultValue any) []string {
			return MapCustomDefaults(schema, defaultValue, env)
		},
		"hasDefaultValue":   hasDefaultValue,
		"formatEnumSlice":   formatEnumSlice,
		"formatEnumValues":  formatEnumValues,
		"invalidTestValue":  invalidTestValue,
		"invalidTestSlice":  invalidTestSlice,
		"configTestImports": ConfigTestImports,
		"isExternalRef": func(ref string) bool {
			if ref == "" {
				return false
			}
			tr, err := ResolveGoTypeRef(ref, env.rootPackage, env.componentPackage)
			return err == nil && tr.ImportPath != ""
		},
		"externalDefaultCall": func(ref string) string {
			call, err := ExternalDefaultCall(ref, env)
			if err != nil {
				panic(err)
			}
			return call
		},
		"orderedProps": orderedProps,
		"isRequired":   isRequired,
		"shouldOmitEmpty": func(md *ConfigMetadata, propName string, prop *ConfigMetadata) bool {
			return !isRequired(md, propName) && !hasNonZeroDefault(prop)
		},
		"goComment": func(s string) string {
			lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
			for i, l := range lines {
				if l == "" {
					lines[i] = "//"
				} else {
					lines[i] = "// " + l
				}
			}
			return strings.Join(lines, "\n")
		},
		"entry": func(name string, metadata *ConfigMetadata) map[string]any {
			return map[string]any{
				"name": name,
				"data": metadata,
			}
		},
	}
}

// GeneratorEnv provides selected attributes of the environment surrounding config
// that's being generated, such as: rootPackage, componentPackage, isComponent.
type GeneratorEnv struct {
	rootPackage      string
	componentPackage string
	isComponent      bool
	// refOrigin is the import path of the external package whose schema is
	// currently being walked. Internal references found inside that schema
	// (for example "keepalive_client_config" inside configgrpc) belong to that
	// package and must be qualified with it.
	refOrigin string
}

// resolveRef resolves ref like ResolveGoTypeRef and, for internal references,
// applies the package of the external schema being walked, if any.
func (env GeneratorEnv) resolveRef(ref string) (GoTypeRef, error) {
	tr, err := ResolveGoTypeRef(ref, env.rootPackage, env.componentPackage)
	if err != nil {
		return tr, err
	}
	if tr.ImportPath == "" && env.refOrigin != "" {
		tr.ImportPath = env.refOrigin
	}
	return tr, nil
}

// withOrigin returns an env whose internal references resolve against the
// package that defines md, when md references an external type.
func (env GeneratorEnv) withOrigin(md *ConfigMetadata) GeneratorEnv {
	if md == nil || md.Ref == "" {
		return env
	}
	tr, err := env.resolveRef(md.Ref)
	if err != nil {
		return env
	}
	env.refOrigin = tr.ImportPath
	return env
}

func NewGeneratorEnv(rootPackage, componentPackage string, isComponent bool) GeneratorEnv {
	return GeneratorEnv{
		rootPackage:      rootPackage,
		componentPackage: componentPackage,
		isComponent:      isComponent,
	}
}

// defaultCtorName returns the name of the default-value constructor for typeName.
// Inside a component package, constructors for the component's own (non-external)
// types are unexported; everything else (external references, or non-component
// packages) keeps the exported NewDefault name so it stays part of the package's
// public API.
func defaultCtorName(typeName string, isExternal bool, env GeneratorEnv) string {
	if env.isComponent && !isExternal {
		return "newDefault" + typeName
	}
	return "NewDefault" + typeName
}

func isRequired(md *ConfigMetadata, propName string) bool {
	return slices.Contains(md.Required, propName)
}

type NamedProp struct {
	Name string
	Prop *ConfigMetadata
}

func orderedProps(md *ConfigMetadata) []NamedProp {
	if md == nil {
		return nil
	}
	names := OrderedPropNames(md)
	props := make([]NamedProp, 0, len(names))
	for _, name := range names {
		props = append(props, NamedProp{Name: name, Prop: md.Properties[name]})
	}
	return props
}

// ExternalDefaultCall returns the Go expression that delegates to the upstream package's
// NewDefault constructor for an external type reference (e.g. "controller.NewDefaultControllerConfig()").
func ExternalDefaultCall(ref string, env GeneratorEnv) (string, error) {
	tr, err := ResolveGoTypeRef(ref, env.rootPackage, env.componentPackage)
	if err != nil {
		return "", err
	}
	fnCall := defaultCtorName(tr.TypeName, tr.ImportPath != "", env) + "()"
	if tr.Qualifier() != "" {
		fnCall = tr.Qualifier() + "." + fnCall
	}
	return fnCall, nil
}

// WithCfgFns merges config generation template functions into the given function map.
// The rootPackage and componentPackage are captured in closures so the template doesn't need to thread them through.
func WithCfgFns(fns map[string]any, env GeneratorEnv) map[string]any {
	cfgFns := NewCfgFns(env)
	maps.Copy(fns, cfgFns)
	maps.Copy(fns, NewCfgDocFns())
	return fns
}

var primitiveSchemaGoTypes = map[SchemaType]string{
	StringType:  "string",
	BoolType:    "bool",
	ByteType:    "byte",
	RuneType:    "rune",
	UintType:    "uint",
	IntType:     "int",
	Int8Type:    "int8",
	Uint8Type:   "uint8",
	Int16Type:   "int16",
	Uint16Type:  "uint16",
	Int32Type:   "int32",
	Uint32Type:  "uint32",
	Int64Type:   "int64",
	Uint64Type:  "uint64",
	Float32Type: "float32",
	Float64Type: "float64",
	AnyType:     "any",
}

func IsPrimitiveSchema(md *ConfigMetadata) bool {
	if md == nil {
		return false
	}
	_, ok := primitiveSchemaGoTypes[md.Type]
	return ok
}

func PrimitiveGoType(md *ConfigMetadata, env GeneratorEnv) (string, error) {
	if md == nil {
		return "", errors.New("nil ConfigMetadata")
	}
	goType, ok := primitiveSchemaGoTypes[md.Type]
	if !ok {
		return "", fmt.Errorf("unsupported primitive type: %q", md.Type)
	}
	if md.GoStruct.Type != "" {
		typeName, err := FormatTypeName(md.GoStruct.Type, env)
		if err != nil {
			return "", fmt.Errorf("failed to format custom type %q: %w", md.GoStruct.Type, err)
		}
		return typeName, nil
	}
	return goType, nil
}

// MapGoType maps a ConfigMetadata to its corresponding Go type as a string.
func MapGoType(md *ConfigMetadata, propName string, env GeneratorEnv) (string, error) {
	if md == nil {
		return "", errors.New("nil ConfigMetadata")
	}
	goType, err := resolveGoType(md, propName, env)
	if err != nil {
		return "", fmt.Errorf("failed to resolve Go type for property %q: %w", propName, err)
	}
	if md.IsPointer {
		goType = "*" + goType
	}
	if md.IsOptional {
		return "configoptional.Optional[" + goType + "]", nil
	}
	return goType, nil
}

func resolveGoType(md *ConfigMetadata, propName string, env GeneratorEnv) (string, error) {
	if md.Ref != "" {
		typeName, err := FormatTypeName(md.Ref, env)
		if err != nil {
			return "", fmt.Errorf("failed to format reference type %q: %w", md.Ref, err)
		}
		return typeName, nil
	}
	if md.GoStruct.Type != "" {
		typeName, err := FormatTypeName(md.GoStruct.Type, env)
		if err != nil {
			return "", fmt.Errorf("failed to format custom type %q: %w", md.GoStruct.Type, err)
		}
		return typeName, nil
	}

	switch md.Type {
	case StringType:
		if strings.HasPrefix(md.GoStruct.Type, "time.") {
			return md.GoStruct.Type, nil
		}
		return "string", nil
	case SliceType:
		if md.Values == nil {
			return "[]any", nil
		}
		itemType, err := MapGoType(md.Values, propName+"_item", env)
		if err != nil {
			return "", fmt.Errorf("failed to resolve slice value type: %w", err)
		}
		return "[]" + itemType, nil
	case MapType:
		if md.Values != nil {
			valueType, err := MapGoType(md.Values, propName, env)
			if err != nil {
				return "", fmt.Errorf("failed to resolve map value type: %w", err)
			}
			return "map[string]" + valueType, nil
		}
		return "map[string]any", nil
	case ObjectType:
		if md.Properties != nil {
			formatted, err := helpers.FormatIdentifier(propName, true)
			if err != nil {
				return "", fmt.Errorf("failed to format embedded object type name %q: %w", propName, err)
			}
			return formatted, nil
		}
		return "", fmt.Errorf("empty object properties in %q field", propName)
	case "":
		return "any", nil
	default:
		return string(md.Type), nil
	}
}

func ExtractImports(md *ConfigsMetadata, env GeneratorEnv) ([]string, error) {
	imports := make(map[string]bool)
	if md.Config != nil {
		imports["go.opentelemetry.io/collector/component"] = true
		collected, err := ExtractImportsFromConfig(md.Config, env)
		if err != nil {
			return nil, err
		}
		for _, imp := range collected {
			imports[imp] = true
		}
	}
	if md.ExportedConfigs != nil {
		for _, expCfg := range md.ExportedConfigs {
			if expCfg.InternalOnly {
				continue
			}
			collected, err := ExtractImportsFromConfig(expCfg, env)
			if err != nil {
				return nil, err
			}
			for _, imp := range collected {
				imports[imp] = true
			}
		}
	}
	return slices.Collect(maps.Keys(imports)), nil
}

// ExtractImportsFromConfig recursively scans the ConfigMetadata and collects all unique import paths needed for the generated Go code.
func ExtractImportsFromConfig(md *ConfigMetadata, env GeneratorEnv) ([]string, error) {
	if md == nil {
		return nil, nil
	}

	imports := make(map[string]bool)
	if err := collectImports(md, imports, env); err != nil {
		return nil, err
	}

	return slices.Collect(maps.Keys(imports)), nil
}

func collectImports(md *ConfigMetadata, imports map[string]bool, env GeneratorEnv) error {
	if md == nil {
		return nil
	}

	if md.GoStruct.Type != "" {
		ref, err := ResolveGoTypeRef(md.GoStruct.Type, env.rootPackage, env.componentPackage)
		if err != nil {
			return fmt.Errorf("failed to resolve import for custom type %q: %w", md.GoStruct.Type, err)
		}
		if ref.ImportPath != "" {
			imports[ref.ImportPath] = true
		}
	}

	if md.Type == StringType && strings.HasPrefix(md.GoStruct.Type, "time.") {
		imports["time"] = true
	}

	if md.IsOptional {
		imports["go.opentelemetry.io/collector/config/configoptional"] = true
	}

	if md.Ref != "" {
		ref, err := env.resolveRef(md.Ref)
		if err != nil {
			return fmt.Errorf("failed to resolve import for reference %q: %w", md.Ref, err)
		}
		if ref.ImportPath != "" {
			imports[ref.ImportPath] = true
		}
		// A reference to an external package (including an internal reference
		// inside an external schema) is rendered by name only, so its
		// properties never need imports here.
		refDesc := NewRef(md.Ref)
		if ref.ImportPath != "" || !refDesc.IsInternal() {
			if err := collectCustomDefaultImports(md, md.Default, imports, env); err != nil {
				return err
			}
			return nil
		}
	}

	if hasValidators(md) {
		imports["errors"] = true
	}

	if md.Pattern != "" && !strings.HasPrefix(md.GoStruct.Type, "time.") {
		imports["regexp"] = true
	}

	if len(md.Enum) > 0 && (md.GoStruct.Type == "" || md.GoStruct.Type == string(md.Type)) {
		imports["slices"] = true
	}

	for _, prop := range md.Properties {
		if err := collectImports(prop, imports, env); err != nil {
			return err
		}
	}

	if md.Values != nil {
		if err := collectImports(md.Values, imports, env); err != nil {
			return err
		}
	}

	return nil
}

func collectCustomDefaultImports(md *ConfigMetadata, defaultValue any, imports map[string]bool, env GeneratorEnv) error {
	if md == nil || md.GoStruct.IgnoreDefault {
		return nil
	}

	env = env.withOrigin(md)
	switch typedValue := defaultValue.(type) {
	case map[string]any:
		if md.Values != nil {
			return nil
		}
		for key, value := range typedValue {
			prop := md.Properties[key]
			if prop == nil {
				continue
			}
			// A nested override of a struct is rendered field by field (for
			// example ".TLS.Insecure = true"), so the struct's own type is
			// never named and its package must not be imported.
			if nested, ok := value.(map[string]any); ok && isStructSchema(prop) {
				if err := collectCustomDefaultImports(prop, nested, imports, env); err != nil {
					return err
				}
				continue
			}
			if err := collectImports(prop, imports, env); err != nil {
				return err
			}
			if err := collectCustomDefaultImports(prop, value, imports, env); err != nil {
				return err
			}
		}
	case []any:
		if md.Values == nil || md.Values.Type != ObjectType {
			return nil
		}
		for _, item := range typedValue {
			if err := collectCustomDefaultImports(md.Values, item, imports, env); err != nil {
				return err
			}
		}
	}

	return nil
}

func hasValidators(md *ConfigMetadata) bool {
	return md.GoStruct.CustomValidator != nil || // custom validation
		len(md.Required) > 0 || // required validation
		md.MinLength != nil || md.MaxLength != nil || md.Pattern != "" || // string validation
		md.Minimum != nil || md.Maximum != nil || md.ExclusiveMinimum != nil || md.ExclusiveMaximum != nil || // numeric validation
		len(md.Enum) > 0 // enum validation
}

// FormatTypeName resolves a reference string to a Go type expression using GoTypeRef.
func FormatTypeName(ref string, env GeneratorEnv) (string, error) {
	if p, ok := primitiveSchemaGoTypes[SchemaType(ref)]; ok {
		return p, nil
	}
	tr, err := env.resolveRef(ref)
	if err != nil {
		return "", err
	}
	return tr.String(), nil
}

func ExtractDefs(md *ConfigsMetadata) map[string]*ConfigMetadata {
	defs := make(map[string]*ConfigMetadata)
	if md.Config != nil {
		maps.Copy(defs, ExtractDefsFromConfig(md.Config))
	}
	for name, expCfg := range md.ExportedConfigs {
		if !expCfg.InternalOnly {
			defs[name] = expCfg
		}
	}
	return defs
}

// ExtractDefsFromConfig recursively collects all definitions from the ConfigMetadata, including nested ones,
// and returns a flat map of definition names to their corresponding ConfigMetadata.
func ExtractDefsFromConfig(md *ConfigMetadata) map[string]*ConfigMetadata {
	defs := make(map[string]*ConfigMetadata)
	collectDefs(md, defs)
	return defs
}

func collectDefs(md *ConfigMetadata, defs map[string]*ConfigMetadata) {
	if md == nil {
		return
	}
	if md.Ref != "" {
		refDesc := NewRef(md.Ref)
		if !refDesc.IsInternal() {
			return
		}
		if _, exists := defs[md.Ref]; !exists {
			defs[md.Ref] = md
		}
	}

	for _, propName := range slices.Sorted(maps.Keys(md.Properties)) {
		collectDefsForSchema(propName, md.Properties[propName], defs)
	}
}

func collectDefsForSchema(propName string, md *ConfigMetadata, defs map[string]*ConfigMetadata) {
	if md == nil || md.GoStruct.Type != "" {
		return
	}

	if md.Ref != "" {
		refDesc := NewRef(md.Ref)
		if refDesc.IsInternal() {
			// Only register the ref-site node if no authoritative definition was already collected from md.Defs.
			if _, exists := defs[md.Ref]; !exists {
				defs[md.Ref] = md
			}
			collectDefs(md, defs)
		}
		return
	}

	switch md.Type {
	case ObjectType:
		if len(md.Properties) > 0 {
			defs[propName] = md
			collectDefs(md, defs)
		}
	case SliceType, MapType:
		if md.Values != nil {
			collectDefsForSchema(propName+"_item", md.Values, defs)
		}
	}
}

// ExtractValidators recursively scans the ConfigMetadata and collects validators for required fields and nested schemas.
func ExtractValidators(name string, md *ConfigMetadata) []Validator {
	validators := make([]Validator, 0)

	if md == nil {
		return validators
	}
	collectValidators(name, md, &validators)

	return validators
}

type ValidationRules struct {
	MaxLength        *int
	MinLength        *int
	Pattern          *string
	Required         bool
	Minimum          *float64
	Maximum          *float64
	ExclusiveMinimum *float64
	ExclusiveMaximum *float64
	Enum             []any
	// ItemEnum is the set of allowed values for each item of a slice field.
	ItemEnum []any
	// ItemType is the schema type of the slice items checked against ItemEnum.
	ItemType SchemaType
}

func (vr *ValidationRules) HasValueRule() bool {
	return vr.MaxLength != nil || vr.MinLength != nil || vr.Pattern != nil ||
		vr.Minimum != nil || vr.Maximum != nil || vr.ExclusiveMinimum != nil || vr.ExclusiveMaximum != nil ||
		len(vr.Enum) > 0 || len(vr.ItemEnum) > 0
}

func (vr *ValidationRules) Enabled() bool {
	return vr.HasValueRule() || vr.Required
}

type Validator struct {
	FieldName       string
	FieldType       SchemaType
	IsPointer       bool
	IsOptional      bool
	Rules           ValidationRules
	CustomValidator string
	IsType          bool
}

func (v Validator) RequiredCheckEmitted() bool {
	if v.IsPointer {
		return true
	}
	switch v.FieldType {
	case StringType, SliceType, MapType:
		return true
	default:
		return false
	}
}

func (v Validator) Emits() bool {
	if v.CustomValidator != "" {
		return true
	}
	if v.Rules.HasValueRule() {
		return true
	}
	return v.Rules.Required && v.RequiredCheckEmitted()
}

func AnyValidatorEmits(validators []Validator) bool {
	for _, v := range validators {
		if v.Emits() {
			return true
		}
	}
	return false
}

func createValidator(validators *[]Validator, fieldName string, md *ConfigMetadata, isType, required bool) {
	rules := ValidationRules{
		Required:         required,
		Pattern:          &md.Pattern,
		MaxLength:        md.MaxLength,
		MinLength:        md.MinLength,
		Minimum:          md.Minimum,
		Maximum:          md.Maximum,
		ExclusiveMinimum: md.ExclusiveMinimum,
		ExclusiveMaximum: md.ExclusiveMaximum,
		Enum:             md.Enum,
	}
	if md.Pattern == "" || md.Type == DurationType || md.Type == TimeType || strings.HasPrefix(md.GoStruct.Type, "time.") {
		rules.Pattern = nil
	}
	if md.GoStruct.Type != "" && md.GoStruct.Type != string(md.Type) {
		rules.Enum = nil
	}
	if hasItemEnum(md) {
		rules.ItemEnum = md.Values.Enum
		rules.ItemType = md.Values.Type
	}
	if rules.Enabled() {
		*validators = append(*validators, Validator{
			FieldName:  fieldName,
			FieldType:  md.Type,
			IsPointer:  md.IsPointer,
			IsOptional: md.IsOptional,
			Rules:      rules,
			IsType:     isType,
		})
	}

	isPromotedObjectProp := !isType && md.Type == ObjectType && len(md.Properties) > 0
	if md.GoStruct.CustomValidator != nil && !isPromotedObjectProp {
		*validators = append(*validators, Validator{
			FieldName:       fieldName,
			FieldType:       md.Type,
			IsPointer:       md.IsPointer,
			IsOptional:      md.IsOptional,
			CustomValidator: generateValidatorName(fieldName, md.GoStruct.CustomValidator),
			IsType:          isType,
		})
	}
}

func collectValidators(name string, md *ConfigMetadata, validators *[]Validator) {
	if md.Ref != "" {
		return
	}
	createValidator(validators, name, md, true, false)
	for _, propName := range OrderedPropNames(md) {
		prop := md.Properties[propName]

		if prop.Embed {
			continue
		}

		fieldName := prop.GoStruct.FieldName
		if fieldName == "" {
			fieldName = propName
		}
		required := slices.Contains(md.Required, propName)

		if prop.Ref != "" {
			if required {
				*validators = append(*validators, Validator{
					FieldName:  fieldName,
					FieldType:  prop.Type,
					IsPointer:  prop.IsPointer,
					IsOptional: prop.IsOptional,
					Rules:      ValidationRules{Required: required},
				})
			}
			if prop.GoStruct.CustomValidator != nil {
				*validators = append(*validators, Validator{
					FieldName:       fieldName,
					FieldType:       prop.Type,
					IsPointer:       prop.IsPointer,
					IsOptional:      prop.IsOptional,
					CustomValidator: generateValidatorName(fieldName, prop.GoStruct.CustomValidator),
				})
			}

			continue
		}

		createValidator(validators, fieldName, prop, false, required)
	}
}

// hasItemEnum reports whether md is a slice whose items are restricted to an enum
// that can be checked with slices.Contains on the generated Go types.
func hasItemEnum(md *ConfigMetadata) bool {
	if md.Type != SliceType || md.GoStruct.Type != "" || md.Values == nil || md.Values.Ref != "" {
		return false
	}
	items := md.Values
	if items.IsPointer || items.IsOptional {
		return false
	}
	return len(items.Enum) > 0 && (items.GoStruct.Type == "" || items.GoStruct.Type == string(items.Type))
}

func generateValidatorName(propName string, desc *CustomValidatorConfig) string {
	if desc.Name != "" {
		return desc.Name
	}
	id, _ := helpers.FormatIdentifier(propName, true)
	return "validate" + id
}

func generateDefaultCall(md *ConfigMetadata, name string, env GeneratorEnv) string {
	baseName := md.GoStruct.CustomDefault.Name
	qualifier := ""

	if md.Ref != "" {
		refType, err := env.resolveRef(md.Ref)
		if err != nil {
			panic(err)
		}
		qualifier = refType.Qualifier()
		if baseName == "" {
			baseName = defaultCtorName(refType.TypeName, refType.ImportPath != "", env)
		}
	}

	if baseName == "" {
		id, _ := helpers.FormatIdentifier(name, true)
		if md.Type == ObjectType {
			baseName = defaultCtorName(id, false, env)
		} else {
			baseName = "getDefault" + id
		}
	}

	if qualifier != "" && !strings.Contains(baseName, ".") {
		return qualifier + "." + baseName + "()"
	}
	return baseName + "()"
}

func isStructSchema(md *ConfigMetadata) bool {
	return (md.Ref != "" && !IsPrimitiveSchema(md)) || md.Type == ObjectType
}

func MapCustomDefaults(schema *ConfigMetadata, defaultValue any, env GeneratorEnv) []string {
	if schema.GoStruct.IgnoreDefault {
		return nil
	}
	exps := make([]string, 0)
	env = env.withOrigin(schema)
	switch typedValue := defaultValue.(type) {
	case map[string]any:
		// is nested struct
		if schema.Values == nil {
			for key := range typedValue {
				if schema.Properties[key] == nil {
					panic("schema does not contain required property: " + key)
				}
			}
			for _, key := range OrderedPropNames(schema) {
				value, ok := typedValue[key]
				if !ok {
					continue
				}
				propSchema := schema.Properties[key]
				varName, _ := helpers.FormatIdentifier(key, true)

				if value == nil {
					cleared := clearedValueExpr(propSchema, key, env)
					if cleared == "" {
						panic(fmt.Sprintf("cannot represent an explicit null default for required, non-optional field %q", key))
					}
					exps = append(exps, fmt.Sprintf(".%s = %s", varName, cleared))
					continue
				}

				if nestedValue, ok := value.(map[string]any); ok && isStructSchema(propSchema) {
					for _, nestedExp := range MapCustomDefaults(propSchema, nestedValue, env) {
						exps = append(exps, fmt.Sprintf(".%s%s", varName, nestedExp))
					}
					continue
				}

				exp := fmt.Sprintf(".%s = %s", varName, FormatDefaultValue(propSchema, key, value, env))
				exps = append(exps, exp)
			}
		} else if schema.Values.Type == ObjectType { // is a map of object
			panic("map of structs is not supported yet")
		}
	case []any:
		// is an array of objects
		if schema.Values == nil || schema.Values.Type != ObjectType {
			return nil
		}
		for i, item := range typedValue {
			nestedExps := MapCustomDefaults(schema.Values, item, env)
			for _, exp := range nestedExps {
				exps = append(exps, fmt.Sprintf("[%d]%s", i, exp))
			}
		}
	}

	return exps
}

func clearedValueExpr(md *ConfigMetadata, name string, env GeneratorEnv) string {
	if md.IsPointer {
		return "nil"
	}
	if md.IsOptional {
		t, err := resolveGoType(md, name, env)
		if err != nil {
			panic(err)
		}
		return fmt.Sprintf("configoptional.None[%s]()", t)
	}
	return ""
}

func FormatDefaultValue(md *ConfigMetadata, name string, defaultValue any, env GeneratorEnv) string {
	validateOptionalMode(md)
	if md.IsOptional && md.GoStruct.OptionalMode == OptionalModeDefault {
		return wrapOptionalValue(md, formatOptionalDefaultValue(md, name, defaultValue, env), "")
	}

	if md.GoStruct.IgnoreDefault || (defaultValue == nil && !hasDefaultValue(md)) {
		return clearedValueExpr(md, name, env)
	}
	exp := formatSimpleValue(md, name, defaultValue, env)
	if md.IsPointer {
		return "&" + exp
	}
	if md.IsOptional {
		typeArgs := ""
		if IsPrimitiveSchema(md) && md.GoStruct.CustomDefault == nil {
			goType, err := resolveGoType(md, name, env)
			if err != nil {
				panic(err)
			}
			// A schema default literal may infer a different type than the field.
			typeArgs = "[" + goType + "]"
		}
		return wrapOptionalValue(md, exp, typeArgs)
	}
	return exp
}

func formatOptionalDefaultValue(md *ConfigMetadata, name string, defaultValue any, env GeneratorEnv) string {
	if !md.GoStruct.IgnoreDefault && (defaultValue != nil || hasDefaultValue(md)) {
		if exp := formatSimpleValue(md, name, defaultValue, env); exp != "" {
			return exp
		}
	}

	t, err := resolveGoType(md, name, env)
	if err != nil {
		panic(err)
	}
	return t + "{}"
}

func wrapOptionalValue(md *ConfigMetadata, exp, typeArgs string) string {
	switch md.GoStruct.OptionalMode {
	case "", OptionalModeSome:
		return fmt.Sprintf("configoptional.Some%s(%s)", typeArgs, exp)
	case OptionalModeDefault:
		return fmt.Sprintf("configoptional.Default%s(%s)", typeArgs, exp)
	default:
		panic(fmt.Sprintf("unsupported go_struct.optional_mode %q", md.GoStruct.OptionalMode))
	}
}

func validateOptionalMode(md *ConfigMetadata) {
	switch md.GoStruct.OptionalMode {
	case "":
		return
	case OptionalModeSome:
		if !md.IsOptional {
			panic("go_struct.optional_mode requires optional: true")
		}
	case OptionalModeDefault:
		if !md.IsOptional {
			panic("go_struct.optional_mode requires optional: true")
		}
		if md.IsPointer {
			panic("go_struct.optional_mode cannot be used with pointer: true")
		}
		if md.Type != "" && md.Type != ObjectType {
			panic(fmt.Sprintf("go_struct.optional_mode %q requires an object type, got %q", OptionalModeDefault, md.Type))
		}
	default:
		panic(fmt.Sprintf("unsupported go_struct.optional_mode %q", md.GoStruct.OptionalMode))
	}
}

// FormatBaseValue returns the default value expression without IsPointer/IsOptional wrappers.
// Use this when initializing a local variable that will be mutated before wrapping.
func FormatBaseValue(md *ConfigMetadata, name string, defaultValue any, env GeneratorEnv) string {
	return formatSimpleValue(md, name, defaultValue, env)
}

// WrapDefaultValue wraps a variable name expression with IsPointer/IsOptional modifiers.
// Use this to produce the final field assignment after mutation of the local variable.
func WrapDefaultValue(md *ConfigMetadata, varName string) string {
	exp := varName
	if md.IsPointer {
		return "&" + exp
	}
	if md.IsOptional {
		validateOptionalMode(md)
		return wrapOptionalValue(md, exp, "")
	}
	return exp
}

func hasDefaultValue(md *ConfigMetadata) bool {
	if !md.GoStruct.IgnoreDefault {
		if md.Default != nil || md.GoStruct.CustomDefault != nil {
			return true
		}
		for _, prop := range md.Properties {
			if hasDefaultValue(prop) {
				return true
			}
		}
	}
	return false
}

func hasNonZeroDefault(md *ConfigMetadata) bool {
	if !md.GoStruct.IgnoreDefault && md.GoStruct.CustomDefault != nil {
		return true
	}
	if !md.GoStruct.IgnoreDefault && md.Default != nil {
		m, isMap := md.Default.(map[string]any)
		// empty map {} is the zero value
		if !isMap || len(m) > 0 {
			return true
		}
	}
	// optional and pointer without default
	// can take zero value (configoptional.None, nil)
	if md.IsOptional || md.IsPointer {
		return false
	}
	for _, prop := range md.Properties {
		if hasNonZeroDefault(prop) {
			return true
		}
	}
	return false
}

// CamelVar converts a reference string to an unexported Go identifier
func CamelVar(ref string) string {
	if ref == "" {
		panic("attempted to use CamelVar with an empty ref")
	}
	refDesc := NewRef(ref)
	name, _ := helpers.FormatIdentifier(refDesc.ConfigName(), false)
	return name
}

func formatSimpleValue(md *ConfigMetadata, name string, defaultValue any, env GeneratorEnv) string {
	// A custom default takes precedence over any schema-derived expression.
	if md.GoStruct.CustomDefault != nil {
		return generateDefaultCall(md, name, env)
	}

	// handle references
	isReference := md.Ref != ""
	if isStructSchema(md) {
		if hasDefaultValue(md) {
			if isReference {
				refType, err := env.resolveRef(md.Ref)
				if err != nil {
					panic(err)
				}

				fnCall := defaultCtorName(refType.TypeName, refType.ImportPath != "", env) + "()"
				if refType.Qualifier() != "" {
					fnCall = refType.Qualifier() + "." + fnCall
				}

				return fnCall
			}
			typeName, _ := helpers.FormatIdentifier(name, true)
			return defaultCtorName(typeName, false, env) + "()"
		}
		// no defaults, skip it
		return ""
	}

	// do not process further if "ignore_default" attribute set
	if md.GoStruct.IgnoreDefault {
		return ""
	}

	exp := formatLiteralValue(md, name, defaultValue, env)
	// A literal for a named type from another package must be converted, for
	// example configcompression.Type("gzip"). This also keeps the import used.
	if md.Ref != "" && IsPrimitiveSchema(md) && exp != "" {
		if refType, err := env.resolveRef(md.Ref); err == nil && refType.ImportPath != "" {
			return refType.String() + "(" + exp + ")"
		}
	}
	return exp
}

func formatLiteralValue(md *ConfigMetadata, name string, defaultValue any, env GeneratorEnv) string {
	switch md.Type {
	case SliceType:
		typeExpr, err := resolveGoType(md.Values, name+"_item", GeneratorEnv{})
		if err == nil {
			if defaultValues, ok := defaultValue.([]any); ok {
				exps := make([]string, 0, len(defaultValues))
				for _, defaultValue := range defaultValues {
					exps = append(exps, FormatDefaultValue(md.Values, name+"_item", defaultValue, env))
				}
				return fmt.Sprintf("[]%s{%s}", typeExpr, strings.Join(exps, ", "))
			}
			panic("invalid default value, array expected")
		}
		panic(fmt.Sprintf("Could not resolve type, due to %e", err))
	case MapType:
		typeExpr, err := resolveGoType(md.Values, name, GeneratorEnv{})
		if err == nil {
			if defaultValues, ok := defaultValue.(map[string]any); ok {
				exps := make([]string, 0, len(defaultValues))
				for _, keyName := range slices.Sorted(maps.Keys(defaultValues)) {
					value := defaultValues[keyName]
					exps = append(
						exps,
						fmt.Sprintf("%q: %v", keyName, FormatDefaultValue(md.Values, name, value, env)),
					)
				}
				return fmt.Sprintf("map[string]%s{%s}", typeExpr, strings.Join(exps, ", "))
			}
			panic("invalid default value, map expected")
		}
		panic(fmt.Sprintf("Could not resolve type, due to %e", err))
	case StringType:
		switch md.GoStruct.Type {
		case "time.Duration":
			if durationExpr, ok := renderDurationExpr(defaultValue); ok {
				return durationExpr
			}
		default:
			return fmt.Sprintf("%q", defaultValue)
		}
	default:
		return fmt.Sprintf("%v", defaultValue)
	}

	panic("unreachable")
}

func renderDurationExpr(value any) (string, bool) {
	switch v := value.(type) {
	case int:
		return formatDurationAsGoExpr(time.Duration(v)), true
	case float64:
		return formatDurationAsGoExpr(time.Duration(v)), true
	case string:
		d, err := time.ParseDuration(v)
		if err != nil {
			return "", false
		}
		return formatDurationAsGoExpr(d), true
	default:
		return "", false
	}
}

func formatDurationAsGoExpr(d time.Duration) string {
	if d == 0 {
		return "0"
	}
	units := []struct {
		name  string
		value time.Duration
	}{
		{"time.Hour", time.Hour},
		{"time.Minute", time.Minute},
		{"time.Second", time.Second},
		{"time.Millisecond", time.Millisecond},
		{"time.Microsecond", time.Microsecond},
		{"time.Nanosecond", time.Nanosecond},
	}
	var parts []string
	rem := d
	for _, u := range units {
		if rem >= u.value {
			n := rem / u.value
			rem -= n * u.value
			parts = append(parts, fmt.Sprintf("%d*%s", n, u.name))
		}
	}
	return strings.Join(parts, " + ")
}

func enumGoType(fieldType SchemaType) string {
	switch fieldType {
	case ObjectType, SliceType, MapType, AnyType:
		return "any"
	default:
		return string(fieldType)
	}
}

func formatEnumSlice(values []any, fieldType SchemaType) string {
	goType := enumGoType(fieldType)
	formatted := make([]string, 0, len(values))
	for _, v := range values {
		switch tv := v.(type) {
		case string:
			formatted = append(formatted, fmt.Sprintf("%q", tv))
		default:
			formatted = append(formatted, fmt.Sprintf("%v", tv))
		}
	}
	return fmt.Sprintf("[]%s{%s}", goType, strings.Join(formatted, ", "))
}

func formatEnumValues(values []any) string {
	formatted := make([]string, 0, len(values))
	for _, v := range values {
		strVal := fmt.Sprintf("%v", v)
		if strVal == "" {
			continue
		}
		formatted = append(formatted, strVal)
	}
	return "[" + strings.Join(formatted, ", ") + "]"
}

// invalidTestSlice returns a Go slice literal holding a single value of itemType
// that is not in enum, for use in generated tests. It returns an empty string
// when every value of itemType is in enum.
func invalidTestSlice(enum []any, itemType SchemaType) string {
	value, ok := invalidEnumValue(enum, itemType)
	if !ok {
		return ""
	}
	return fmt.Sprintf("[]%s{%s}", enumGoType(itemType), value)
}

// integerRanges holds the bounds of the integer schema types.
var integerRanges = map[SchemaType][2]float64{
	ByteType:   {0, math.MaxUint8},
	Uint8Type:  {0, math.MaxUint8},
	Uint16Type: {0, math.MaxUint16},
	Uint32Type: {0, math.MaxUint32},
	UintType:   {0, math.MaxUint64},
	Uint64Type: {0, math.MaxUint64},
	Int8Type:   {math.MinInt8, math.MaxInt8},
	Int16Type:  {math.MinInt16, math.MaxInt16},
	Int32Type:  {math.MinInt32, math.MaxInt32},
	RuneType:   {math.MinInt32, math.MaxInt32},
	IntType:    {math.MinInt64, math.MaxInt64},
	Int64Type:  {math.MinInt64, math.MaxInt64},
}

// invalidEnumValue returns a Go literal of fieldType that is not in enum.
// It returns false when no such value exists.
func invalidEnumValue(enum []any, fieldType SchemaType) (string, bool) {
	switch fieldType {
	case BoolType:
		seen := map[bool]bool{}
		for _, v := range enum {
			if b, ok := v.(bool); ok {
				seen[b] = true
			}
		}
		for _, b := range []bool{false, true} {
			if !seen[b] {
				return strconv.FormatBool(b), true
			}
		}
		return "", false
	case Float32Type, Float64Type:
		maxValue := 0.0
		for _, v := range enum {
			if f, ok := toFloat(v); ok && f > maxValue {
				maxValue = f
			}
		}
		return strconv.FormatFloat(maxValue+1, 'g', -1, 64), true
	}

	if bounds, ok := integerRanges[fieldType]; ok {
		values := map[float64]bool{}
		minValue, maxValue := math.Inf(1), math.Inf(-1)
		for _, v := range enum {
			if f, ok := toFloat(v); ok {
				values[f] = true
				minValue = math.Min(minValue, f)
				maxValue = math.Max(maxValue, f)
			}
		}
		if len(values) == 0 {
			return strconv.FormatFloat(bounds[0], 'f', 0, 64), true
		}
		if maxValue+1 <= bounds[1] {
			return strconv.FormatFloat(maxValue+1, 'f', 0, 64), true
		}
		if minValue-1 >= bounds[0] {
			return strconv.FormatFloat(minValue-1, 'f', 0, 64), true
		}
		for v := bounds[0]; v <= bounds[1] && v <= bounds[0]+math.MaxUint16; v++ {
			if !values[v] {
				return strconv.FormatFloat(v, 'f', 0, 64), true
			}
		}
		return "", false
	}

	value := "__invalid__"
	for slices.ContainsFunc(enum, func(v any) bool { return fmt.Sprint(v) == value }) {
		value += "_"
	}
	return strconv.Quote(value), true
}

// toFloat converts the numeric values produced when decoding an enum from YAML.
func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

// ConfigTestImports returns the imports that generated config tests need
// in addition to testing and require.
func ConfigTestImports(md *ConfigsMetadata) []string {
	validators := ExtractValidators("config", md.Config)
	for name, def := range ExtractDefs(md) {
		if !IsPrimitiveSchema(def) {
			validators = append(validators, ExtractValidators(name, def)...)
		}
	}
	for _, v := range validators {
		if v.IsOptional && invalidTestSlice(v.Rules.ItemEnum, v.Rules.ItemType) != "" {
			return []string{"go.opentelemetry.io/collector/config/configoptional"}
		}
	}
	return nil
}

func invalidTestValue(fieldType SchemaType) string {
	switch fieldType {
	case StringType:
		return `"__invalid__"`
	case IntType, Int8Type, Int16Type, Int32Type, Int64Type:
		return "-1"
	case Float32Type, Float64Type:
		return "-1.0"
	default:
		return `"__invalid__"`
	}
}
