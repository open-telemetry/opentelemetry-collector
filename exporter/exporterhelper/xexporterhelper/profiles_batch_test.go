// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xexporterhelper

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requesttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sizer"
	"go.opentelemetry.io/collector/pdata/pprofile"
	"go.opentelemetry.io/collector/pdata/testdata"
)

func TestMergeProfiles(t *testing.T) {
	pr1 := newProfilesRequest(testdata.GenerateProfiles(2))
	pr2 := newProfilesRequest(testdata.GenerateProfiles(3))
	res, err := pr1.MergeSplit(context.Background(), 0, exporterhelper.RequestSizerTypeItems, pr2)
	require.NoError(t, err)
	assert.Len(t, res, 1)
	assert.Equal(t, 5, res[0].ItemsCount())
}

func TestMergeProfilesInvalidInput(t *testing.T) {
	pr2 := newProfilesRequest(testdata.GenerateProfiles(3))
	_, err := pr2.MergeSplit(context.Background(), 0, exporterhelper.RequestSizerTypeItems, &requesttest.FakeRequest{Items: 1})
	require.Error(t, err)
}

func TestMergeSplitProfiles(t *testing.T) {
	tests := []struct {
		name     string
		szt      exporterhelper.RequestSizerType
		maxSize  int
		pr1      Request
		pr2      Request
		expected []Request
	}{
		{
			name:     "both_requests_empty",
			szt:      exporterhelper.RequestSizerTypeItems,
			maxSize:  10,
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      newProfilesRequest(newTestProfiles()),
			expected: []Request{newProfilesRequest(newTestProfiles())},
		},
		{
			name:    "first_request_empty",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 10,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(0)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(5)),
			expected: []Request{newProfilesRequest(func() pprofile.Profiles {
				profiles := testdata.GenerateProfiles(0)
				_ = testdata.GenerateProfiles(5).MergeTo(profiles)
				return profiles
			}())},
		},
		{
			name:     "first_empty_second_nil",
			szt:      exporterhelper.RequestSizerTypeItems,
			maxSize:  10,
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      nil,
			expected: []Request{newProfilesRequest(newTestProfiles())},
		},
		{
			name:    "merge_only",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 10,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(4)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(6)),
			expected: []Request{newProfilesRequest(func() pprofile.Profiles {
				profiles := testdata.GenerateProfiles(4)
				testdata.GenerateProfiles(6).ResourceProfiles().MoveAndAppendTo(profiles.ResourceProfiles())
				return profiles
			}())},
		},
		{
			name:    "split_only",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 4,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(10)),
			pr2:     nil,
			expected: []Request{
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(testdata.GenerateProfiles(2)),
			},
		},
		{
			name:    "merge_and_split",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 10,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(8)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(20)),
			expected: []Request{
				newProfilesRequest(func() pprofile.Profiles {
					profiles := testdata.GenerateProfiles(8)
					testdata.GenerateProfiles(2).ResourceProfiles().MoveAndAppendTo(profiles.ResourceProfiles())
					return profiles
				}()),
				newProfilesRequest(testdata.GenerateProfiles(10)),
				newProfilesRequest(testdata.GenerateProfiles(8)),
			},
		},
		{
			name:    "scope_profiles_split",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 4,
			pr1: newProfilesRequest(func() pprofile.Profiles {
				return testdata.GenerateProfiles(6)
			}()),
			pr2: nil,
			expected: []Request{
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(func() pprofile.Profiles {
					return testdata.GenerateProfiles(2)
				}()),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := tt.pr1.MergeSplit(context.Background(), tt.maxSize, tt.szt, tt.pr2)
			require.NoError(t, err)
			require.Len(t, res, len(tt.expected))
			for i, r := range res {
				want := tt.expected[i].(*profilesRequest).pd
				if i < len(res)-1 {
					want = pruneDictionary(t, want)
				}
				assert.Equal(t, want, r.(*profilesRequest).pd)
			}
		})
	}
}

