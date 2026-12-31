// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pdata/internal"
	"go.opentelemetry.io/collector/pdata/internal/metadata"
)

func TestProfilesDictionaryRoundTrip(t *testing.T) {
	request := &internal.ExportProfilesServiceRequest{
		Dictionary: internal.ProfilesDictionary{
			StringTable: []string{"", "checkout"},
		},
		ResourceProfiles: []*internal.ResourceProfiles{
			{
				Resource: internal.Resource{
					Attributes: []internal.KeyValue{
						{
							Key: "service.name",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_StringValue{StringValue: "checkout"},
							},
						},
						{
							Key: "nested",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_KvlistValue{
									KvlistValue: &internal.KeyValueList{
										Values: []internal.KeyValue{
											{
												Key: "child",
												Value: internal.AnyValue{
													Value: &internal.AnyValue_StringValue{StringValue: "child-value"},
												},
											},
										},
									},
								},
							},
						},
						{
							Key: "array",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_ArrayValue{
									ArrayValue: &internal.ArrayValue{
										Values: []internal.AnyValue{
											{Value: &internal.AnyValue_StringValue{StringValue: "item"}},
											{Value: &internal.AnyValue_BoolValue{BoolValue: true}},
										},
									},
								},
							},
						},
						{
							Key: "empty-value",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_StringValue{StringValue: ""},
							},
						},
					},
				},
				ScopeProfiles: []*internal.ScopeProfiles{
					{
						Scope: internal.InstrumentationScope{
							Attributes: []internal.KeyValue{
								{
									Key: "scope.attr",
									Value: internal.AnyValue{
										Value: &internal.AnyValue_StringValue{StringValue: "checkout"},
									},
								},
							},
						},
					},
				},
			},
			{
				Resource: internal.Resource{
					Attributes: []internal.KeyValue{
						{
							Key: "service.name",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_StringValue{StringValue: "recommendation"},
							},
						},
						{
							Key: "region",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_StringValue{StringValue: "eu-west"},
							},
						},
					},
				},
			},
		},
	}
	expected := internal.CopyExportProfilesServiceRequest(nil, request)

	require.NoError(t, ConvertProfilesToReferences(request))

	require.Greater(t, len(request.Dictionary.StringTable), 2)
	resourceAttrs := request.ResourceProfiles[0].Resource.Attributes
	assert.Empty(t, resourceAttrs[0].Key)
	assert.NotZero(t, resourceAttrs[0].KeyStrindex)
	valueRef, ok := resourceAttrs[0].Value.Value.(*internal.AnyValue_StringValueStrindex)
	require.True(t, ok)
	assert.Equal(t, int32(1), valueRef.StringValueStrindex)

	scopeAttr := request.ResourceProfiles[0].ScopeProfiles[0].Scope.Attributes[0]
	assert.Empty(t, scopeAttr.Key)
	_, ok = scopeAttr.Value.Value.(*internal.AnyValue_StringValueStrindex)
	assert.True(t, ok)

	secondResourceAttrs := request.ResourceProfiles[1].Resource.Attributes
	require.Len(t, secondResourceAttrs, 2)
	assert.Equal(t, resourceAttrs[0].KeyStrindex, secondResourceAttrs[0].KeyStrindex)
	secondValueRef, ok := secondResourceAttrs[0].Value.Value.(*internal.AnyValue_StringValueStrindex)
	require.True(t, ok)
	assert.NotEqual(t, valueRef.StringValueStrindex, secondValueRef.StringValueStrindex)
	assert.Equal(t, "service.name", request.Dictionary.StringTable[secondResourceAttrs[0].KeyStrindex])
	assert.Equal(t, "recommendation", request.Dictionary.StringTable[secondValueRef.StringValueStrindex])

	serviceNameCount := 0
	checkoutCount := 0
	recommendationCount := 0
	for _, value := range request.Dictionary.StringTable {
		switch value {
		case "service.name":
			serviceNameCount++
		case "checkout":
			checkoutCount++
		case "recommendation":
			recommendationCount++
		}
	}
	assert.Equal(t, 1, serviceNameCount)
	assert.Equal(t, 1, checkoutCount)
	assert.Equal(t, 1, recommendationCount)

	require.NoError(t, ResolveProfilesReferences(request))

	assert.Equal(t, expected.ResourceProfiles, request.ResourceProfiles)
}

