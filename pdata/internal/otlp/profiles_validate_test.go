// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/pdata/internal"
)

func TestValidateProfilesReferences_MissingZeroEntries(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mutate  func(dict *internal.ProfilesDictionary, profile *internal.Profile)
		wantErr string
	}{
		{
			name: "index 0 of singular fields is not set",
			mutate: func(dict *internal.ProfilesDictionary, profile *internal.Profile) {
				dict.FunctionTable = append(dict.FunctionTable, internal.NewFunction())
				location := internal.NewLocation()
				location.Lines = append(location.Lines, internal.NewLine())
				dict.LocationTable = append(dict.LocationTable, location)
				profile.Samples = append(profile.Samples, internal.NewSample())
			},
		},
		{
			name: "index 0 in an attribute list is a reference",
			mutate: func(_ *internal.ProfilesDictionary, profile *internal.Profile) {
				profile.AttributeIndices = []int32{0}
			},
			wantErr: "resource profiles 0 scope profiles 0 profile 0: attribute index 0 out of bounds [0, 0)",
		},
		{
			name: "index 0 in a location list is a reference",
			mutate: func(dict *internal.ProfilesDictionary, _ *internal.Profile) {
				stack := internal.NewStack()
				stack.LocationIndices = []int32{0}
				dict.StackTable = append(dict.StackTable, stack)
			},
			wantErr: "dictionary: stack table 0: location index 0 out of bounds [0, 0)",
		},
		{
			name: "negative index",
			mutate: func(_ *internal.ProfilesDictionary, profile *internal.Profile) {
				profile.SampleType.TypeStrindex = -1
			},
			wantErr: "resource profiles 0 scope profiles 0 profile 0: sample type: string index -1 out of bounds [0, 1)",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			profile := internal.NewProfile()
			scope := internal.NewScopeProfiles()
			scope.Profiles = append(scope.Profiles, profile)
			resource := internal.NewResourceProfiles()
			resource.ScopeProfiles = append(resource.ScopeProfiles, scope)
			dict := internal.NewProfilesDictionary()
			tt.mutate(dict, profile)

			err := ValidateProfilesReferences(dict, []*internal.ResourceProfiles{resource})
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.wantErr)
		})
	}
}