func TestMergeSplitProfilesBasedOnByteSize(t *testing.T) {
	tests := []struct {
		name     string
		szt      exporterhelper.RequestSizerType
		maxSize  int
		pr1      Request
		pr2      Request
		expected []Request
	}{
		{
			name:     "both_requests_empty",
			szt:      exporterhelper.RequestSizerTypeItems,
			maxSize:  10,
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      newProfilesRequest(newTestProfiles()),
			expected: []Request{newProfilesRequest(newTestProfiles())},
		},
		{
			name:     "first_request_empty",
			szt:      exporterhelper.RequestSizerTypeItems,
			maxSize:  10,
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      newProfilesRequest(testdata.GenerateProfiles(5)),
			expected: []Request{newProfilesRequest(testdata.GenerateProfiles(5))},
		},
		{
			name:     "first_empty_second_nil",
			szt:      exporterhelper.RequestSizerTypeItems,
			maxSize:  10,
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      nil,
			expected: []Request{newProfilesRequest(newTestProfiles())},
		},
		{
			name:    "merge_only",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 10,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(4)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(6)),
			expected: []Request{newProfilesRequest(func() pprofile.Profiles {
				profiles := testdata.GenerateProfiles(4)
				testdata.GenerateProfiles(6).ResourceProfiles().MoveAndAppendTo(profiles.ResourceProfiles())
				return profiles
			}())},
		},
		{
			name:    "split_only",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 4,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(10)),
			pr2:     nil,
			expected: []Request{
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(testdata.GenerateProfiles(2)),
			},
		},
		{
			name:    "merge_and_split",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 10,
			pr1:     newProfilesRequest(testdata.GenerateProfiles(8)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(20)),
			expected: []Request{
				newProfilesRequest(func() pprofile.Profiles {
					profiles := testdata.GenerateProfiles(8)
					testdata.GenerateProfiles(2).ResourceProfiles().MoveAndAppendTo(profiles.ResourceProfiles())
					return profiles
				}()),
				newProfilesRequest(testdata.GenerateProfiles(10)),
				newProfilesRequest(testdata.GenerateProfiles(8)),
			},
		},
		{
			name:    "scope_profiles_split",
			szt:     exporterhelper.RequestSizerTypeItems,
			maxSize: 4,
			pr1: newProfilesRequest(func() pprofile.Profiles {
				return testdata.GenerateProfiles(6)
			}()),
			pr2: nil,
			expected: []Request{
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(func() pprofile.Profiles {
					return testdata.GenerateProfiles(2)
				}()),
			},
		},
		{
			name:     "both_requests_empty",
			szt:      exporterhelper.RequestSizerTypeBytes,
			maxSize:  profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(10)),
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      newProfilesRequest(newTestProfiles()),
			expected: []Request{newProfilesRequest(newTestProfiles())},
		},
		{
			name:     "first_request_empty",
			szt:      exporterhelper.RequestSizerTypeBytes,
			maxSize:  profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(10)),
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      newProfilesRequest(testdata.GenerateProfiles(5)),
			expected: []Request{newProfilesRequest(testdata.GenerateProfiles(5))},
		},
		{
			name:     "first_empty_second_nil",
			szt:      exporterhelper.RequestSizerTypeBytes,
			maxSize:  profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(10)),
			pr1:      newProfilesRequest(newTestProfiles()),
			pr2:      nil,
			expected: []Request{newProfilesRequest(newTestProfiles())},
		},
		{
			name:    "merge_only",
			szt:     exporterhelper.RequestSizerTypeBytes,
			maxSize: profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(13)),
			pr1:     newProfilesRequest(testdata.GenerateProfiles(4)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(6)),
			expected: []Request{newProfilesRequest(func() pprofile.Profiles {
				profiles := testdata.GenerateProfiles(4)
				testdata.GenerateProfiles(6).ResourceProfiles().MoveAndAppendTo(profiles.ResourceProfiles())
				return profiles
			}())},
		},
		{
			name:    "split_only",
			szt:     exporterhelper.RequestSizerTypeBytes,
			maxSize: profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(4)),
			pr1:     newProfilesRequest(testdata.GenerateProfiles(0)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(10)),
			expected: []Request{
				newProfilesRequest(testdata.GenerateProfiles(3)),
				newProfilesRequest(testdata.GenerateProfiles(4)),
				newProfilesRequest(testdata.GenerateProfiles(3)),
			},
		},
		{
			name:    "merge_and_split",
			szt:     exporterhelper.RequestSizerTypeBytes,
			maxSize: profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(10)),
			pr1:     newProfilesRequest(testdata.GenerateProfiles(8)),
			pr2:     newProfilesRequest(testdata.GenerateProfiles(20)),
			expected: []Request{
				newProfilesRequest(func() pprofile.Profiles {
					profiles := testdata.GenerateProfiles(7)
					testdata.GenerateProfiles(2).ResourceProfiles().MoveAndAppendTo(profiles.ResourceProfiles())
					return profiles
				}()),
				newProfilesRequest(testdata.GenerateProfiles(10)),
				newProfilesRequest(testdata.GenerateProfiles(9)),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := tt.pr1.MergeSplit(context.Background(), tt.maxSize, tt.szt, tt.pr2)
			require.NoError(t, err)
			require.Len(t, res, len(tt.expected))
			for i, r := range res {
				assert.Equal(t, tt.expected[i].(*profilesRequest).pd.SampleCount(), r.(*profilesRequest).pd.SampleCount(), i)
			}
		})
	}
}

