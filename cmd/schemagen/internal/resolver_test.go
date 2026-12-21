// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRef(t *testing.T) {
	baseCfg := &Config{
		Namespace:   "github.com/open-telemetry/opentelemetry-collector-contrib",
		AllowedRefs: []string{"github.com/open-telemetry/opentelemetry-collector-contrib"},
	}

	tests := []struct {
		name      string
		path      string
		parentPkg string
		cfg       *Config
		expected  Ref
	}{
		{
			name:     "no dot — bare type name",
			path:     "MyType",
			cfg:      baseCfg,
			expected: Ref{typeName: "MyType"},
		},
		{
			name:     "absolute external package",
			path:     "github.com/some/pkg.SomeType",
			cfg:      baseCfg,
			expected: Ref{typeName: "SomeType", packageName: "github.com/some/pkg"},
		},
		{
			name:      "absolute-local path resolved via namespace",
			path:      "/receiver/fooreceiver.Config",
			parentPkg: "",
			cfg:       baseCfg,
			expected: Ref{
				typeName:    "Config",
				packageName: "github.com/open-telemetry/opentelemetry-collector-contrib/receiver/fooreceiver",
				namespace:   "github.com/open-telemetry/opentelemetry-collector-contrib",
			},
		},
		{
			name:      "relative path with parentPkg",
			path:      "./subpkg.Config",
			parentPkg: "github.com/open-telemetry/opentelemetry-collector-contrib/receiver/fooreceiver",
			cfg:       baseCfg,
			expected: Ref{
				typeName:    "Config",
				packageName: "github.com/open-telemetry/opentelemetry-collector-contrib/receiver/fooreceiver/subpkg",
				namespace:   "github.com/open-telemetry/opentelemetry-collector-contrib",
			},
		},
		{
			name:      "relative path without parentPkg kept as-is",
			path:      "./subpkg.Config",
			parentPkg: "",
			cfg:       baseCfg,
			expected: Ref{
				typeName:    "Config",
				packageName: "./subpkg",
			},
		},
		{
			name: "allowed ref sets namespace",
			path: "github.com/open-telemetry/opentelemetry-collector-contrib/internal/shared.Type",
			cfg:  baseCfg,
			expected: Ref{
				typeName:    "Type",
				packageName: "github.com/open-telemetry/opentelemetry-collector-contrib/internal/shared",
				namespace:   "github.com/open-telemetry/opentelemetry-collector-contrib",
			},
		},
		{
			name: "package not in allowed refs — no namespace",
			path: "github.com/external/lib.Type",
			cfg:  baseCfg,
			expected: Ref{
				typeName:    "Type",
				packageName: "github.com/external/lib",
			},
		},
		{
			name: "multiple allowed refs — first prefix wins",
			path: "github.com/open-telemetry/opentelemetry-collector-contrib/pkg/foo.Bar",
			cfg: &Config{
				Namespace: "github.com/open-telemetry/opentelemetry-collector-contrib",
				AllowedRefs: []string{
					"github.com/open-telemetry/opentelemetry-collector-contrib/pkg",
					"github.com/open-telemetry/opentelemetry-collector-contrib",
				},
			},
			expected: Ref{
				typeName:    "Bar",
				packageName: "github.com/open-telemetry/opentelemetry-collector-contrib/pkg/foo",
				namespace:   "github.com/open-telemetry/opentelemetry-collector-contrib/pkg",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NewRef(tt.path, tt.parentPkg, tt.cfg)
			assert.Equal(t, tt.expected, *got)
		})
	}
}

// stubLoader is a schemaLoader that returns pre-built schemas by package name.
type stubLoader struct {
	schemas map[string]*Schema
}

func (s *stubLoader) Load(_ *Config, pattern string) (*Schema, error) {
	if sc, ok := s.schemas[pattern]; ok {
		return sc, nil
	}
	return nil, errors.New("stub: unknown package " + pattern)
}

