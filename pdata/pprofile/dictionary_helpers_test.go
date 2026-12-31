// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pprofile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pdata/internal"
	"go.opentelemetry.io/collector/pdata/internal/json"
	"go.opentelemetry.io/collector/pdata/internal/metadata"
)

// appendZeroEntries adds the zero entry of every dictionary table, which every
// request must carry.
func appendZeroEntries(dict ProfilesDictionary) {
	dict.StringTable().Append("")
	dict.AttributeTable().AppendEmpty()
	dict.MappingTable().AppendEmpty()
	dict.LocationTable().AppendEmpty()
	dict.FunctionTable().AppendEmpty()
	dict.LinkTable().AppendEmpty()
	dict.StackTable().AppendEmpty()
}

// newZeroDictionary returns a dictionary holding only the zero entry of every table.
func newZeroDictionary() internal.ProfilesDictionary {
	return internal.ProfilesDictionary{
		MappingTable:   []*internal.Mapping{{}},
		LocationTable:  []*internal.Location{{}},
		FunctionTable:  []*internal.Function{{}},
		LinkTable:      []*internal.Link{{}},
		StringTable:    []string{""},
		AttributeTable: []*internal.KeyValueAndUnit{{}},
		StackTable:     []*internal.Stack{{}},
	}
}

func TestResolveProfilesReferencesEmpty(t *testing.T) {
	profiles := NewProfiles()
	appendZeroEntries(profiles.Dictionary())
	// Should not panic on empty profiles
	require.NoError(t, resolveProfilesReferences(profiles))
	assert.Equal(t, 0, profiles.ResourceProfiles().Len())
}

func TestResolveProfilesReferencesWithInlineKey(t *testing.T) {
	profiles := NewProfiles()
	appendZeroEntries(profiles.Dictionary()) // index 0 is the required sentinel, not a key reference

	attrs := profiles.ResourceProfiles().AppendEmpty().Resource().Attributes()
	attrs.PutStr("service.name", "checkout")

	kvs := internal.GetMapOrig(internal.MapWrapper(attrs))
	require.Len(t, *kvs, 1)
	require.Zero(t, (*kvs)[0].KeyStrindex)

	require.NoError(t, resolveProfilesReferences(profiles))

	assert.Equal(t, "service.name", (*kvs)[0].Key,
		"an unset key_strindex must not replace an inline key with string_table[0]")
}

func TestResolveProfilesReferencesWithKeyRef(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	appendZeroEntries(dict) // index 0
	dict.StringTable().Append("test-key")
	dict.StringTable().Append("test-value")

	rp := profiles.ResourceProfiles().AppendEmpty()
	attrs := rp.Resource().Attributes()

	// Manually create a KeyValue with key_ref
	mapOrig := internal.GetMapOrig(internal.MapWrapper(attrs))
	*mapOrig = append(*mapOrig, internal.KeyValue{
		KeyStrindex: 1, // references "test-key"
		Value: internal.AnyValue{
			Value: &internal.AnyValue_StringValueStrindex{
				StringValueStrindex: 2, // references "test-value"
			},
		},
	})

	require.NoError(t, resolveProfilesReferences(profiles))

	// Verify key_ref was resolved
	kv := &(*mapOrig)[0]
	assert.Equal(t, "test-key", kv.Key)

	// Verify string_value_ref was resolved
	strVal, ok := kv.Value.Value.(*internal.AnyValue_StringValue)
	assert.True(t, ok)
	assert.Equal(t, "test-value", strVal.StringValue)
}

func TestResolveProfilesReferencesInvalidIndices(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	appendZeroEntries(dict) // index 0
	dict.StringTable().Append("valid")

	rp := profiles.ResourceProfiles().AppendEmpty()
	attrs := rp.Resource().Attributes()

	mapOrig := internal.GetMapOrig(internal.MapWrapper(attrs))
	*mapOrig = append(*mapOrig, internal.KeyValue{
		KeyStrindex: 999, // invalid index
		Value: internal.AnyValue{
			Value: &internal.AnyValue_StringValueStrindex{
				StringValueStrindex: 999, // invalid index
			},
		},
	})

	require.EqualError(t, resolveProfilesReferences(profiles),
		"resource profiles 0 resource attributes: attribute 0 has invalid key_strindex 999")

	// Invalid input is rejected before its attributes are changed.
	kv := &(*mapOrig)[0]
	assert.Empty(t, kv.Key)

	// Value should remain as StringValueStrindex since index is invalid
	_, ok := kv.Value.Value.(*internal.AnyValue_StringValueStrindex)
	assert.True(t, ok)
}

