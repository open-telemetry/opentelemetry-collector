// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pprofileotlp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gootlpcollectorprofiles "go.opentelemetry.io/proto/slim/otlp/collector/profiles/v1development"
	goproto "google.golang.org/protobuf/proto"

	"go.opentelemetry.io/collector/pdata/internal/otlp"
	"go.opentelemetry.io/collector/pdata/pprofile"
)

var (
	_ json.Unmarshaler = ExportRequest{}
	_ json.Marshaler   = ExportRequest{}
)

var profilesRequestJSON = []byte(`
	{
		"resourceProfiles": [
			{
				"resource": {},
				"scopeProfiles": [
					{
						"scope": {},
						"profiles": [
							{
								"sampleType": {},
								"samples": [
									{
										"stackIndex": 1
									}
								],
								"periodType": {}
							}
						]
					}
				]
			}
		],
		"dictionary": {
			"mappingTable": [{}],
			"locationTable": [{}],
			"functionTable": [{}],
			"linkTable": [{}],
			"stringTable": [""],
			"attributeTable": [{"value": {}}],
			"stackTable": [{}, {}]
		}
	}`)

func TestRequestToPData(t *testing.T) {
	tr := NewExportRequest()
	assert.Equal(t, 0, tr.Profiles().SampleCount())
	tr.Profiles().ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles().AppendEmpty().Samples().AppendEmpty()
	assert.Equal(t, 1, tr.Profiles().SampleCount())
}

func TestRequestJSON(t *testing.T) {
	tr := NewExportRequest()
	require.NoError(t, tr.UnmarshalJSON(profilesRequestJSON))
	assert.Equal(t, int32(1), tr.Profiles().ResourceProfiles().At(0).ScopeProfiles().At(0).Profiles().At(0).Samples().At(0).StackIndex())

	got, err := tr.MarshalJSON()
	require.NoError(t, err)
	assert.Equal(t, strings.Join(strings.Fields(string(profilesRequestJSON)), ""), string(got))
}

func TestRequestUnmarshalProtoInvalid(t *testing.T) {
	tr := NewExportRequest()
	err := tr.UnmarshalProto([]byte{0xFF, 0xFF, 0xFF})
	require.Error(t, err)
}

func TestRequestUnmarshalJSONInvalid(t *testing.T) {
	tr := NewExportRequest()
	err := tr.UnmarshalJSON([]byte(`{"resourceProfiles":`))
	require.Error(t, err)
}

func TestProfilesProtoWireCompatibility(t *testing.T) {
	// This test verifies that OTLP ProtoBufs generated using goproto lib in
	// opentelemetry-proto repository OTLP ProtoBufs generated using gogoproto lib in
	// this repository are wire compatible.
	pd := NewExportRequestFromProfiles(generateProfiles())
	pd.Profiles().MarkReadOnly()

	// Marshal its underlying ProtoBuf to wire.
	wire1, err := pd.MarshalProto()
	require.NoError(t, err)
	assert.NotNil(t, wire1)

	// Unmarshal from the wire to OTLP Protobuf in goproto's representation.
	var goprotoMessage gootlpcollectorprofiles.ExportProfilesServiceRequest
	err = goproto.Unmarshal(wire1, &goprotoMessage)
	require.NoError(t, err)

	// Marshal to the wire again.
	wire2, err := goproto.Marshal(&goprotoMessage)
	require.NoError(t, err)
	assert.NotNil(t, wire2)

	// Unmarshal from the wire into gogoproto's representation.
	pd2 := NewExportRequest()
	err = pd2.UnmarshalProto(wire2)
	require.NoError(t, err)

	// Now compare that the original and final ProtoBuf messages are the same.
	// This proves that goproto and gogoproto marshaling/unmarshaling are wire compatible.
	// Migration logic will run, so run it on the original message as well.
	otlp.MigrateProfiles(pd.orig.ResourceProfiles)
	requireProfilesEqualIgnoringAppendedStrings(t, pd.Profiles(), pd2.Profiles())
}

