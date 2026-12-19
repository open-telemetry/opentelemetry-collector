// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pprofile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zeroTablesJSON holds the zero entry of every dictionary table except the
// string and attribute tables, which tests define themselves.
const zeroTablesJSON = `"mappingTable":[{}],"locationTable":[{}],"functionTable":[{}],"linkTable":[{}],"stackTable":[{}]`

func TestJSONUnmarshalerDisallowUnknownFields(t *testing.T) {
	input := []byte(`{"resourceProfiles":[],"dictionary":{` + zeroTablesJSON + `,"stringTable":[""],"attributeTable":[{}]},"unexpected":"value"}`)

	t.Run("default ignores unknown fields", func(t *testing.T) {
		u := &JSONUnmarshaler{}
		pd, err := u.UnmarshalProfiles(input)
		require.NoError(t, err)
		assert.Equal(t, 0, pd.ResourceProfiles().Len())
	})

	t.Run("strict mode errors on unknown fields", func(t *testing.T) {
		u := &JSONUnmarshaler{DisallowUnknownFields: true}
		_, err := u.UnmarshalProfiles(input)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unknown field "unexpected"`)
	})

	t.Run("strict mode errors on nested unknown fields", func(t *testing.T) {
		nested := []byte(`{"resourceProfiles":[{"resource":{},"unexpected":"value"}]}`)
		u := &JSONUnmarshaler{DisallowUnknownFields: true}
		_, err := u.UnmarshalProfiles(nested)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unknown field "unexpected"`)
	})

	t.Run("strict mode accepts valid OTLP JSON", func(t *testing.T) {
		valid := []byte(`{"resourceProfiles":[{"resource":{}}],"dictionary":{` + zeroTablesJSON + `,"stringTable":[""],"attributeTable":[{}]}}`)
		u := &JSONUnmarshaler{DisallowUnknownFields: true}
		pd, err := u.UnmarshalProfiles(valid)
		require.NoError(t, err)
		assert.Equal(t, 1, pd.ResourceProfiles().Len())
	})

	t.Run("strict mode reports only the first unknown field", func(t *testing.T) {
		multi := []byte(`{"unexpected1":"a","unexpected2":"b"}`)
		u := &JSONUnmarshaler{DisallowUnknownFields: true}
		_, err := u.UnmarshalProfiles(multi)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unknown field "unexpected1"`)
		assert.NotContains(t, err.Error(), `unknown field "unexpected2"`)
	})
}

func TestJSONUnmarshalerRejectsDanglingSampleIndices(t *testing.T) {
	// Every table holds the zero entry and nothing else, so index 1 is dangling.
	const payload = `{"resourceProfiles":[{"scopeProfiles":[{"profiles":[{"samples":[{"stackIndex":1,"linkIndex":1,"attributeIndices":[1]}]}]}]}],
"dictionary":{"stringTable":[""],"mappingTable":[{}],"functionTable":[{}],"locationTable":[{}],"stackTable":[{}],"linkTable":[{}],"attributeTable":[{}]}}`
	_, err := (&JSONUnmarshaler{}).UnmarshalProfiles([]byte(payload))
	require.ErrorContains(t, err, "out of bounds")
}

func TestJSONUnmarshalerAttributeTableStringValuesSurviveMerge(t *testing.T) {
	payload := func(service, value string) []byte {
		return []byte(`{"resourceProfiles":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"` + service + `"}}]},"scopeProfiles":[{"profiles":[{"samples":[{"attributeIndices":[1]}]}]}]}],
"dictionary":{` + zeroTablesJSON + `,"stringTable":["","k","` + value + `"],"attributeTable":[{},{"keyStrindex":1,"value":{"stringValueStrindex":2}}]}}`)
	}
	attributeValue := func(p Profiles, resource int) string {
		idx := p.ResourceProfiles().At(resource).ScopeProfiles().At(0).Profiles().At(0).Samples().At(0).AttributeIndices().At(0)
		return p.Dictionary().AttributeTable().At(int(idx)).Value().Str()
	}

	u := &JSONUnmarshaler{}
	dest, err := u.UnmarshalProfiles(payload("a", "value-a"))
	require.NoError(t, err)
	src, err := u.UnmarshalProfiles(payload("b", "value-b"))
	require.NoError(t, err)
	require.NoError(t, src.MergeTo(dest))

	// The merged-in profiles are appended after the destination's own.
	assert.Equal(t, "value-a", attributeValue(dest, 0))
	assert.Equal(t, "value-b", attributeValue(dest, 1))

	_, err = u.UnmarshalProfiles([]byte(`{"dictionary":{` + zeroTablesJSON + `,"stringTable":[""],"attributeTable":[{},{"value":{"stringValueStrindex":2}}]}}`))
	require.ErrorContains(t, err, "invalid string_value_strindex")
}

func TestJSONUnmarshalerNestedAttributeTableStringValuesSurviveMerge(t *testing.T) {
	const first = `{"resourceProfiles":[{"scopeProfiles":[{"profiles":[{}]}]}],"dictionary":{` + zeroTablesJSON + `,"stringTable":["","cpu","nanoseconds"],"attributeTable":[{}]}}`
	const second = `{"resourceProfiles":[{"scopeProfiles":[{"profiles":[{"attributeIndices":[1]}]}]}],
"dictionary":{` + zeroTablesJSON + `,"stringTable":["","probe"],"attributeTable":[{},{"keyStrindex":1,"value":{"arrayValue":{"values":[{"stringValueStrindex":1}]}}}]}}`

	u := &JSONUnmarshaler{}
	dest, err := u.UnmarshalProfiles([]byte(first))
	require.NoError(t, err)
	src, err := u.UnmarshalProfiles([]byte(second))
	require.NoError(t, err)
	require.NoError(t, src.MergeTo(dest))

	idx := dest.ResourceProfiles().At(1).ScopeProfiles().At(0).Profiles().At(0).AttributeIndices().At(0)
	attr := dest.Dictionary().AttributeTable().At(int(idx))
	assert.Equal(t, "probe", attr.Value().Slice().At(0).Str())
}