func TestExtractProfiles(t *testing.T) {
	for i := range 10 {
		ld := testdata.GenerateProfiles(10)
		extractedProfiles, _ := extractProfiles(ld, i, &sizer.ProfilesCountSizer{})
		assert.Equal(t, i, extractedProfiles.SampleCount())
		assert.Equal(t, 10-i, ld.SampleCount())
	}
}

func TestMergeSplitManySmallProfiles(t *testing.T) {
	// All requests merge into a single batch.
	merged := []Request{newProfilesRequest(testdata.GenerateProfiles(1))}
	for range 1000 {
		pr2 := newProfilesRequest(testdata.GenerateProfiles(10))
		res, _ := merged[len(merged)-1].MergeSplit(context.Background(), 10000, exporterhelper.RequestSizerTypeItems, pr2)
		merged = append(merged[0:len(merged)-1], res...)
	}
	assert.Len(t, merged, 2)
}

func BenchmarkSplittingBasedOnByteSizeManySmallProfiles(b *testing.B) {
	limit := profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(11000))
	// All requests merge into a single batch.
	b.ReportAllocs()
	for b.Loop() {
		merged := []Request{newProfilesRequest(testdata.GenerateProfiles(10))}
		for range 1000 {
			pr2 := newProfilesRequest(testdata.GenerateProfiles(10))
			res, _ := merged[len(merged)-1].MergeSplit(
				context.Background(),
				limit,
				exporterhelper.RequestSizerTypeBytes,
				pr2,
			)
			merged = append(merged[0:len(merged)-1], res...)
		}
		assert.Len(b, merged, 2)
	}
}

func BenchmarkSplittingBasedOnByteSizeManyProfilesSlightlyAboveLimit(b *testing.B) {
	limit := profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(10000))
	// Every incoming request results in a split.
	b.ReportAllocs()
	for b.Loop() {
		merged := []Request{newProfilesRequest(testdata.GenerateProfiles(0))}
		for range 10 {
			pr2 := newProfilesRequest(testdata.GenerateProfiles(10001))
			res, _ := merged[len(merged)-1].MergeSplit(
				context.Background(),
				limit,
				exporterhelper.RequestSizerTypeBytes,
				pr2,
			)
			assert.Len(b, res, 2)
			merged = append(merged[0:len(merged)-1], res...)
		}
		assert.Len(b, merged, 11)
	}
}

func BenchmarkSplittingBasedOnByteSizeHugeProfiles(b *testing.B) {
	limit := profilesMarshaler.ProfilesSize(testdata.GenerateProfiles(10010))
	// One request splits into many batches.
	b.ReportAllocs()
	for b.Loop() {
		merged := []Request{newProfilesRequest(testdata.GenerateProfiles(0))}
		pr2 := newProfilesRequest(testdata.GenerateProfiles(100000))
		res, _ := merged[len(merged)-1].MergeSplit(
			context.Background(),
			limit,
			exporterhelper.RequestSizerTypeBytes,
			pr2,
		)
		merged = append(merged[0:len(merged)-1], res...)
		assert.Len(b, merged, 10)
	}
}