func generateProfiles() pprofile.Profiles {
	profiles := pprofile.NewProfiles()

	// Every dictionary table must hold the zero value at index 0, so that an
	// unset index resolves to nothing.
	dic := profiles.Dictionary()
	dic.StringTable().Append("")
	dic.AttributeTable().AppendEmpty()
	dic.MappingTable().AppendEmpty()
	dic.LocationTable().AppendEmpty()
	dic.FunctionTable().AppendEmpty()
	dic.LinkTable().AppendEmpty()
	dic.StackTable().AppendEmpty()

	dic.LocationTable().AppendEmpty().SetAddress(1)
	dic.StackTable().AppendEmpty().LocationIndices().Append(1)

	rp := profiles.ResourceProfiles().AppendEmpty()
	rp.Resource().Attributes().PutStr("service.name", "checkout")
	sp := rp.ScopeProfiles().AppendEmpty()
	sp.Scope().SetName("test-scope")
	sp.Scope().Attributes().PutStr("scope.attr", "scope-value")
	sp.Profiles().AppendEmpty().Samples().AppendEmpty().SetStackIndex(1)
	return profiles
}

// Marshaling appends attribute strings to the dictionary and unmarshaling inlines
// them again without pruning, so got's string table is want's plus an unused tail.
func requireProfilesEqualIgnoringAppendedStrings(t *testing.T, want, got pprofile.Profiles) {
	t.Helper()
	w, g := pprofile.NewProfiles(), pprofile.NewProfiles()
	want.CopyTo(w)
	got.CopyTo(g)
	wantStrings, gotStrings := w.Dictionary().StringTable(), g.Dictionary().StringTable()
	require.GreaterOrEqual(t, gotStrings.Len(), wantStrings.Len())
	gotStrings.FromRaw(gotStrings.AsRaw()[:wantStrings.Len()])
	require.Equal(t, w, g)
}

func TestSanitizeUTF8(t *testing.T) {
	pd := pprofile.NewProfiles()
	pd.Dictionary().StringTable().Append("", "bad\xff")
	rp := pd.ResourceProfiles().AppendEmpty()
	rp.Resource().Attributes().PutStr("bad\xff", "bad\xff")
	sp := rp.ScopeProfiles().AppendEmpty()
	sp.Scope().SetName("scope\xff")
	sp.Profiles().AppendEmpty().SetOriginalPayloadFormat("format\xff")

	NewExportRequestFromProfiles(pd).SanitizeUTF8()

	expected := pprofile.NewProfiles()
	expected.Dictionary().StringTable().Append("", "bad�")
	erp := expected.ResourceProfiles().AppendEmpty()
	erp.Resource().Attributes().PutStr("bad�", "bad�")
	esp := erp.ScopeProfiles().AppendEmpty()
	esp.Scope().SetName("scope�")
	esp.Profiles().AppendEmpty().SetOriginalPayloadFormat("format�")
	assert.Equal(t, expected, pd)
}

func TestSanitizeUTF8ReadOnly(t *testing.T) {
	pd := pprofile.NewProfiles()
	pd.Dictionary().StringTable().Append("bad\xff")
	pd.MarkReadOnly()
	assert.Panics(t, func() { NewExportRequestFromProfiles(pd).SanitizeUTF8() })
}

