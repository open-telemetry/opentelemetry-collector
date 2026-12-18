// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal // import "go.opentelemetry.io/collector/cmd/schemagen/internal"

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"reflect"
	"strings"
)

// NotFoundError is returned when a referenced type is not found in the target package.
type NotFoundError struct {
	TypeName    string
	PackageName string
}

func (e *NotFoundError) Error() string {
	if e.PackageName == "" {
		return fmt.Sprintf("reference type %q not found", e.TypeName)
	}
	return fmt.Sprintf("reference type %q not found in package %q", e.TypeName, e.PackageName)
}

func isNotFound(err error) (*NotFoundError, bool) {
	if nf, ok := errors.AsType[*NotFoundError](err); ok {
		return nf, true
	}
	return nil, false
}

type schemaLoader interface {
	Load(cfg *Config, pattern string) (*Schema, error)
}

type parserLoader struct{}

func (parserLoader) Load(cfg *Config, pattern string) (*Schema, error) {
	p := NewParser(cfg)
	p.keepInterfaces = true
	return p.ParsePattern(pattern)
}

type RefResolver struct {
	rootCfg      *Config
	loader       schemaLoader
	packageCache map[string]*Schema
	// defStates tracks which definitions are resolved or being resolved.
	defStates map[defKey]defState
	// pending holds the copies taken from a definition while it was being
	// resolved. They are completed when the definition is done.
	pending map[defKey][]SchemaElement
}

type defKey struct {
	schema *Schema
	name   string
}

type defState int

const (
	defPending defState = iota
	defResolving
	defResolved
)

func NewRefResolver(cfg *Config) *RefResolver {
	return &RefResolver{
		rootCfg:      cfg,
		loader:       parserLoader{},
		packageCache: make(map[string]*Schema),
		defStates:    make(map[defKey]defState),
		pending:      make(map[defKey][]SchemaElement),
	}
}

func (r *RefResolver) Resolve(schema *Schema) (*Schema, error) {
	resolved, err := r.resolveSchema(schema, r.rootCfg, r.rootCfg.Pattern)
	if err != nil {
		return nil, err
	}
	root := breakCycles(&resolved.ObjectSchemaElement, map[uintptr]bool{}).(*ObjectSchemaElement)
	resolved.ObjectSchemaElement = *root
	// In package mode the definitions stay in the output, so they are cut too.
	for name, def := range resolved.Defs {
		resolved.Defs[name] = breakCycles(def, map[uintptr]bool{})
	}
	return resolved, nil
}

// breakCycles returns a copy of element in which a recursive type is cut at
// the point where it would contain itself. Inlined schemas cannot express
// recursion, so the nested occurrence accepts any value.
func breakCycles(element SchemaElement, path map[uintptr]bool) SchemaElement {
	switch e := element.(type) {
	case *ArraySchemaElement:
		self := reflect.ValueOf(e).Pointer()
		if path[self] {
			return CreateSimpleField(SchemaTypeAny, e.Description)
		}
		path[self] = true
		defer delete(path, self)
		c := *e
		if e.Items != nil {
			c.Items = breakCycles(e.Items, path)
		}
		return &c
	case *ObjectSchemaElement:
		self := reflect.ValueOf(e).Pointer()
		if path[self] {
			return CreateSimpleField(SchemaTypeAny, e.Description)
		}
		path[self] = true
		defer delete(path, self)
		c := *e
		var id uintptr
		if e.Properties != nil {
			id = reflect.ValueOf(e.Properties).Pointer()
			if path[id] {
				return CreateSimpleField(SchemaTypeAny, e.Description)
			}
			path[id] = true
			defer delete(path, id)
			c.Properties = make(map[string]SchemaElement, len(e.Properties))
			for name, prop := range e.Properties {
				c.Properties[name] = breakCycles(prop, path)
			}
		}
		if e.AdditionalProperties != nil {
			c.AdditionalProperties = breakCycles(e.AdditionalProperties, path)
		}
		if e.AllOf != nil {
			c.AllOf = make([]SchemaElement, len(e.AllOf))
			for i, a := range e.AllOf {
				c.AllOf[i] = breakCycles(a, path)
			}
		}
		return &c
	}
	return element
}

func (r *RefResolver) resolveSchema(schema *Schema, cfg *Config, pkgName string) (*Schema, error) {
	for defName := range schema.Defs {
		if err := r.resolveDef(schema, defName, cfg, pkgName); err != nil {
			if _, ok := isNotFound(err); ok {
				continue
			}
			return nil, err
		}
	}

	object, err := r.resolveObject(schema, schema.ObjectSchemaElement, cfg, pkgName)
	if err != nil {
		return nil, err
	}
	schema.ObjectSchemaElement = *object

	// if component schema, cleanup Defs as they're already resolved inline
	if cfg.Mode == Component {
		schema.Defs = nil
	}

	return schema, nil
}