func TestResolveProfilesReferencesWithBothKeyAndKeyStrindex(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	appendZeroEntries(dict) // index 0
	dict.StringTable().Append("other-key")

	rp := profiles.ResourceProfiles().AppendEmpty()
	attrs := rp.Resource().Attributes()

	// key and key_strindex are mutually exclusive per the proto spec: this is
	// illegal input, but must not silently clobber the already-set inline key.
	mapOrig := internal.GetMapOrig(internal.MapWrapper(attrs))
	*mapOrig = append(*mapOrig, internal.KeyValue{
		Key:         "inline-key",
		KeyStrindex: 1, // references "other-key"
	})

	require.EqualError(t, resolveProfilesReferences(profiles),
		"resource profiles 0 resource attributes: attribute 0 has both key and key_strindex set")

	kv := &(*mapOrig)[0]
	assert.Equal(t, "inline-key", kv.Key, "inline key must not be overwritten by key_strindex")
}

func TestUnmarshalProfilesRejectsInvalidDictionaryReferences(t *testing.T) {
	for _, tc := range []struct {
		name      string
		attribute internal.KeyValue
		wantError string
	}{
		{
			name:      "conflicting key representations",
			attribute: internal.KeyValue{Key: "inline", KeyStrindex: 1},
			wantError: "attribute 0 has both key and key_strindex set",
		},
		{
			name:      "invalid key reference",
			attribute: internal.KeyValue{KeyStrindex: 2},
			wantError: "attribute 0 has invalid key_strindex 2",
		},
		{
			name: "invalid value reference",
			attribute: internal.KeyValue{Key: "inline", Value: internal.AnyValue{
				Value: &internal.AnyValue_StringValueStrindex{StringValueStrindex: 2},
			}},
			wantError: "attribute 0 value: invalid string_value_strindex 2",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dict := newZeroDictionary()
			dict.StringTable = append(dict.StringTable, "key")
			request := &internal.ExportProfilesServiceRequest{
				Dictionary: dict,
				ResourceProfiles: []*internal.ResourceProfiles{{Resource: internal.Resource{
					Attributes: []internal.KeyValue{tc.attribute},
				}}},
			}
			wantError := "resource profiles 0 resource attributes: " + tc.wantError
			t.Run("protobuf", func(t *testing.T) {
				buf := make([]byte, request.SizeProto())
				request.MarshalProto(buf)
				got, err := (&ProtoUnmarshaler{}).UnmarshalProfiles(buf)
				require.EqualError(t, err, wantError)
				assert.Equal(t, Profiles{}, got)
			})
			t.Run("JSON", func(t *testing.T) {
				stream := json.BorrowStream(nil)
				defer json.ReturnStream(stream)
				request.MarshalJSON(stream)
				require.NoError(t, stream.Error())
				got, err := (&JSONUnmarshaler{}).UnmarshalProfiles(stream.Buffer())
				require.EqualError(t, err, wantError)
				assert.Equal(t, Profiles{}, got)
			})
		})
	}
}

func TestResolveAnyValueReferenceWithPooling(t *testing.T) {
	// Test with pooling enabled
	prevPooling := metadata.PdataUseProtoPoolingFeatureGate.IsEnabled()
	require.NoError(t, featuregate.GlobalRegistry().Set(metadata.PdataUseProtoPoolingFeatureGate.ID(), true))
	defer func() {
		require.NoError(t, featuregate.GlobalRegistry().Set(metadata.PdataUseProtoPoolingFeatureGate.ID(), prevPooling))
	}()

	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("")
	dict.StringTable().Append("pooled-value")

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_StringValueStrindex{
			StringValueStrindex: 1,
		},
	}

	require.NoError(t, resolveAnyValueReference(dict, anyVal))

	strVal, ok := anyVal.Value.(*internal.AnyValue_StringValue)
	assert.True(t, ok)
	assert.Equal(t, "pooled-value", strVal.StringValue)
}