func TestConvertProfilesToReferencesInitializesStringTable(t *testing.T) {
	request := &internal.ExportProfilesServiceRequest{
		ResourceProfiles: []*internal.ResourceProfiles{
			{
				Resource: internal.Resource{
					Attributes: []internal.KeyValue{
						{
							Key: "key",
							Value: internal.AnyValue{
								Value: &internal.AnyValue_StringValue{StringValue: "value"},
							},
						},
					},
				},
			},
		},
	}

	require.NoError(t, ConvertProfilesToReferences(request))

	assert.Equal(t, []string{"", "key", "value"}, request.Dictionary.StringTable)

	require.NoError(t, ResolveProfilesReferences(request))
	assert.Equal(t, "key", request.ResourceProfiles[0].Resource.Attributes[0].Key)
	value, ok := request.ResourceProfiles[0].Resource.Attributes[0].Value.Value.(*internal.AnyValue_StringValue)
	require.True(t, ok)
	assert.Equal(t, "value", value.StringValue)
}

func TestConvertProfilesToReferencesPreservesExistingStringTable(t *testing.T) {
	request := &internal.ExportProfilesServiceRequest{
		Dictionary: internal.ProfilesDictionary{StringTable: []string{"key", "existing"}},
		ResourceProfiles: []*internal.ResourceProfiles{{
			Resource: internal.Resource{Attributes: []internal.KeyValue{{
				Key: "key", Value: internal.AnyValue{Value: &internal.AnyValue_StringValue{StringValue: "existing"}},
			}}},
		}},
	}

	require.NoError(t, ConvertProfilesToReferences(request))
	assert.Equal(t, []string{"key", "existing", "key"}, request.Dictionary.StringTable)
	assert.Equal(t, int32(2), request.ResourceProfiles[0].Resource.Attributes[0].KeyStrindex)
	// The first entry of the string table is not the empty string, which a
	// receiver refuses.
	require.EqualError(t, ResolveProfilesReferences(request), "dictionary: string_table[0] must be the zero value")
}

func TestProfilesDictionaryReferenceEdges(t *testing.T) {
	calls := 0
	getStringIndex := func(string) (int32, error) {
		calls++
		return 1, nil
	}

	alreadyReference := internal.AnyValue{
		Value: &internal.AnyValue_StringValueStrindex{StringValueStrindex: 1},
	}
	require.NoError(t, ConvertProfilesAnyValueToReference(getStringIndex, &alreadyReference))
	assert.Zero(t, calls)

	emptyString := internal.AnyValue{
		Value: &internal.AnyValue_StringValue{StringValue: ""},
	}
	require.NoError(t, ConvertProfilesAnyValueToReference(getStringIndex, &emptyString))
	emptyRef, ok := emptyString.Value.(*internal.AnyValue_StringValueStrindex)
	require.True(t, ok)
	assert.Equal(t, int32(1), emptyRef.StringValueStrindex)
	assert.Equal(t, 1, calls)

	nilKVList := internal.AnyValue{Value: &internal.AnyValue_KvlistValue{}}
	require.NoError(t, ConvertProfilesAnyValueToReference(getStringIndex, &nilKVList))

	nilArray := internal.AnyValue{Value: &internal.AnyValue_ArrayValue{}}
	require.NoError(t, ConvertProfilesAnyValueToReference(getStringIndex, &nilArray))

	boolValue := internal.AnyValue{Value: &internal.AnyValue_BoolValue{BoolValue: true}}
	require.NoError(t, ConvertProfilesAnyValueToReference(getStringIndex, &boolValue))
	_, ok = boolValue.Value.(*internal.AnyValue_BoolValue)
	assert.True(t, ok)

	keyValues := []internal.KeyValue{
		{
			Value: internal.AnyValue{
				Value: &internal.AnyValue_StringValue{StringValue: "value"},
			},
		},
	}
	require.NoError(t, ConvertProfilesKeyValuesToReferences(getStringIndex, keyValues))
	assert.Zero(t, keyValues[0].KeyStrindex)
	assert.Equal(t, 2, calls)

	stringTable := []string{"", "resolved-key", "resolved-value"}
	references := []internal.KeyValue{
		{
			Key: "inline-key",
			Value: internal.AnyValue{
				Value: &internal.AnyValue_StringValueStrindex{StringValueStrindex: 2},
			},
		},
		{
			KeyStrindex: 1,
			Value: internal.AnyValue{
				Value: &internal.AnyValue_StringValueStrindex{},
			},
		},
	}
	require.NoError(t, ResolveProfilesKeyValueReferences(stringTable, references))

	assert.Equal(t, "inline-key", references[0].Key)
	assert.Zero(t, references[0].KeyStrindex)
	resolved, ok := references[0].Value.Value.(*internal.AnyValue_StringValue)
	require.True(t, ok)
	assert.Equal(t, "resolved-value", resolved.StringValue)

	assert.Equal(t, "resolved-key", references[1].Key)
	assert.Zero(t, references[1].KeyStrindex)
	resolved, ok = references[1].Value.Value.(*internal.AnyValue_StringValue)
	require.True(t, ok)
	assert.Empty(t, resolved.StringValue)

	require.NoError(t, ResolveProfilesAnyValueReference(stringTable, &nilKVList))
	require.NoError(t, ResolveProfilesAnyValueReference(stringTable, &nilArray))
	require.NoError(t, ResolveProfilesAnyValueReference(stringTable, &boolValue))
}