// resolveDef resolves the definition defName of schema once. A reference can
// reach a definition before the loop in resolveSchema does, so the definition
// is resolved on demand. Otherwise the caller would copy a definition that
// still holds references, and the output would depend on map iteration order.
func (r *RefResolver) resolveDef(schema *Schema, defName string, cfg *Config, pkgName string) error {
	def, found := schema.Defs[defName]
	if !found {
		return &NotFoundError{TypeName: defName, PackageName: pkgName}
	}
	key := defKey{schema: schema, name: defName}
	if r.defStates[key] != defPending {
		return nil
	}

	r.defStates[key] = defResolving
	resolved, err := r.resolveElement(schema, def, cfg, pkgName)
	r.defStates[key] = defResolved
	copies := r.pending[key]
	delete(r.pending, key)
	if nf, ok := isNotFound(err); ok {
		log.Printf("schemagen: dropping def %q: %v", defName, nf)
		delete(schema.Defs, defName)
		return err
	}
	if err != nil {
		return err
	}
	schema.Defs[defName] = resolved
	for _, c := range copies {
		completeCopy(c, resolved)
	}
	return nil
}

// copyDef returns a copy of the resolved definition defName of schema.
//
// When the definition is still being resolved, the type contains itself. The
// copy is taken anyway and completed when the definition is done, so the result
// does not depend on where the resolution started. breakCycles cuts the cycle
// later.
func (r *RefResolver) copyDef(schema *Schema, defName string, cfg *Config, pkgName string) (SchemaElement, error) {
	if err := r.resolveDef(schema, defName, cfg, pkgName); err != nil {
		return nil, err
	}
	def := schema.Defs[defName]
	key := defKey{schema: schema, name: defName}
	if r.defStates[key] != defResolving {
		return def.clone(), nil
	}
	// The definition names another type, which contains it, as in
	// "type A B" where B has a field of type A. A copy of the reference
	// cannot be completed later, so the copy is taken from B.
	if ref, isRef := def.(*RefSchemaElement); isRef {
		return r.resolveRef(schema, ref, cfg, pkgName)
	}
	c := def.clone()
	r.pending[key] = append(r.pending[key], c)
	return c, nil
}

// completeCopy gives a copy taken from an unresolved definition the resolved
// content of that definition. The annotations of the copy are kept.
func completeCopy(c, resolved SchemaElement) {
	switch e := c.(type) {
	case *ArraySchemaElement:
		if r, ok := resolved.(*ArraySchemaElement); ok {
			e.Items = r.Items
		}
	case *ObjectSchemaElement:
		if r, ok := resolved.(*ObjectSchemaElement); ok {
			e.Properties = r.Properties
			e.AdditionalProperties = r.AdditionalProperties
			e.AllOf = r.AllOf
		}
	}
}

func (r *RefResolver) resolveObject(schema *Schema, object ObjectSchemaElement, cfg *Config, pkgName string) (*ObjectSchemaElement, error) {
	kept := object.AllOf[:0]
	for _, s := range object.AllOf {
		e, err := r.resolveElement(schema, s, cfg, pkgName)
		if nf, ok := isNotFound(err); ok {
			log.Printf("schemagen: dropping allOf entry: %v", nf)
			continue
		}
		if err != nil {
			return nil, err
		}
		kept = append(kept, e)
	}
	object.AllOf = kept
	liftRemain(&object)

	for propName, prop := range object.Properties {
		e, err := r.resolveElement(schema, prop, cfg, pkgName)
		if nf, ok := isNotFound(err); ok {
			log.Printf("schemagen: dropping property %q: %v", propName, nf)
			delete(object.Properties, propName)
			continue
		}
		if err != nil {
			return nil, err
		}
		object.Properties[propName] = e
	}

	if object.AdditionalProperties != nil {
		a, err := r.resolveElement(schema, object.AdditionalProperties, cfg, pkgName)
		if nf, ok := isNotFound(err); ok {
			log.Printf("schemagen: dropping additionalProperties: %v", nf)
		} else if err != nil {
			return nil, err
		}

		object.AdditionalProperties = a
	}

	if object.remainRef != nil {
		if err := r.resolveRemain(schema, &object, cfg, pkgName); err != nil {
			return nil, err
		}
	}

	return &object, nil
}

// resolveRemain sets the additional properties of an object whose ",remain"
// field has a named type of another package: they are the values of that map
// type. When the type is not a map or is not found, any value is accepted.
func (r *RefResolver) resolveRemain(schema *Schema, object *ObjectSchemaElement, cfg *Config, pkgName string) error {
	ref := object.remainRef
	object.remainRef = nil
	resolved, err := r.resolveRef(schema, ref, cfg, pkgName)
	if nf, ok := isNotFound(err); ok {
		log.Printf("schemagen: remain field accepts any value: %v", nf)
		return nil
	}
	if err != nil {
		return err
	}
	if m, isMap := resolved.(*ObjectSchemaElement); isMap && m.AdditionalProperties != nil {
		object.AdditionalProperties = m.AdditionalProperties
	}
	return nil
}