func TestResolveAnyValueReferenceNestedKvList(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("")
	dict.StringTable().Append("nested-key")
	dict.StringTable().Append("nested-value")

	kvList := &internal.KeyValueList{
		Values: []internal.KeyValue{
			{
				KeyStrindex: 1, // references "nested-key"
				Value: internal.AnyValue{
					Value: &internal.AnyValue_StringValueStrindex{
						StringValueStrindex: 2, // references "nested-value"
					},
				},
			},
		},
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_KvlistValue{
			KvlistValue: kvList,
		},
	}

	require.NoError(t, resolveAnyValueReference(dict, anyVal))

	// Verify nested key_ref was resolved
	assert.Equal(t, "nested-key", kvList.Values[0].Key)

	// Verify nested value was resolved
	strVal, ok := kvList.Values[0].Value.Value.(*internal.AnyValue_StringValue)
	assert.True(t, ok)
	assert.Equal(t, "nested-value", strVal.StringValue)
}

func TestResolveAnyValueReferenceNestedArray(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("")
	dict.StringTable().Append("array-item-1")
	dict.StringTable().Append("array-item-2")

	arrVal := &internal.ArrayValue{
		Values: []internal.AnyValue{
			{
				Value: &internal.AnyValue_StringValueStrindex{
					StringValueStrindex: 1,
				},
			},
			{
				Value: &internal.AnyValue_StringValueStrindex{
					StringValueStrindex: 2,
				},
			},
		},
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_ArrayValue{
			ArrayValue: arrVal,
		},
	}

	require.NoError(t, resolveAnyValueReference(dict, anyVal))

	// Verify both array items were resolved
	strVal1, ok := arrVal.Values[0].Value.(*internal.AnyValue_StringValue)
	assert.True(t, ok)
	assert.Equal(t, "array-item-1", strVal1.StringValue)

	strVal2, ok := arrVal.Values[1].Value.(*internal.AnyValue_StringValue)
	assert.True(t, ok)
	assert.Equal(t, "array-item-2", strVal2.StringValue)
}

func TestConvertProfilesToReferencesEmpty(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("")

	require.NoError(t, convertProfilesToReferences(profiles))

	// Should only have the initial empty string
	assert.Equal(t, 1, dict.StringTable().Len())
}

func TestConvertProfilesToReferencesDeduplication(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("")

	rp := profiles.ResourceProfiles().AppendEmpty()
	rp.Resource().Attributes().PutStr("key1", "duplicated-value")
	rp.Resource().Attributes().PutStr("key2", "duplicated-value")
	rp.Resource().Attributes().PutStr("key3", "unique-value")

	require.NoError(t, convertProfilesToReferences(profiles))

	// Should have: "", "key1", "duplicated-value", "key2", "key3", "unique-value"
	// But key1, key2, key3 might share indices if they're also deduplicated
	// At minimum: "", "key1", "duplicated-value", "key2", "key3", "unique-value" = 6
	assert.GreaterOrEqual(t, dict.StringTable().Len(), 5)

	// Verify references were created
	mapOrig := internal.GetMapOrig(internal.MapWrapper(rp.Resource().Attributes()))
	for i := 0; i < len(*mapOrig); i++ {
		kv := &(*mapOrig)[i]
		assert.NotEqual(t, int32(0), kv.KeyStrindex, "Key should have a reference")

		// Values should be converted to StringValueStrindex
		_, ok := kv.Value.Value.(*internal.AnyValue_StringValueStrindex)
		assert.True(t, ok, "Value should be converted to StringValueStrindex")
	}
}