func TestRejectInvalidUTF8(t *testing.T) {
	t.Run("invalid dictionary", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		pd.Dictionary().StringTable().Append(string([]byte{0xff}))
		profiles := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
		profiles.AppendEmpty().Samples().AppendEmpty()

		assert.False(t, NewExportRequestFromProfiles(pd).ValidateUTF8())
		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.SampleCount())
	})

	t.Run("invalid resource", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		rp := pd.ResourceProfiles().AppendEmpty()
		rp.Resource().Attributes().PutStr("bad", string([]byte{0xff}))
		rp.ScopeProfiles().AppendEmpty().Profiles().AppendEmpty().Samples().AppendEmpty()

		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.SampleCount())
	})

	t.Run("invalid scope", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		sp := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty()
		sp.Scope().SetName(string([]byte{0xff}))
		sp.Profiles().AppendEmpty().Samples().AppendEmpty()

		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.SampleCount())
	})

	t.Run("invalid resource schema url", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		rp := pd.ResourceProfiles().AppendEmpty()
		rp.SetSchemaUrl(string([]byte{0xff}))
		rp.ScopeProfiles().AppendEmpty().Profiles().AppendEmpty().Samples().AppendEmpty()

		assert.False(t, NewExportRequestFromProfiles(pd).ValidateUTF8())
		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.SampleCount())
	})

	t.Run("invalid scope schema url", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		sp := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty()
		sp.SetSchemaUrl(string([]byte{0xff}))
		sp.Profiles().AppendEmpty().Samples().AppendEmpty()

		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.SampleCount())
	})

	t.Run("invalid profile", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		profiles := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles()
		profiles.AppendEmpty().Samples().AppendEmpty()
		bad := profiles.AppendEmpty()
		bad.SetOriginalPayloadFormat(string([]byte{0xff}))
		bad.Samples().AppendEmpty()
		bad.Samples().AppendEmpty()
		bad.Samples().AppendEmpty()

		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 1, pd.ProfileCount())
		assert.Equal(t, 1, pd.SampleCount())
	})

	t.Run("invalid scope with multi-sample profiles", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		sp := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty()
		sp.Scope().SetName(string([]byte{0xff}))
		for range 2 {
			p := sp.Profiles().AppendEmpty()
			p.Samples().AppendEmpty()
			p.Samples().AppendEmpty()
		}

		assert.Equal(t, 2, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.ProfileCount())
	})

	t.Run("empty containers are kept", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		pd.ResourceProfiles().AppendEmpty()
		pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty()

		assert.Equal(t, 0, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 2, pd.ResourceProfiles().Len())
		assert.Equal(t, 1, pd.ResourceProfiles().At(1).ScopeProfiles().Len())
	})

	t.Run("emptied containers are dropped", func(t *testing.T) {
		pd := pprofile.NewProfiles()
		bad := pd.ResourceProfiles().AppendEmpty().ScopeProfiles().AppendEmpty().Profiles().AppendEmpty()
		bad.SetOriginalPayloadFormat(string([]byte{0xff}))

		assert.Equal(t, 1, NewExportRequestFromProfiles(pd).RejectInvalidUTF8())
		assert.Equal(t, 0, pd.ResourceProfiles().Len())
	})
}

func BenchmarkRejectInvalidUTF8(b *testing.B) {
	const (
		profiles          = 10_000
		dictionaryStrings = 1_000
	)
	newRequest := func(invalidEvery int) ExportRequest {
		req := generateProfilesRequest()
		pd := req.Profiles()
		st := pd.Dictionary().StringTable()
		st.EnsureCapacity(dictionaryStrings)
		for range dictionaryStrings {
			st.Append("github.com/example/service/internal/handler.(*Server).ServeHTTP")
		}
		rp := pd.ResourceProfiles().AppendEmpty()
		rp.Resource().Attributes().PutStr("service.name", "svc")
		sp := rp.ScopeProfiles().AppendEmpty()
		sp.Scope().SetName("scope")
		ps := sp.Profiles()
		ps.EnsureCapacity(profiles)
		for i := range profiles {
			profile := ps.AppendEmpty()
			format := "pprof"
			if invalidEvery > 0 && i%invalidEvery == 0 {
				format = "pprof\xff"
			}
			profile.SetOriginalPayloadFormat(format)
			profile.Samples().AppendEmpty().Values().Append(1, 2, 3)
		}
		return req
	}

	for _, bc := range []struct {
		name         string
		invalidEvery int
		want         int
	}{
		{name: "AllValid", invalidEvery: 0, want: 0},
		{name: "OneInvalid", invalidEvery: profiles, want: 1},
		{name: "AllInvalid", invalidEvery: 1, want: profiles},
	} {
		b.Run(bc.name, func(b *testing.B) {
			req := newRequest(bc.invalidEvery)
			b.ReportAllocs()
			for b.Loop() {
				if got := req.RejectInvalidUTF8(); got != bc.want {
					b.Fatalf("rejected %d, want %d", got, bc.want)
				}
				if bc.invalidEvery > 0 {
					// Rejection removed the invalid items, so build the request again.
					b.StopTimer()
					req = newRequest(bc.invalidEvery)
					b.StartTimer()
				}
			}
		})
	}
}