// liftRemain handles a squashed embedded struct that has a ",remain" field.
// Inside allOf, its additionalProperties would reject the properties of the
// enclosing struct, which mapstructure accepts. So the object entries of allOf
// are merged into the enclosing object, as mapstructure does with a squashed
// struct, and the enclosing object takes the additional properties. A remain
// field of the enclosing struct itself has precedence.
func liftRemain(object *ObjectSchemaElement) {
	var values SchemaElement
	var find func(entries []SchemaElement)
	find = func(entries []SchemaElement) {
		for _, e := range entries {
			o, ok := e.(*ObjectSchemaElement)
			if !ok {
				continue
			}
			if values == nil {
				values = o.AdditionalProperties
			}
			find(o.AllOf)
		}
	}
	find(object.AllOf)
	if values == nil {
		return
	}

	props := make(map[string]SchemaElement, len(object.Properties))
	maps.Copy(props, object.Properties)
	var rest []SchemaElement
	var merge func(entries []SchemaElement)
	merge = func(entries []SchemaElement) {
		for _, e := range entries {
			o, ok := e.(*ObjectSchemaElement)
			if !ok {
				rest = append(rest, e)
				continue
			}
			for name, prop := range o.Properties {
				if _, exists := props[name]; !exists {
					props[name] = prop
				}
			}
			merge(o.AllOf)
		}
	}
	merge(object.AllOf)
	object.Properties = props
	object.AllOf = rest
	if object.AdditionalProperties == nil {
		object.AdditionalProperties = values
	}
}

func (r *RefResolver) resolveElement(schema *Schema, element SchemaElement, config *Config, parentPkg string) (SchemaElement, error) {
	switch e := element.(type) {
	case *ObjectSchemaElement:
		return r.resolveObject(schema, *e, config, parentPkg)
	case *ArraySchemaElement:
		resolvedItems, err := r.resolveElement(schema, e.Items, config, parentPkg)
		if err != nil {
			return nil, err // propagate NotFoundError so parent drops the array
		}
		e.Items = resolvedItems
		return element, nil
	case *RefSchemaElement:
		return r.resolveRef(schema, e, config, parentPkg)
	}

	return element, nil
}

func (r *RefResolver) resolveRef(schema *Schema, refObj *RefSchemaElement, config *Config, parentPkg string) (SchemaElement, error) {
	ref := NewRef(refObj.Ref, parentPkg, config)
	cfg := config.Fork(Package, ref.namespace)

	var typeSchema SchemaElement

	if ref.packageName == "" {
		if _, isLocal := schema.Defs[refObj.Ref]; !isLocal {
			return nil, &NotFoundError{TypeName: ref.typeName, PackageName: ref.packageName}
		}
		def, err := r.copyDef(schema, refObj.Ref, config, parentPkg)
		if err != nil {
			return nil, err
		}
		typeSchema = def
	} else {
		innerSchema, cached := r.packageCache[ref.packageName]
		if !cached {
			parsed, err := r.loader.Load(cfg, ref.packageName)
			if err != nil {
				return nil, fmt.Errorf("failed to load ref schema %q: %w", refObj.Ref, err)
			}
			// Register before recursing so cyclic refs short-circuit here.
			r.packageCache[ref.packageName] = parsed
			innerSchema = parsed
			if _, err := r.resolveSchema(parsed, cfg, ref.packageName); err != nil {
				return nil, err
			}
		}

		def, err := r.copyDef(innerSchema, ref.typeName, cfg, ref.packageName)
		if err != nil {
			return nil, err
		}
		typeSchema = def
	}
	// copy custom annotations from original element
	base := refObj.BaseSchemaElement
	typeSchema.setOptional(base.IsOptional)
	typeSchema.setIsPointer(base.IsPointer)
	typeSchema.setDescription(base.Description)

	return typeSchema, nil
}

type Ref struct {
	typeName    string
	packageName string
	namespace   string
}

func NewRef(refPath, parentPkg string, cfg *Config) *Ref {
	i := strings.LastIndex(refPath, ".")
	if i == -1 {
		return &Ref{typeName: refPath}
	}
	packageName := refPath[:i]
	typeName := refPath[i+1:]

	// resolve local packages
	switch {
	case strings.HasPrefix(packageName, "/"):
		packageName = cfg.Namespace + packageName
	case strings.HasPrefix(packageName, "./"):
		if parentPkg != "" {
			packageName = parentPkg + "/" + strings.TrimPrefix(packageName, "./")
		}
		// otherwise keep it as relative path, it will be resolved by packages.Load
	}

	// find out namespace
	namespace := ""
	for _, ns := range cfg.AllowedRefs {
		if strings.HasPrefix(packageName, ns) {
			namespace = ns
			break
		}
	}

	return &Ref{typeName: typeName, packageName: packageName, namespace: namespace}
}