func TestConvertAnyValueToReferenceWithPooling(t *testing.T) {
	prevPooling := metadata.PdataUseProtoPoolingFeatureGate.IsEnabled()
	require.NoError(t, featuregate.GlobalRegistry().Set(metadata.PdataUseProtoPoolingFeatureGate.ID(), true))
	defer func() {
		require.NoError(t, featuregate.GlobalRegistry().Set(metadata.PdataUseProtoPoolingFeatureGate.ID(), prevPooling))
	}()

	stringIndex := make(map[string]int32)
	stringIndex["test-value"] = 5

	getStringIndex := func(s string) int32 {
		if idx, ok := stringIndex[s]; ok {
			return idx
		}
		idx := int32(len(stringIndex))
		stringIndex[s] = idx
		return idx
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_StringValue{
			StringValue: "test-value",
		},
	}

	require.NoError(t, convertAnyValueToReference(getStringIndex, anyVal))

	refVal, ok := anyVal.Value.(*internal.AnyValue_StringValueStrindex)
	assert.True(t, ok)
	assert.Equal(t, int32(5), refVal.StringValueStrindex)
}

func TestConvertAnyValueToReferenceEmptyString(t *testing.T) {
	stringIndex := make(map[string]int32)
	stringIndex[""] = 0

	getStringIndex := func(s string) int32 {
		if idx, ok := stringIndex[s]; ok {
			return idx
		}
		idx := int32(len(stringIndex))
		stringIndex[s] = idx
		return idx
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_StringValue{
			StringValue: "",
		},
	}

	require.NoError(t, convertAnyValueToReference(getStringIndex, anyVal))

	ref, ok := anyVal.Value.(*internal.AnyValue_StringValueStrindex)
	require.True(t, ok)
	assert.Zero(t, ref.StringValueStrindex)
}

func TestConvertAnyValueToReferenceNestedKvList(t *testing.T) {
	stringIndex := make(map[string]int32)
	stringIndex[""] = 0

	counter := int32(1)
	getStringIndex := func(s string) int32 {
		if idx, ok := stringIndex[s]; ok {
			return idx
		}
		idx := counter
		counter++
		stringIndex[s] = idx
		return idx
	}

	kvList := &internal.KeyValueList{
		Values: []internal.KeyValue{
			{
				Key: "nested-key",
				Value: internal.AnyValue{
					Value: &internal.AnyValue_StringValue{
						StringValue: "nested-value",
					},
				},
			},
		},
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_KvlistValue{
			KvlistValue: kvList,
		},
	}

	require.NoError(t, convertAnyValueToReference(getStringIndex, anyVal))

	// Verify nested key was converted
	assert.NotEqual(t, int32(0), kvList.Values[0].KeyStrindex)

	// Verify nested value was converted
	_, ok := kvList.Values[0].Value.Value.(*internal.AnyValue_StringValueStrindex)
	assert.True(t, ok)
}

func TestConvertAnyValueToReferenceNestedArray(t *testing.T) {
	stringIndex := make(map[string]int32)
	counter := int32(0)

	getStringIndex := func(s string) int32 {
		if idx, ok := stringIndex[s]; ok {
			return idx
		}
		idx := counter
		counter++
		stringIndex[s] = idx
		return idx
	}

	arrVal := &internal.ArrayValue{
		Values: []internal.AnyValue{
			{
				Value: &internal.AnyValue_StringValue{
					StringValue: "array-item",
				},
			},
		},
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_ArrayValue{
			ArrayValue: arrVal,
		},
	}

	require.NoError(t, convertAnyValueToReference(getStringIndex, anyVal))

	// Verify array item was converted
	_, ok := arrVal.Values[0].Value.(*internal.AnyValue_StringValueStrindex)
	assert.True(t, ok)
}

func TestConvertMapToReferencesEmptyKey(t *testing.T) {
	profiles := NewProfiles()
	rp := profiles.ResourceProfiles().AppendEmpty()
	attrs := rp.Resource().Attributes()

	// Manually add a KeyValue with empty key
	mapOrig := internal.GetMapOrig(internal.MapWrapper(attrs))
	*mapOrig = append(*mapOrig, internal.KeyValue{
		Key: "", // empty key should not be converted
		Value: internal.AnyValue{
			Value: &internal.AnyValue_StringValue{
				StringValue: "value",
			},
		},
	})

	getStringIndex := func(_ string) int32 {
		return 1
	}

	require.NoError(t, convertKeyValueToReferences(getStringIndex, mapKeyValues(attrs)))

	// Empty key should not have KeyStrindex set
	kv := &(*mapOrig)[0]
	assert.Equal(t, int32(0), kv.KeyStrindex)
}