// profileLabels returns the original payload format of every profile across the given requests, in order.
func profileLabels(reqs []Request) []string {
	var out []string
	for _, r := range reqs {
		rps := r.(*profilesRequest).pd.ResourceProfiles()
		for i := 0; i < rps.Len(); i++ {
			sps := rps.At(i).ScopeProfiles()
			for j := 0; j < sps.Len(); j++ {
				ps := sps.At(j).Profiles()
				for k := 0; k < ps.Len(); k++ {
					out = append(out, ps.At(k).OriginalPayloadFormat())
				}
			}
		}
	}
	return out
}

// addProfile appends a profile holding one sample, labeled through its original payload format.
func addProfile(ps pprofile.ProfilesSlice, label string) {
	p := ps.AppendEmpty()
	p.SetOriginalPayloadFormat(label)
	p.Samples().AppendEmpty().Values().Append(1)
}

func newProfilesWithLabels(labels ...string) pprofile.Profiles {
	pd := newTestProfiles()
	ps := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
	for _, l := range labels {
		addProfile(ps, l)
	}
	return pd
}

func TestMergeSplitProfilesDropsOnlyOversizedProfile(t *testing.T) {
	oversized := strings.Repeat("x", 1000)
	// More profiles than one batch holds, so the scope still has profiles after the pass
	// that drops the oversized one.
	many := make([]string, 30)
	for i := range many {
		many[i] = fmt.Sprintf("profile-%02d", i)
	}

	tests := []struct {
		name         string
		labels       []string
		wantSurvived []string
		wantDropped  int
	}{
		{
			name:         "oversized_first",
			labels:       []string{oversized, "a", "b", "c"},
			wantSurvived: []string{"a", "b", "c"},
			wantDropped:  1,
		},
		{
			name:         "oversized_in_middle",
			labels:       []string{"a", "b", oversized, "c", "d"},
			wantSurvived: []string{"a", "b", "c", "d"},
			wantDropped:  1,
		},
		{
			name:         "oversized_last",
			labels:       []string{"a", "b", "c", oversized},
			wantSurvived: []string{"a", "b", "c"},
			wantDropped:  1,
		},
		{
			name:         "multiple_oversized",
			labels:       []string{"a", oversized, "b", oversized, "c"},
			wantSurvived: []string{"a", "b", "c"},
			wantDropped:  2,
		},
		{
			name:         "oversized_followed_by_several_batches",
			labels:       append([]string{oversized}, many...),
			wantSurvived: many,
			wantDropped:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newProfilesRequest(newProfilesWithLabels(tt.labels...))
			res, err := req.MergeSplit(context.Background(), 100, exporterhelper.RequestSizerTypeBytes, nil)

			wantErr := fmt.Sprintf("single profile exceeds the max size limit, dropping items: %d", tt.wantDropped)
			require.ErrorContains(t, err, wantErr)
			assert.Equal(t, tt.wantSurvived, profileLabels(res),
				"profiles other than the oversized ones must survive")

			for _, r := range res {
				assert.LessOrEqual(t, r.BytesSize(), 100, "no returned batch may exceed max size")
				assert.Equal(t, profilesMarshaler.ProfilesSize(r.(*profilesRequest).pd), r.(*profilesRequest).size(&sizer.ProfilesBytesSizer{}),
					"the cached size must stay exact after dropping profiles")
			}
		})
	}
}

func TestMergeSplitProfilesAllProfilesOversized(t *testing.T) {
	oversized := strings.Repeat("x", 1000)
	req := newProfilesRequest(newProfilesWithLabels(oversized, oversized))

	res, err := req.MergeSplit(context.Background(), 100, exporterhelper.RequestSizerTypeBytes, nil)
	require.ErrorContains(t, err, "single profile exceeds the max size limit, dropping items: 2")
	assert.Empty(t, profileLabels(res), "nothing can be exported when every profile is oversized")
}