func TestResolveProfilesReferencesRejectsInvalidAttributes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		attribute internal.KeyValue
		scope     bool
		wantError string
	}{
		{
			name:      "conflicting key representations",
			attribute: internal.KeyValue{Key: "inline", KeyStrindex: 1},
			wantError: "attribute 0 has both key and key_strindex set",
		},
		{
			name:      "negative key index",
			attribute: internal.KeyValue{KeyStrindex: -1},
			wantError: "attribute 0 has invalid key_strindex -1",
		},
		{
			name:      "key index at table length",
			attribute: internal.KeyValue{KeyStrindex: 2},
			wantError: "attribute 0 has invalid key_strindex 2",
		},
		{
			name:  "scope value index at table length",
			scope: true,
			attribute: internal.KeyValue{Key: "inline", Value: internal.AnyValue{
				Value: &internal.AnyValue_StringValueStrindex{StringValueStrindex: 2},
			}},
			wantError: "attribute 0 value: invalid string_value_strindex 2",
		},
		{
			name: "nested array",
			attribute: internal.KeyValue{Key: "inline", Value: internal.AnyValue{
				Value: &internal.AnyValue_ArrayValue{ArrayValue: &internal.ArrayValue{
					Values: []internal.AnyValue{{Value: &internal.AnyValue_StringValueStrindex{StringValueStrindex: 2}}},
				}},
			}},
			wantError: "attribute 0 value: array value 0: invalid string_value_strindex 2",
		},
		{
			name: "nested key-value list",
			attribute: internal.KeyValue{Key: "inline", Value: internal.AnyValue{
				Value: &internal.AnyValue_KvlistValue{KvlistValue: &internal.KeyValueList{
					Values: []internal.KeyValue{{Key: "child", KeyStrindex: 1}},
				}},
			}},
			wantError: "attribute 0 value: attribute 0 has both key and key_strindex set",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp := &internal.ResourceProfiles{}
			prefix := "resource profiles 0 resource attributes: "
			if tc.scope {
				rp.ScopeProfiles = []*internal.ScopeProfiles{{Scope: internal.InstrumentationScope{Attributes: []internal.KeyValue{tc.attribute}}}}
				prefix = "resource profiles 0 scope profiles 0 attributes: "
			} else {
				rp.Resource.Attributes = []internal.KeyValue{tc.attribute}
			}
			dict := newZeroDictionary()
			dict.StringTable = append(dict.StringTable, "key")
			request := &internal.ExportProfilesServiceRequest{
				Dictionary:       dict,
				ResourceProfiles: []*internal.ResourceProfiles{rp},
			}
			require.EqualError(t, ResolveProfilesReferences(request), prefix+tc.wantError)
		})
	}
}