func TestConvertMapToReferencesRejectsKeyAndKeyRef(t *testing.T) {
	profiles := NewProfiles()
	rp := profiles.ResourceProfiles().AppendEmpty()
	attrs := rp.Resource().Attributes()

	mapOrig := internal.GetMapOrig(internal.MapWrapper(attrs))
	*mapOrig = append(*mapOrig, internal.KeyValue{
		Key:         "test-key",
		KeyStrindex: 5,
		Value: internal.AnyValue{
			Value: &internal.AnyValue_StringValue{
				StringValue: "value",
			},
		},
	})

	getStringIndex := func(_ string) int32 {
		return 99
	}

	err := convertKeyValueToReferences(getStringIndex, mapKeyValues(attrs))

	require.EqualError(t, err, "attribute 0 has both key and key_strindex set")
	kv := &(*mapOrig)[0]
	assert.Equal(t, "test-key", kv.Key)
	assert.Equal(t, int32(5), kv.KeyStrindex)
}

func TestResolveAnyValueReferenceNonStringTypes(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("")

	// Test with int value (should not be affected)
	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_IntValue{
			IntValue: 42,
		},
	}

	require.NoError(t, resolveAnyValueReference(dict, anyVal))

	// Should remain as IntValue
	intVal, ok := anyVal.Value.(*internal.AnyValue_IntValue)
	assert.True(t, ok)
	assert.Equal(t, int64(42), intVal.IntValue)
}

func TestConvertMapToReferencesClearsKey(t *testing.T) {
	profiles := NewProfiles()
	rp := profiles.ResourceProfiles().AppendEmpty()
	attrs := rp.Resource().Attributes()

	mapOrig := internal.GetMapOrig(internal.MapWrapper(attrs))
	*mapOrig = append(*mapOrig, internal.KeyValue{
		Key: "my-key",
		Value: internal.AnyValue{
			Value: &internal.AnyValue_StringValue{
				StringValue: "my-value",
			},
		},
	})

	getStringIndex := func(s string) int32 {
		if s == "my-key" {
			return 1
		}
		return 2
	}

	require.NoError(t, convertKeyValueToReferences(getStringIndex, mapKeyValues(attrs)))

	kv := &(*mapOrig)[0]
	// key_ref should be set
	assert.Equal(t, int32(1), kv.KeyStrindex)
	// key MUST NOT be set when key_ref is used (per proto spec)
	assert.Empty(t, kv.Key, "Key must be cleared when KeyStrindex is set")
}

func TestConvertAnyValueToReferenceNestedKvListClearsKey(t *testing.T) {
	stringIndex := make(map[string]int32)
	counter := int32(1)
	getStringIndex := func(s string) int32 {
		if idx, ok := stringIndex[s]; ok {
			return idx
		}
		idx := counter
		counter++
		stringIndex[s] = idx
		return idx
	}

	kvList := &internal.KeyValueList{
		Values: []internal.KeyValue{
			{
				Key: "nested-key",
				Value: internal.AnyValue{
					Value: &internal.AnyValue_StringValue{
						StringValue: "nested-value",
					},
				},
			},
		},
	}

	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_KvlistValue{
			KvlistValue: kvList,
		},
	}

	require.NoError(t, convertAnyValueToReference(getStringIndex, anyVal))

	// key_ref should be set
	assert.NotEqual(t, int32(0), kvList.Values[0].KeyStrindex)
	// key MUST NOT be set when key_ref is used (per proto spec)
	assert.Empty(t, kvList.Values[0].Key, "Key must be cleared when KeyStrindex is set in nested kvlist")
}

func TestConvertAnyValueToReferenceNonStringTypes(t *testing.T) {
	getStringIndex := func(_ string) int32 {
		return 0
	}

	// Test with bool value (should not be affected)
	anyVal := &internal.AnyValue{
		Value: &internal.AnyValue_BoolValue{
			BoolValue: true,
		},
	}

	require.NoError(t, convertAnyValueToReference(getStringIndex, anyVal))

	// Should remain as BoolValue
	boolVal, ok := anyVal.Value.(*internal.AnyValue_BoolValue)
	assert.True(t, ok)
	assert.True(t, boolVal.BoolValue)
}