func TestMergeSplitProfilesItemlessOversizedRequest(t *testing.T) {
	// Resource attributes alone exceed max size and there is no profile at all, so
	// nothing can be exported and nothing is lost that needs reporting.
	pd := newTestProfiles()
	pd.ResourceProfiles().AppendEmpty().Resource().Attributes().PutStr("big", strings.Repeat("x", 500))
	req := newProfilesRequest(pd)
	require.Greater(t, req.BytesSize(), 100, "precondition: request must start oversized")

	res, err := req.MergeSplit(context.Background(), 100, exporterhelper.RequestSizerTypeBytes, nil)
	require.NoError(t, err, "nothing was lost, so nothing is due to be reported")
	assert.Empty(t, res, "an oversized request holding no profiles must not be returned")
}

func TestMergeSplitProfilesDropsOnlyOversizedAcrossResourcesAndScopes(t *testing.T) {
	// Only the oversized profile is dropped; profiles in the other scope and resource
	// must survive intact.
	oversized := strings.Repeat("x", 1000)
	pd := newTestProfiles()
	rp1 := pd.ResourceProfiles().AppendEmpty()
	addProfile(rp1.ScopeProfiles().AppendEmpty().Profiles(), oversized)
	addProfile(rp1.ScopeProfiles().AppendEmpty().Profiles(), "second_scope")
	addProfile(pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles(), "second_resource")
	require.Equal(t, 3, pd.SampleCount(), "precondition: three samples")

	res, err := newProfilesRequest(pd).MergeSplit(context.Background(), 100, exporterhelper.RequestSizerTypeBytes, nil)
	require.ErrorContains(t, err, "single profile exceeds the max size limit, dropping items: 1")
	assert.ElementsMatch(t, []string{"second_scope", "second_resource"}, profileLabels(res),
		"profiles in the other scope and resource must survive")
}

func TestMergeSplitProfilesEmptyOversizedResourceDoesNotStopSplitting(t *testing.T) {
	// A resource with big attributes and no profiles must not stop splitting of the
	// profiles behind it, and no sample may be reported as dropped.
	pd := newTestProfiles()
	empty := pd.ResourceProfiles().AppendEmpty()
	empty.Resource().Attributes().PutStr("big", strings.Repeat("B", 400))
	empty.ScopeProfiles().AppendEmpty()
	ps := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
	for range 12 {
		addProfile(ps, strings.Repeat("v", 40))
	}
	req := newProfilesRequest(pd).(*profilesRequest)
	require.Equal(t, 12, req.pd.SampleCount(), "precondition: twelve profiles that each fit")
	require.Greater(t, req.BytesSize(), 100, "precondition: request starts oversized")

	res, err := req.MergeSplit(context.Background(), 100, exporterhelper.RequestSizerTypeBytes, nil)
	require.NoError(t, err, "no profile is oversized, so nothing should be reported")

	survived := 0
	for _, r := range res {
		pr := r.(*profilesRequest)
		survived += pr.pd.SampleCount()
		assert.LessOrEqual(t, profilesMarshaler.ProfilesSize(pr.pd), 100, "no batch may exceed max size")
		assert.Equal(t, profilesMarshaler.ProfilesSize(pr.pd), pr.size(&sizer.ProfilesBytesSizer{}),
			"the cached size must stay exact after removing a profile-less resource")
	}
	assert.Equal(t, 12, survived, "every sample must survive")
}

func TestMergeSplitProfilesStopsWhenNoProgressIsPossible(t *testing.T) {
	// The resource attributes alone fill max size exactly, so no scope or profile can be
	// added to any batch. Splitting must stop instead of looping, and must not return a
	// batch larger than max size.
	const maxSize = 300
	pd := newTestProfiles()
	rp := pd.ResourceProfiles().AppendEmpty()
	for pad := 0; ; pad++ {
		rp.Resource().Attributes().PutStr("pad", strings.Repeat("p", pad))
		if profilesMarshaler.ProfilesSize(pd) == maxSize {
			break
		}
	}
	ps := rp.ScopeProfiles().AppendEmpty().Profiles()
	addProfile(ps, "first")
	addProfile(ps, "second")

	res, err := newProfilesRequest(pd).MergeSplit(context.Background(), maxSize, exporterhelper.RequestSizerTypeBytes, nil)
	require.ErrorContains(t, err, "request size is greater than max size and cannot be split further, dropping items: 2")
	assert.Empty(t, res, "samples that cannot fit any batch must not be returned")
}