func TestResolveProfilesAnyValueReferenceRejectsInvalidIndices(t *testing.T) {
	for _, tc := range []struct {
		name  string
		table []string
		index int32
	}{
		{name: "negative", table: []string{"", "value"}, index: -1},
		{name: "at table length", table: []string{"", "value"}, index: 2},
		{name: "beyond table length", table: []string{"", "value"}, index: 99},
		{name: "empty table", index: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := &internal.AnyValue_StringValueStrindex{StringValueStrindex: tc.index}
			value := internal.AnyValue{Value: ref}
			require.EqualError(t, ResolveProfilesAnyValueReference(tc.table, &value),
				fmt.Sprintf("invalid string_value_strindex %d", tc.index))
			assert.Same(t, ref, value.Value)
		})
	}
}

func TestConvertProfilesKeyValuesToReferencesRejectsConflictingKeyRepresentations(t *testing.T) {
	keyValues := []internal.KeyValue{{
		Key:         "service.name",
		KeyStrindex: 1,
	}}
	getStringIndex := func(string) (int32, error) {
		return 2, nil
	}

	err := ConvertProfilesKeyValuesToReferences(getStringIndex, keyValues)

	require.EqualError(t, err, "attribute 0 has both key and key_strindex set")
	assert.Equal(t, "service.name", keyValues[0].Key)
	assert.Equal(t, int32(1), keyValues[0].KeyStrindex)
}

func TestProfilesDictionaryReferencesWithPooling(t *testing.T) {
	previous := metadata.PdataUseProtoPoolingFeatureGate.IsEnabled()
	require.NoError(t, featuregate.GlobalRegistry().Set(metadata.PdataUseProtoPoolingFeatureGate.ID(), true))
	defer func() {
		require.NoError(t, featuregate.GlobalRegistry().Set(metadata.PdataUseProtoPoolingFeatureGate.ID(), previous))
	}()

	getStringIndex := func(s string) (int32, error) {
		if s == "pooled-value" {
			return 1, nil
		}
		return 0, nil
	}

	value := internal.AnyValue{
		Value: &internal.AnyValue_StringValue{StringValue: "pooled-value"},
	}
	require.NoError(t, ConvertProfilesAnyValueToReference(getStringIndex, &value))

	ref, ok := value.Value.(*internal.AnyValue_StringValueStrindex)
	require.True(t, ok)
	assert.Equal(t, int32(1), ref.StringValueStrindex)

	require.NoError(t, ResolveProfilesAnyValueReference([]string{"", "pooled-value"}, &value))
	resolved, ok := value.Value.(*internal.AnyValue_StringValue)
	require.True(t, ok)
	assert.Equal(t, "pooled-value", resolved.StringValue)
}