func resolverWithStub(cfg *Config, schemas map[string]*Schema) *RefResolver {
	r := NewRefResolver(cfg)
	r.loader = &stubLoader{schemas: schemas}
	return r
}

func TestResolveLocalRef(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	root := CreateSchema()
	inner := CreateObjectField("")
	inner.AddProperty("host", CreateSimpleField(SchemaTypeString, ""))
	root.Defs["inner_type"] = inner
	root.AddProperty("nested", CreateRefField("inner_type", ""))

	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)

	// Defs should be cleared in component mode after resolution
	assert.Nil(t, got.Defs)
	// The ref should have been replaced by the actual object
	resolved, ok := got.Properties["nested"].(*ObjectSchemaElement)
	require.True(t, ok)
	assert.Contains(t, resolved.Properties, "host")
}

func TestResolveExternalRef(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	extSchema := CreateSchema()
	extObj := CreateObjectField("")
	extObj.AddProperty("port", CreateSimpleField(SchemaTypeInteger, ""))
	extSchema.Defs["ServerConfig"] = extObj

	root := CreateSchema()
	root.AddProperty("server", CreateRefField("example.com/mod/sub.ServerConfig", ""))

	got, err := resolverWithStub(cfg, map[string]*Schema{
		"example.com/mod/sub": extSchema,
	}).Resolve(root)
	require.NoError(t, err)

	resolved, ok := got.Properties["server"].(*ObjectSchemaElement)
	require.True(t, ok)
	assert.Contains(t, resolved.Properties, "port")
}

func TestResolvePreservesAnnotations(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	root := CreateSchema()
	inner := CreateObjectField("")
	inner.AddProperty("x", CreateSimpleField(SchemaTypeString, ""))
	root.Defs["inner_type"] = inner

	ref := CreateRefField("inner_type", "original description")
	ref.IsOptional = true
	ref.IsPointer = true
	root.AddProperty("field", ref)

	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)

	resolved := got.Properties["field"]
	assert.Equal(t, "original description", resolved.(*ObjectSchemaElement).Description)
	assert.True(t, resolved.(*ObjectSchemaElement).IsOptional)
	assert.True(t, resolved.(*ObjectSchemaElement).IsPointer)
}

func TestResolveLocalRefDoesNotShareAnnotationsBetweenOccurrences(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	root := CreateSchema()
	inner := CreateObjectField("")
	inner.AddProperty("x", CreateSimpleField(SchemaTypeString, ""))
	root.Defs["inner_type"] = inner

	first := CreateRefField("inner_type", "first description")
	first.IsOptional = true
	root.AddProperty("first", first)

	second := CreateRefField("inner_type", "second description")
	second.IsPointer = true
	root.AddProperty("second", second)

	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)

	firstResolved, ok := got.Properties["first"].(*ObjectSchemaElement)
	require.True(t, ok)
	secondResolved, ok := got.Properties["second"].(*ObjectSchemaElement)
	require.True(t, ok)

	assert.Equal(t, "first description", firstResolved.Description)
	assert.True(t, firstResolved.IsOptional)
	assert.False(t, firstResolved.IsPointer)

	assert.Equal(t, "second description", secondResolved.Description)
	assert.False(t, secondResolved.IsOptional)
	assert.True(t, secondResolved.IsPointer)

	assert.NotSame(t, firstResolved, secondResolved)
}

