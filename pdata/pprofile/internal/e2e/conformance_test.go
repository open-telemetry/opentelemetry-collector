// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package e2e checks pprofile results against the Profiles signal spec. It is a
// separate module so that profcheck is not a dependency of pdata/pprofile.
package e2e

import (
	"testing"

	"github.com/open-telemetry/sig-profiling/profcheck"
	"github.com/stretchr/testify/require"
	profilespb "go.opentelemetry.io/proto/otlp/profiles/v1development"
	"google.golang.org/protobuf/proto"

	"go.opentelemetry.io/collector/pdata/internal"
	"go.opentelemetry.io/collector/pdata/internal/otlp"
	"go.opentelemetry.io/collector/pdata/pprofile"
)

func TestProfilesMergeTo_Conformance(t *testing.T) {
	for _, tt := range []struct {
		name  string
		build func(src pprofile.Profiles)
	}{
		{
			name:  "profile types and attributes",
			build: buildTypesAndAttributes,
		},
		{
			name:  "unreferenced dictionary entries",
			build: buildUnreferencedEntries,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for name, dest := range map[string]pprofile.Profiles{
				"seeded": newConformantProfiles(),
				"empty":  pprofile.NewProfiles(),
			} {
				t.Run(name, func(t *testing.T) {
					src := newConformantProfiles()
					tt.build(src)

					require.NoError(t, src.MergeTo(dest))
					require.Equal(t, 1, dest.ResourceProfiles().Len())
					assertConformant(t, dest)
				})
			}
		})
	}
}

// buildTypesAndAttributes adds a profile with sample and period types and an
// attribute, next to strings nothing references.
func buildTypesAndAttributes(p pprofile.Profiles) {
	d := p.Dictionary()
	addString(d, "unrelated-1")
	addString(d, "unrelated-2")

	prof := addProfile(p)
	prof.SampleType().SetTypeStrindex(addString(d, "sample-type"))
	prof.SampleType().SetUnitStrindex(addString(d, "sample-unit"))
	prof.PeriodType().SetTypeStrindex(addString(d, "period-type"))
	prof.PeriodType().SetUnitStrindex(addString(d, "period-unit"))

	prof.AttributeIndices().Append(int32(d.AttributeTable().Len()))
	attr := d.AttributeTable().AppendEmpty()
	attr.SetKeyStrindex(addString(d, "attribute-key"))
	attr.SetUnitStrindex(addString(d, "attribute-unit"))
	attr.Value().SetStr("AnyValue")
}

// buildUnreferencedEntries adds one chain of entries that no profile
// references, and one that is referenced by a sample and a profile attribute.
func buildUnreferencedEntries(p pprofile.Profiles) {
	d := p.Dictionary()
	addStack(d, "unused")
	addAttribute(d, "unused")

	prof := addProfile(p)
	prof.AttributeIndices().Append(addAttribute(d, "used"))
	sample := prof.Samples().AppendEmpty()
	sample.SetStackIndex(addStack(d, "used"))
	sample.Values().Append(1)
}

// newConformantProfiles returns a Profiles with the index 0 entry that the spec
// requires in every dictionary table.
func newConformantProfiles() pprofile.Profiles {
	p := pprofile.NewProfiles()
	otlp.EnsureProfilesDictionaryZeroEntries(&internal.GetProfilesOrig(internal.ProfilesWrapper(p)).Dictionary)
	return p
}

func addProfile(p pprofile.Profiles) pprofile.Profile {
	return p.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles().AppendEmpty()
}

func addString(d pprofile.ProfilesDictionary, s string) int32 {
	d.StringTable().Append(s)
	return int32(d.StringTable().Len() - 1)
}

func addAttribute(d pprofile.ProfilesDictionary, prefix string) int32 {
	attr := d.AttributeTable().AppendEmpty()
	attr.SetKeyStrindex(addString(d, prefix+"-key"))
	attr.Value().SetStr(prefix + "-value")
	return int32(d.AttributeTable().Len() - 1)
}

// addStack adds a stack -> location -> {mapping, function} chain.
func addStack(d pprofile.ProfilesDictionary, prefix string) int32 {
	d.FunctionTable().AppendEmpty().SetNameStrindex(addString(d, prefix+"-function"))
	d.MappingTable().AppendEmpty().SetFilenameStrindex(addString(d, prefix+"-file"))
	loc := d.LocationTable().AppendEmpty()
	loc.SetMappingIndex(int32(d.MappingTable().Len() - 1))
	loc.Lines().AppendEmpty().SetFunctionIndex(int32(d.FunctionTable().Len() - 1))
	d.StackTable().AppendEmpty().LocationIndices().Append(int32(d.LocationTable().Len() - 1))
	return int32(d.StackTable().Len() - 1)
}

// assertConformant asserts that p conforms to the Profiles signal spec, with
// every optional profcheck check enabled.
//
// profcheck works on the generated OTLP protobuf types, so p is round-tripped
// through the wire format. It is marshaled directly instead of with
// pprofile.ProtoMarshaler, which first rewrites attribute strings into string
// table references and could change the dictionary under test.
func assertConformant(tb testing.TB, p pprofile.Profiles) {
	tb.Helper()

	orig := internal.GetProfilesOrig(internal.ProfilesWrapper(p))
	buf := make([]byte, orig.SizeProto())
	orig.MarshalProto(buf)

	var data profilespb.ProfilesData
	require.NoError(tb, proto.Unmarshal(buf, &data))

	require.NoError(tb, profcheck.ConformanceChecker{
		CheckDictionaryDuplicates: true,
		CheckSampleTimestampShape: true,
		CheckDictionaryOrphans:    true,
	}.Check(&data))
}