func TestResolveProfilesReferencesRejectsSampleIndicesOutsideOfDictionary(t *testing.T) {
	// Every table holds the zero entry and one more, every index points to the latter.
	newRequest := func() *internal.ExportProfilesServiceRequest {
		dict := newZeroDictionary()
		dict.AttributeTable = append(dict.AttributeTable, &internal.KeyValueAndUnit{})
		dict.StackTable = append(dict.StackTable, &internal.Stack{})
		dict.LinkTable = append(dict.LinkTable, &internal.Link{})
		return &internal.ExportProfilesServiceRequest{
			Dictionary: dict,
			ResourceProfiles: []*internal.ResourceProfiles{{ScopeProfiles: []*internal.ScopeProfiles{{Profiles: []*internal.Profile{{
				Samples: []*internal.Sample{{StackIndex: 1, LinkIndex: 1, AttributeIndices: []int32{1}}},
			}}}}}},
		}
	}
	require.NoError(t, ResolveProfilesReferences(newRequest()))

	// Zero means "not set" for a singular index.
	require.NoError(t, ResolveProfilesReferences(&internal.ExportProfilesServiceRequest{
		Dictionary: newZeroDictionary(),
		ResourceProfiles: []*internal.ResourceProfiles{{ScopeProfiles: []*internal.ScopeProfiles{{Profiles: []*internal.Profile{{
			Samples: []*internal.Sample{{}},
		}}}}}},
	}))

	sample := func(r *internal.ExportProfilesServiceRequest) *internal.Sample {
		return r.ResourceProfiles[0].ScopeProfiles[0].Profiles[0].Samples[0]
	}
	const inSample = "resource profiles 0 scope profiles 0 profile 0: sample 0: "
	for _, tc := range []struct {
		name  string
		set   func(s *internal.Sample)
		field string
	}{
		{"stack past the table", func(s *internal.Sample) { s.StackIndex = 2 }, "stack"},
		{"stack negative", func(s *internal.Sample) { s.StackIndex = -1 }, "stack"},
		{"link past the table", func(s *internal.Sample) { s.LinkIndex = 2 }, "link"},
		{"link negative", func(s *internal.Sample) { s.LinkIndex = -1 }, "link"},
		{"attribute past the table", func(s *internal.Sample) { s.AttributeIndices[0] = 2 }, "attribute"},
		{"attribute negative", func(s *internal.Sample) { s.AttributeIndices[0] = -1 }, "attribute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRequest()
			tc.set(sample(r))
			require.ErrorContains(t, ResolveProfilesReferences(r), inSample+tc.field+" index")
		})
	}
}

func TestResolveProfilesReferencesRejectsDictionaryIndicesOutsideOfDictionary(t *testing.T) {
	// Every table holds the zero entry and one more, every index points to the latter.
	newRequest := func() *internal.ExportProfilesServiceRequest {
		dict := newZeroDictionary()
		dict.StringTable = append(dict.StringTable, "s")
		dict.AttributeTable = append(dict.AttributeTable, &internal.KeyValueAndUnit{KeyStrindex: 1, UnitStrindex: 1})
		dict.FunctionTable = append(dict.FunctionTable, &internal.Function{NameStrindex: 1, SystemNameStrindex: 1, FilenameStrindex: 1})
		dict.MappingTable = append(dict.MappingTable, &internal.Mapping{FilenameStrindex: 1, AttributeIndices: []int32{1}})
		dict.LocationTable = append(dict.LocationTable, &internal.Location{MappingIndex: 1, AttributeIndices: []int32{1}, Lines: []*internal.Line{{FunctionIndex: 1}}})
		dict.StackTable = append(dict.StackTable, &internal.Stack{LocationIndices: []int32{1}})
		return &internal.ExportProfilesServiceRequest{
			Dictionary: dict,
			ResourceProfiles: []*internal.ResourceProfiles{{ScopeProfiles: []*internal.ScopeProfiles{{Profiles: []*internal.Profile{{
				SampleType:       internal.ValueType{TypeStrindex: 1, UnitStrindex: 1},
				PeriodType:       internal.ValueType{TypeStrindex: 1, UnitStrindex: 1},
				AttributeIndices: []int32{1},
			}}}}}},
		}
	}
	require.NoError(t, ResolveProfilesReferences(newRequest()))

	profile := func(r *internal.ExportProfilesServiceRequest) *internal.Profile {
		return r.ResourceProfiles[0].ScopeProfiles[0].Profiles[0]
	}
	const inProfile = "resource profiles 0 scope profiles 0 profile 0: "
	for _, tc := range []struct {
		where string
		index func(r *internal.ExportProfilesServiceRequest) *int32
	}{
		{"attribute table 1: string", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.AttributeTable[1].KeyStrindex
		}},
		{"attribute table 1: string", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.AttributeTable[1].UnitStrindex
		}},
		{"function table 1: string", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.FunctionTable[1].NameStrindex
		}},
		{"function table 1: string", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.FunctionTable[1].SystemNameStrindex
		}},
		{"function table 1: string", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.FunctionTable[1].FilenameStrindex
		}},
		{"mapping table 1: string", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.MappingTable[1].FilenameStrindex
		}},
		{"mapping table 1: attribute", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.MappingTable[1].AttributeIndices[0]
		}},
		{"location table 1: mapping", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.LocationTable[1].MappingIndex
		}},
		{"location table 1: attribute", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.LocationTable[1].AttributeIndices[0]
		}},
		{"location table 1: line 0: function", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.LocationTable[1].Lines[0].FunctionIndex
		}},
		{"stack table 1: location", func(r *internal.ExportProfilesServiceRequest) *int32 {
			return &r.Dictionary.StackTable[1].LocationIndices[0]
		}},
		{inProfile + "sample type: string", func(r *internal.ExportProfilesServiceRequest) *int32 { return &profile(r).SampleType.TypeStrindex }},
		{inProfile + "sample type: string", func(r *internal.ExportProfilesServiceRequest) *int32 { return &profile(r).SampleType.UnitStrindex }},
		{inProfile + "period type: string", func(r *internal.ExportProfilesServiceRequest) *int32 { return &profile(r).PeriodType.TypeStrindex }},
		{inProfile + "period type: string", func(r *internal.ExportProfilesServiceRequest) *int32 { return &profile(r).PeriodType.UnitStrindex }},
		{inProfile + "attribute", func(r *internal.ExportProfilesServiceRequest) *int32 { return &profile(r).AttributeIndices[0] }},
	} {
		for _, bad := range []int32{2, -1} {
			t.Run(fmt.Sprintf("%s/%d", tc.where, bad), func(t *testing.T) {
				r := newRequest()
				*tc.index(r) = bad
				require.ErrorContains(t, ResolveProfilesReferences(r), tc.where+" index")
			})
		}
	}
}