func TestResolveExternalRefDoesNotShareAnnotationsBetweenOccurrences(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	extSchema := CreateSchema()
	extObj := CreateObjectField("")
	extObj.AddProperty("port", CreateSimpleField(SchemaTypeInteger, ""))
	extSchema.Defs["ServerConfig"] = extObj

	root := CreateSchema()

	first := CreateRefField("example.com/mod/sub.ServerConfig", "first description")
	first.IsOptional = true
	root.AddProperty("first", first)

	second := CreateRefField("example.com/mod/sub.ServerConfig", "second description")
	second.IsPointer = true
	root.AddProperty("second", second)

	got, err := resolverWithStub(cfg, map[string]*Schema{
		"example.com/mod/sub": extSchema,
	}).Resolve(root)
	require.NoError(t, err)

	firstResolved, ok := got.Properties["first"].(*ObjectSchemaElement)
	require.True(t, ok)
	secondResolved, ok := got.Properties["second"].(*ObjectSchemaElement)
	require.True(t, ok)

	assert.Equal(t, "first description", firstResolved.Description)
	assert.True(t, firstResolved.IsOptional)
	assert.False(t, firstResolved.IsPointer)

	assert.Equal(t, "second description", secondResolved.Description)
	assert.False(t, secondResolved.IsOptional)
	assert.True(t, secondResolved.IsPointer)

	assert.NotSame(t, firstResolved, secondResolved)
}

func TestNotFoundError(t *testing.T) {
	assert.Equal(t, `reference type "Foo" not found`, (&NotFoundError{TypeName: "Foo"}).Error())
	assert.Equal(t, `reference type "Foo" not found in package "a/b"`, (&NotFoundError{TypeName: "Foo", PackageName: "a/b"}).Error())
}

func TestResolveExternalRefNotFoundDropsProperty(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	extSchema := CreateSchema()
	extObj := CreateObjectField("")
	extObj.AddProperty("port", CreateSimpleField(SchemaTypeInteger, ""))
	extSchema.Defs["GoodType"] = extObj

	root := CreateSchema()
	root.AddProperty("good", CreateRefField("example.com/mod/sub.GoodType", ""))
	root.AddProperty("bad", CreateRefField("example.com/mod/sub.Missing", ""))

	got, err := resolverWithStub(cfg, map[string]*Schema{
		"example.com/mod/sub": extSchema,
	}).Resolve(root)
	require.NoError(t, err)
	assert.Contains(t, got.Properties, "good")
	assert.NotContains(t, got.Properties, "bad")
}

func TestResolveNotFoundDropsAllOfEntry(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	extSchema := CreateSchema()
	extSchema.Defs["Good"] = CreateObjectField("")

	root := CreateSchema()
	good := CreateRefField("example.com/mod/sub.Good", "")
	bad := CreateRefField("example.com/mod/sub.Missing", "")
	root.AllOf = []SchemaElement{good, bad}

	got, err := resolverWithStub(cfg, map[string]*Schema{
		"example.com/mod/sub": extSchema,
	}).Resolve(root)
	require.NoError(t, err)
	assert.Len(t, got.AllOf, 1)
}

func TestResolveNotFoundDropsAdditionalProperties(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	extSchema := CreateSchema() // no Defs

	root := CreateSchema()
	root.AdditionalProperties = CreateRefField("example.com/mod/sub.Missing", "")

	got, err := resolverWithStub(cfg, map[string]*Schema{
		"example.com/mod/sub": extSchema,
	}).Resolve(root)
	require.NoError(t, err)
	assert.Nil(t, got.AdditionalProperties)
}

func TestResolveNotFoundDropsArrayProperty(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	extSchema := CreateSchema() // no Defs

	root := CreateSchema()
	root.AddProperty("items", CreateArrayField(CreateRefField("example.com/mod/sub.Missing", ""), ""))

	got, err := resolverWithStub(cfg, map[string]*Schema{
		"example.com/mod/sub": extSchema,
	}).Resolve(root)
	require.NoError(t, err)
	assert.NotContains(t, got.Properties, "items")
}

func TestResolveLoaderError(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	root := CreateSchema()
	root.AddProperty("x", CreateRefField("example.com/mod/missing.Type", ""))

	_, err := resolverWithStub(cfg, map[string]*Schema{}).Resolve(root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load ref schema")
	assert.Contains(t, err.Error(), "example.com/mod/missing")
}

func TestResolveLocalRefNotFoundDropsProperty(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	root := CreateSchema()
	// "unknown_type" is not registered in Defs
	root.AddProperty("bad", CreateRefField("unknown_type", ""))

	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)
	assert.NotContains(t, got.Properties, "bad")
}