// addDictionaryStrings fills the profiles dictionary so that it takes a meaningful number of bytes.
func addDictionaryStrings(pd pprofile.Profiles, count, length int) {
	for i := range count {
		pd.Dictionary().StringTable().Append(fmt.Sprintf("%0*d", length, i))
	}
}

func TestExtractProfilesDictionaryExceedsCapacity(t *testing.T) {
	// The dictionary alone is larger than the capacity, so nothing may be extracted and
	// nothing may be removed from the source, not even a profile that is too big for any batch.
	const capacity = 100
	pd := newTestProfiles()
	addDictionaryStrings(pd, 1, 500)
	ps := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
	addProfile(ps, strings.Repeat("x", 1000))
	addProfile(ps, "small")
	sz := &sizer.ProfilesBytesSizer{}
	require.GreaterOrEqual(t, sz.ProfilesSize(pd), capacity, "precondition: dictionary alone exceeds capacity")

	dest, removedSize := extractProfiles(pd, capacity, sz)
	assert.Zero(t, removedSize)
	assert.Zero(t, dest.ResourceProfiles().Len())
	assert.Equal(t, 2, pd.SampleCount(), "the source must be left untouched")
}

// pruneDictionary returns a copy of pd that keeps only the dictionary entries it references.
func pruneDictionary(t *testing.T, pd pprofile.Profiles) pprofile.Profiles {
	cp := newTestProfiles()
	pd.Dictionary().CopyTo(cp.Dictionary())
	pd.ResourceProfiles().CopyTo(cp.ResourceProfiles())
	pruned := newTestProfiles()
	require.NoError(t, cp.MergeTo(pruned))
	return pruned
}

// newTestProfiles returns empty profiles holding the zero dictionary entries that receivers now require.
func newTestProfiles() pprofile.Profiles {
	pd := pprofile.NewProfiles()
	_ = pprofile.NewProfiles().MergeTo(pd)
	return pd
}