func TestResolveProfilesReferencesAttributeTableValues(t *testing.T) {
	newRequest := func(index int32) *internal.ExportProfilesServiceRequest {
		value := internal.NewAnyValue_StringValueStrindex()
		value.StringValueStrindex = index
		dict := newZeroDictionary()
		dict.StringTable = append(dict.StringTable, "value")
		dict.AttributeTable = append(dict.AttributeTable, &internal.KeyValueAndUnit{Value: internal.AnyValue{Value: value}})
		return &internal.ExportProfilesServiceRequest{Dictionary: dict}
	}

	request := newRequest(1)
	require.NoError(t, ResolveProfilesReferences(request))
	resolved, ok := request.Dictionary.AttributeTable[1].Value.Value.(*internal.AnyValue_StringValue)
	require.True(t, ok)
	assert.Equal(t, "value", resolved.StringValue)

	for _, index := range []int32{2, -1} {
		require.ErrorContains(t, ResolveProfilesReferences(newRequest(index)), "attribute table 1 value: invalid string_value_strindex")
	}

	// Index 0 is the empty string.
	request = newRequest(0)
	require.NoError(t, ResolveProfilesReferences(request))
	resolved, ok = request.Dictionary.AttributeTable[1].Value.Value.(*internal.AnyValue_StringValue)
	require.True(t, ok)
	assert.Empty(t, resolved.StringValue)
}

func TestConvertProfilesToReferencesAddsDictionaryZeroEntries(t *testing.T) {
	request := &internal.ExportProfilesServiceRequest{
		Dictionary: internal.ProfilesDictionary{
			StringTable:   []string{"", "existing"},
			FunctionTable: []*internal.Function{{}, {NameStrindex: 1}},
		},
	}

	require.NoError(t, ConvertProfilesToReferences(request))

	dict := request.Dictionary
	assert.Equal(t, []string{"", "existing"}, dict.StringTable)
	assert.Len(t, dict.FunctionTable, 2, "non-empty tables are left untouched")
	assert.Equal(t, int32(1), dict.FunctionTable[1].NameStrindex)
	assert.Equal(t, []*internal.Mapping{{}}, dict.MappingTable)
	assert.Equal(t, []*internal.Location{{}}, dict.LocationTable)
	assert.Equal(t, []*internal.Link{{}}, dict.LinkTable)
	assert.Equal(t, []*internal.KeyValueAndUnit{{}}, dict.AttributeTable)
	assert.Equal(t, []*internal.Stack{{}}, dict.StackTable)
}