func TestResolveArrayRef(t *testing.T) {
	cfg := &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}}

	root := CreateSchema()
	inner := CreateObjectField("")
	inner.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))
	root.Defs["item"] = inner
	root.AddProperty("items", CreateArrayField(CreateRefField("item", ""), ""))

	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)

	arr, ok := got.Properties["items"].(*ArraySchemaElement)
	require.True(t, ok)
	itemObj, ok := arr.Items.(*ObjectSchemaElement)
	require.True(t, ok)
	assert.Contains(t, itemObj.Properties, "name")
}

func isAny(e SchemaElement) bool {
	f, ok := e.(*FieldSchemaElement)
	return ok && f.ElementType == SchemaTypeAny
}

func localCfg() *Config {
	return &Config{Mode: Component, Namespace: "example.com/mod", AllowedRefs: []string{"example.com/mod"}, ResolveRefs: true}
}

func TestResolveBreaksDirectCycle(t *testing.T) {
	root := CreateSchema()
	node := CreateObjectField("")
	node.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))
	node.AddProperty("child", CreateRefField("node", ""))
	root.Defs["node"] = node
	root.AddProperty("tree", CreateRefField("node", ""))

	got, err := resolverWithStub(localCfg(), nil).Resolve(root)
	require.NoError(t, err)

	_, err = got.ToJSON()
	require.NoError(t, err)

	tree, ok := got.Properties["tree"].(*ObjectSchemaElement)
	require.True(t, ok)
	assert.Contains(t, tree.Properties, "name")
	assert.True(t, isAny(tree.Properties["child"]), "nested occurrence should be any, got %T", tree.Properties["child"])
}

func TestResolveBreaksCycleThroughSlice(t *testing.T) {
	root := CreateSchema()
	node := CreateObjectField("")
	node.AddProperty("children", CreateArrayField(CreateRefField("node", ""), ""))
	root.Defs["node"] = node
	root.AddProperty("tree", CreateRefField("node", ""))

	got, err := resolverWithStub(localCfg(), nil).Resolve(root)
	require.NoError(t, err)

	_, err = got.ToJSON()
	require.NoError(t, err)

	tree := got.Properties["tree"].(*ObjectSchemaElement)
	children, ok := tree.Properties["children"].(*ArraySchemaElement)
	require.True(t, ok)
	assert.True(t, isAny(children.Items), "nested occurrence should be any, got %T", children.Items)
}

func TestResolveBreaksCycleThroughMap(t *testing.T) {
	root := CreateSchema()
	node := CreateObjectField("")
	node.AddProperty("children", CreateMapField(CreateRefField("node", ""), ""))
	root.Defs["node"] = node
	root.AddProperty("tree", CreateRefField("node", ""))

	got, err := resolverWithStub(localCfg(), nil).Resolve(root)
	require.NoError(t, err)

	_, err = got.ToJSON()
	require.NoError(t, err)

	tree := got.Properties["tree"].(*ObjectSchemaElement)
	children, ok := tree.Properties["children"].(*ObjectSchemaElement)
	require.True(t, ok)
	assert.True(t, isAny(children.AdditionalProperties), "nested occurrence should be any, got %T", children.AdditionalProperties)
}

func TestResolveBreaksCycleThroughNestedStruct(t *testing.T) {
	root := CreateSchema()
	a := CreateObjectField("")
	a.AddProperty("b", CreateRefField("b", ""))
	b := CreateObjectField("")
	b.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))
	b.AddProperty("a", CreateRefField("a", ""))
	root.Defs["a"] = a
	root.Defs["b"] = b
	root.AddProperty("a", CreateRefField("a", ""))

	got, err := resolverWithStub(localCfg(), nil).Resolve(root)
	require.NoError(t, err)

	_, err = got.ToJSON()
	require.NoError(t, err)

	resolvedA := got.Properties["a"].(*ObjectSchemaElement)
	resolvedB := resolvedA.Properties["b"].(*ObjectSchemaElement)
	assert.Contains(t, resolvedB.Properties, "name")
	assert.True(t, isAny(resolvedB.Properties["a"]), "nested occurrence should be any, got %T", resolvedB.Properties["a"])
}