func TestMergeSplitProfilesDictionary(t *testing.T) {
	withDictionary := func() pprofile.Profiles {
		pd := newTestProfiles()
		addDictionaryStrings(pd, 5, 20)
		ps := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
		for range 12 {
			addProfile(ps, strings.Repeat("v", 40))
		}
		return pd
	}

	tests := []struct {
		name        string
		newProfiles func() pprofile.Profiles
		maxSize     int
		wantErr     string
		minBatches  int
		wantSamples int  // samples expected across all returned batches
		exactSizes  bool // every batch fits max size and its cached size is exact
		wantPruned  bool // every batch drops the unreferenced dictionary strings
	}{
		{
			// Every batch carries a copy of the dictionary, so it has to count towards max size.
			name:        "dictionary_counts_towards_max_size",
			newProfiles: withDictionary,
			maxSize:     300,
			minBatches:  2,
			wantSamples: 12,
			exactSizes:  true,
		},
		{
			// Every batch cut from the source must carry only the dictionary entries it references.
			name:        "batches_drop_unreferenced_entries",
			newProfiles: withDictionary,
			maxSize:     300,
			minBatches:  2,
			wantSamples: 12,
			exactSizes:  true,
			wantPruned:  true,
		},
		{
			// The dictionary alone is bigger than max size, so no batch can ever hold it.
			name: "dictionary_larger_than_max_size",
			newProfiles: func() pprofile.Profiles {
				pd := newTestProfiles()
				addDictionaryStrings(pd, 1, 500)
				ps := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
				addProfile(ps, "first")
				addProfile(ps, "second")
				return pd
			},
			maxSize: 100,
			wantErr: "cannot be split further",
		},
		{
			// A sample pointing past the end of the attribute table makes the dictionary pruning
			// fail. The batches must still be returned unpruned instead of being lost.
			name: "pruning_failure_keeps_samples",
			newProfiles: func() pprofile.Profiles {
				labels := make([]string, 30)
				for i := range labels {
					labels[i] = fmt.Sprintf("profile-%02d", i)
				}
				pd := newProfilesWithLabels(labels...)
				pd.ResourceProfiles().At(0).ScopeProfiles().At(0).Profiles().At(0).Samples().At(0).AttributeIndices().Append(99)
				return pd
			},
			maxSize:     100,
			wantSamples: 30,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pd := tt.newProfiles()
			total := pd.Dictionary().StringTable().Len()
			require.Greater(t, profilesMarshaler.ProfilesSize(pd), tt.maxSize, "precondition: request starts oversized")

			res, err := newProfilesRequest(pd).MergeSplit(context.Background(), tt.maxSize, exporterhelper.RequestSizerTypeBytes, nil)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.GreaterOrEqual(t, len(res), tt.minBatches)
			if tt.wantSamples == 0 {
				assert.Empty(t, res, "nothing can fit in a batch, so nothing may be returned")
			}

			survived := 0
			for _, r := range res {
				pr := r.(*profilesRequest)
				survived += pr.pd.SampleCount()
				if tt.exactSizes {
					assert.LessOrEqual(t, profilesMarshaler.ProfilesSize(pr.pd), tt.maxSize, "no batch may exceed max size")
					assert.Equal(t, profilesMarshaler.ProfilesSize(pr.pd), pr.size(&sizer.ProfilesBytesSizer{}),
						"the cached size must match a freshly computed size")
				}
				if tt.wantPruned {
					assert.Less(t, pr.pd.Dictionary().StringTable().Len(), total, "batch must not carry unreferenced strings")
				}
			}
			assert.Equal(t, tt.wantSamples, survived, "every sample must survive")
		})
	}
}