func TestConvertProfilesToReferencesAddsEmptyStringToEmptyTable(t *testing.T) {
	request := &internal.ExportProfilesServiceRequest{}
	require.NoError(t, ConvertProfilesToReferences(request))
	assert.Equal(t, []string{""}, request.Dictionary.StringTable)
}

// TestEnsureProfilesDictionaryZeroEntriesCoversEveryTable fails when
// ProfilesDictionary gains a table that EnsureProfilesDictionaryZeroEntries
// does not cover, and checks that calling it twice adds nothing.
func TestEnsureProfilesDictionaryZeroEntriesCoversEveryTable(t *testing.T) {
	dict := &internal.ProfilesDictionary{}
	EnsureProfilesDictionaryZeroEntries(dict)
	EnsureProfilesDictionaryZeroEntries(dict)

	v := reflect.ValueOf(dict).Elem()
	for i := range v.NumField() {
		require.Equal(t, reflect.Slice, v.Field(i).Kind(), "every dictionary field is a table")
		assert.Equal(t, 1, v.Field(i).Len(), "table %s must hold exactly its zero value entry", v.Type().Field(i).Name)
	}
}

// newZeroDictionary returns a dictionary holding only the zero entry of every
// table, which is the smallest dictionary a request may carry.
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

func TestResolveProfilesReferencesRequiresDictionaryZeroEntries(t *testing.T) {
	require.NoError(t, ResolveProfilesReferences(&internal.ExportProfilesServiceRequest{Dictionary: newZeroDictionary()}))

	for _, tc := range []struct {
		table   string
		remove  func(d *internal.ProfilesDictionary)
		corrupt func(d *internal.ProfilesDictionary)
	}{
		{
			"mapping_table",
			func(d *internal.ProfilesDictionary) { d.MappingTable = nil },
			func(d *internal.ProfilesDictionary) { d.MappingTable[0].MemoryStart = 1 },
		},
		{
			"location_table",
			func(d *internal.ProfilesDictionary) { d.LocationTable = nil },
			func(d *internal.ProfilesDictionary) { d.LocationTable[0].Address = 1 },
		},
		{
			"function_table",
			func(d *internal.ProfilesDictionary) { d.FunctionTable = nil },
			func(d *internal.ProfilesDictionary) { d.FunctionTable[0].StartLine = 1 },
		},
		{
			"link_table",
			func(d *internal.ProfilesDictionary) { d.LinkTable = nil },
			func(d *internal.ProfilesDictionary) { d.LinkTable[0].SpanId[0] = 1 },
		},
		{
			"string_table",
			func(d *internal.ProfilesDictionary) { d.StringTable = nil },
			func(d *internal.ProfilesDictionary) { d.StringTable[0] = "not empty" },
		},
		{
			"attribute_table",
			func(d *internal.ProfilesDictionary) { d.AttributeTable = nil },
			func(d *internal.ProfilesDictionary) { d.AttributeTable[0].KeyStrindex = 1 },
		},
		{
			"stack_table",
			func(d *internal.ProfilesDictionary) { d.StackTable = nil },
			func(d *internal.ProfilesDictionary) { d.StackTable[0].LocationIndices = []int32{0} },
		},
	} {
		t.Run(tc.table+" missing", func(t *testing.T) {
			dict := newZeroDictionary()
			tc.remove(&dict)
			require.EqualError(t, ResolveProfilesReferences(&internal.ExportProfilesServiceRequest{Dictionary: dict}),
				"dictionary: "+tc.table+"[0] must be present")
		})
		t.Run(tc.table+" not zero", func(t *testing.T) {
			dict := newZeroDictionary()
			tc.corrupt(&dict)
			require.EqualError(t, ResolveProfilesReferences(&internal.ExportProfilesServiceRequest{Dictionary: dict}),
				"dictionary: "+tc.table+"[0] must be the zero value")
		})
	}

	t.Run("empty request", func(t *testing.T) {
		require.EqualError(t, ResolveProfilesReferences(&internal.ExportProfilesServiceRequest{}),
			"dictionary: mapping_table[0] must be present")
	})
}