func TestResolveBreaksCycleInPackageDefs(t *testing.T) {
	root := CreateSchema()
	node := CreateObjectField("")
	node.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))
	node.AddProperty("child", CreateRefField("node", ""))
	node.AddProperty("children", CreateArrayField(CreateRefField("node", ""), ""))
	root.Defs["node"] = node

	cfg := localCfg()
	cfg.Mode = Package
	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)

	_, err = got.ToJSON()
	require.NoError(t, err)
	_, err = got.ToYAML()
	require.NoError(t, err)

	// The definition stays in the output, so the nested occurrence refers to it.
	resolved, ok := got.Defs["node"].(*ObjectSchemaElement)
	require.True(t, ok)
	assert.Contains(t, resolved.Properties, "name")
	assert.True(t, isRefTo(resolved.Properties["child"], "node"), "nested occurrence should refer to node, got %#v", resolved.Properties["child"])
	children, ok := resolved.Properties["children"].(*ArraySchemaElement)
	require.True(t, ok)
	assert.True(t, isRefTo(children.Items, "node"), "nested occurrence should refer to node, got %#v", children.Items)
}

func isRefTo(e SchemaElement, name string) bool {
	r, ok := e.(*RefSchemaElement)
	return ok && r.Ref == name
}

// In package mode a recursion through another definition, a named slice or a
// named map type is a reference to the definition that contains itself.
func TestResolveRefersToRecursiveDefsInPackageMode(t *testing.T) {
	root := CreateSchema()
	a := CreateObjectField("")
	a.AddProperty("b", CreateRefField("b", ""))
	b := CreateObjectField("")
	b.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))
	b.AddProperty("a", CreateRefField("a", ""))
	root.Defs["a"] = a
	root.Defs["b"] = b
	root.Defs["tree"] = CreateArrayField(CreateRefField("tree", ""), "")
	root.Defs["dict"] = CreateMapField(CreateRefField("dict", ""), "")

	cfg := localCfg()
	cfg.Mode = Package
	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)
	_, err = got.ToYAML()
	require.NoError(t, err)

	// The first level is inlined, the recursion refers to the definition.
	resolvedA := got.Defs["a"].(*ObjectSchemaElement)
	resolvedB := resolvedA.Properties["b"].(*ObjectSchemaElement)
	assert.Contains(t, resolvedB.Properties, "name")
	assert.True(t, isRefTo(resolvedB.Properties["a"], "a"), "got %#v", resolvedB.Properties["a"])

	tree := got.Defs["tree"].(*ArraySchemaElement)
	assert.True(t, isRefTo(tree.Items, "tree"), "got %#v", tree.Items)
	dict := got.Defs["dict"].(*ObjectSchemaElement)
	assert.True(t, isRefTo(dict.AdditionalProperties, "dict"), "got %#v", dict.AdditionalProperties)
}

func TestBreakCyclesSelfReferencingElements(t *testing.T) {
	// An array that is its own item.
	arr := CreateArrayField(nil, "list")
	arr.Items = arr
	gotArr, ok := breakCycles(arr, nil).(*ArraySchemaElement)
	require.True(t, ok)
	assert.True(t, isAny(gotArr.Items), "nested occurrence should be any, got %T", gotArr.Items)

	// An object with no properties that is its own value type.
	obj := CreateMapField(nil, "dict")
	obj.AdditionalProperties = obj
	gotObj, ok := breakCycles(obj, nil).(*ObjectSchemaElement)
	require.True(t, ok)
	assert.True(t, isAny(gotObj.AdditionalProperties), "nested occurrence should be any, got %T", gotObj.AdditionalProperties)
}