// TestMergeSplitProfilesRemainderNotLeftInReceiver pins the ownership contract of
// split: the leftover batch must be a new request holding its own pdata state,
// never the receiver. Returning the receiver makes the batching queue release
// data that is still queued when the earlier batch's done callback unrefs it.
func TestMergeSplitProfilesRemainderNotLeftInReceiver(t *testing.T) {
	first := []string{"a0", "a1", "a2", "a3", "a4"}
	second := []string{"b0", "b1", "b2", "b3", "b4", "b5", "b6", "b7"}
	all := append(append([]string{}, first...), second...)

	dictionaryLabels := make([]string, 12)
	for i := range dictionaryLabels {
		dictionaryLabels[i] = strings.Repeat("v", 40)
	}
	failureLabels := make([]string, 30)
	for i := range failureLabels {
		failureLabels[i] = fmt.Sprintf("profile-%02d", i)
	}

	withDictionary := func() pprofile.Profiles {
		pd := newTestProfiles()
		addDictionaryStrings(pd, 5, 20)
		ps := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
		for range 12 {
			addProfile(ps, strings.Repeat("v", 40))
		}
		return pd
	}
	withPruningFailure := func() pprofile.Profiles {
		pd := newProfilesWithLabels(failureLabels...)
		addDictionaryStrings(pd, 5, 5)
		// Put the invalid index on the last profile so the earlier batches prune
		// normally and the leftover is the one whose pruning fails.
		pd.ResourceProfiles().At(0).ScopeProfiles().At(0).Profiles().At(len(failureLabels) - 1).Samples().At(0).AttributeIndices().Append(99)
		return pd
	}

	tests := []struct {
		name         string
		szt          exporterhelper.RequestSizerType
		maxSize      int
		pr1          Request
		pr2          Request
		wantLabels   []string
		wantSamples  int
		wantPruned   bool
		wantUnpruned bool
	}{
		{
			name:        "items_5_plus_8_max_10",
			szt:         exporterhelper.RequestSizerTypeItems,
			maxSize:     10,
			pr1:         newProfilesRequest(newProfilesWithLabels(first...)),
			pr2:         newProfilesRequest(newProfilesWithLabels(second...)),
			wantLabels:  all,
			wantSamples: 13,
		},
		{
			// A max size shaped like a ten-profile batch forces at least one split
			// without pinning exact byte-boundary sample counts.
			name:        "bytes_5_plus_8",
			szt:         exporterhelper.RequestSizerTypeBytes,
			maxSize:     profilesMarshaler.ProfilesSize(newProfilesWithLabels(all[:10]...)),
			pr1:         newProfilesRequest(newProfilesWithLabels(first...)),
			pr2:         newProfilesRequest(newProfilesWithLabels(second...)),
			wantLabels:  all,
			wantSamples: 13,
		},
		{
			// The leftover keeps only the dictionary entries it references.
			name:        "dictionary_pruned_remainder",
			szt:         exporterhelper.RequestSizerTypeBytes,
			maxSize:     300,
			pr1:         newProfilesRequest(withDictionary()),
			wantLabels:  dictionaryLabels,
			wantSamples: 12,
			wantPruned:  true,
		},
		{
			// A sample pointing past the end of the attribute table makes dictionary
			// pruning fail. The leftover must still be independent and unpruned.
			name:         "pruning_failure_remainder_independent",
			szt:          exporterhelper.RequestSizerTypeBytes,
			maxSize:      300,
			pr1:          newProfilesRequest(withPruningFailure()),
			wantLabels:   failureLabels,
			wantSamples:  30,
			wantUnpruned: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pr1 := tt.pr1.(*profilesRequest)
			totalDictionary := pr1.pd.Dictionary().StringTable().Len()

			res, err := tt.pr1.MergeSplit(context.Background(), tt.maxSize, tt.szt, tt.pr2)
			require.NoError(t, err)
			require.GreaterOrEqual(t, len(res), 2, "split must produce a remainder batch")

			last := res[len(res)-1].(*profilesRequest)
			assert.NotSame(t, tt.pr1, last, "the remainder must not be the receiver")
			assert.Zero(t, pr1.pd.SampleCount(), "the receiver must be left empty")
			assert.Equal(t, tt.wantLabels, profileLabels(res), "every profile must survive in order")

			survived := 0
			for _, r := range res {
				survived += r.(*profilesRequest).pd.SampleCount()
			}
			assert.Equal(t, tt.wantSamples, survived, "every sample must survive")

			if tt.wantPruned {
				assert.Less(t, last.pd.Dictionary().StringTable().Len(), totalDictionary,
					"the remainder must drop unreferenced dictionary entries")
			}
			if tt.wantUnpruned {
				assert.Equal(t, totalDictionary, last.pd.Dictionary().StringTable().Len(),
					"a failed prune must leave the remainder's dictionary intact")
			}

			for i, r := range res {
				pr := r.(*profilesRequest)
				if tt.szt == exporterhelper.RequestSizerTypeBytes {
					assert.LessOrEqual(t, profilesMarshaler.ProfilesSize(pr.pd), tt.maxSize, "batch %d must not exceed max size", i)
					assert.Equal(t, profilesMarshaler.ProfilesSize(pr.pd), pr.size(&sizer.ProfilesBytesSizer{}),
						"batch %d byte cache must match a recompute", i)
					continue
				}
				assert.Equal(t, pr.pd.SampleCount(), pr.size(&sizer.ProfilesCountSizer{}),
					"batch %d item cache must match a recompute", i)
			}

			if tt.szt == exporterhelper.RequestSizerTypeBytes {
				dst := pprofile.NewProfiles()
				pr1.pd.CopyTo(dst)
				freshReceiver := newProfilesRequest(dst).(*profilesRequest)
				assert.Equal(t, freshReceiver.size(&sizer.ProfilesBytesSizer{}), pr1.size(&sizer.ProfilesBytesSizer{}),
					"receiver byte cache must match its emptied content")
			} else {
				assert.Zero(t, pr1.size(&sizer.ProfilesCountSizer{}), "receiver item cache must match its emptied content")
			}
		})
	}
}