func TestResolveDropsDefWithMissingRef(t *testing.T) {
	root := CreateSchema()
	broken := CreateArrayField(CreateRefField("missing", ""), "")
	root.Defs["broken"] = broken
	root.AddProperty("list", CreateRefField("broken", ""))
	root.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))

	cfg := localCfg()
	cfg.Mode = Package
	got, err := resolverWithStub(cfg, nil).Resolve(root)
	require.NoError(t, err)

	// The definition cannot be resolved, so it is dropped together with the
	// property that refers to it.
	assert.NotContains(t, got.Defs, "broken")
	assert.NotContains(t, got.Properties, "list")
	assert.Contains(t, got.Properties, "name")
}

func TestCompleteCopyKeepsAnnotations(t *testing.T) {
	item := CreateSimpleField(SchemaTypeString, "")
	arr := CreateArrayField(CreateRefField("item", ""), "copy")
	completeCopy(arr, CreateArrayField(item, "definition"))
	assert.Same(t, item, arr.Items)
	assert.Equal(t, "copy", arr.Description)

	value := CreateSimpleField(SchemaTypeInteger, "")
	obj := CreateMapField(CreateRefField("value", ""), "copy")
	completeCopy(obj, CreateMapField(value, "definition"))
	assert.Same(t, value, obj.AdditionalProperties)
	assert.Equal(t, "copy", obj.Description)

	// A copy of another kind is left alone.
	completeCopy(arr, obj)
	assert.Same(t, item, arr.Items)
}

func TestResolveDefLoadErrorIsReturned(t *testing.T) {
	root := CreateSchema()
	root.Defs["outer"] = CreateArrayField(CreateRefField("example.com/mod/other.Thing", ""), "")

	_, err := resolverWithStub(localCfg(), nil).Resolve(root)
	require.ErrorContains(t, err, "failed to load ref schema")
}

// A definition that names another type, which contains it: "type Alias Node"
// where Node has a field of type Alias.
func TestResolveCycleThroughAliasDef(t *testing.T) {
	root := CreateSchema()
	node := CreateObjectField("")
	node.AddProperty("name", CreateSimpleField(SchemaTypeString, ""))
	node.AddProperty("child", CreateRefField("alias", ""))
	root.Defs["node"] = node
	root.Defs["alias"] = CreateRefField("node", "")
	root.AddProperty("tree", CreateRefField("alias", ""))

	r := resolverWithStub(localCfg(), nil)
	// Resolve the alias first, so the copy is taken while it is a reference.
	require.NoError(t, r.resolveDef(root, "alias", localCfg(), ""))
	got, err := r.Resolve(root)
	require.NoError(t, err)

	raw, err := got.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "$ref")

	tree, ok := got.Properties["tree"].(*ObjectSchemaElement)
	require.True(t, ok)
	assert.Contains(t, tree.Properties, "name")
	// The nested occurrence is cut by breakCycles, not left as a reference.
	assert.True(t, isAny(tree.Properties["child"]), "nested occurrence should be any, got %T", tree.Properties["child"])
}

func TestLiftRemainKeepsOwnRemainAndNonObjectEntries(t *testing.T) {
	inner := CreateObjectField("")
	inner.AddProperty("b", CreateSimpleField(SchemaTypeString, ""))
	squashed := CreateMapField(CreateSimpleField(SchemaTypeInteger, ""), "")
	squashed.AddProperty("a", CreateSimpleField(SchemaTypeString, ""))
	squashed.AllOf = []SchemaElement{inner}
	other := CreateSimpleField(SchemaTypeString, "")

	own := CreateSimpleField(SchemaTypeBoolean, "")
	object := CreateMapField(own, "")
	object.AllOf = []SchemaElement{squashed, other}
	liftRemain(object)

	assert.Equal(t, []SchemaElement{other}, object.AllOf)
	assert.ElementsMatch(t, []string{"a", "b"}, slices.Collect(maps.Keys(object.Properties)))
	assert.Same(t, own, object.AdditionalProperties)
}
