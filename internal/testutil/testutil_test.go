// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAvailableLocalAddress(t *testing.T) {
	endpoint := GetAvailableLocalAddress(t)

	// Endpoint should be free.
	ln0, err := net.Listen("tcp", endpoint)
	require.NoError(t, err)
	require.NotNil(t, ln0)
	t.Cleanup(func() {
		assert.NoError(t, ln0.Close())
	})

	// Ensure that the endpoint wasn't something like ":0" by checking that a
	// second listener will fail.
	ln1, err := net.Listen("tcp", endpoint)
	require.Error(t, err)
	require.Nil(t, ln1)
}

func TestIsFIPS140Only(t *testing.T) {
	tests := []struct {
		godebug string
		want    bool
	}{
		{godebug: "", want: false},
		{godebug: "fips140=only", want: true},
		{godebug: "asyncpreemptoff=1,fips140=only", want: true},
		{godebug: "notfips140=only", want: false},
		{godebug: "fips140=onlyish", want: false},
		{godebug: "fips140=on", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.godebug, func(t *testing.T) {
			assert.Equal(t, tt.want, IsFIPS140Only(tt.godebug))
		})
	}
}

func TestSkipIfFIPSOnly(t *testing.T) {
	t.Setenv("GODEBUG", "fips140=only")
	t.Run("skips", func(t *testing.T) {
		SkipIfFIPSOnly(t, "test requires non-FIPS algorithms")
		t.Fatal("SkipIfFIPSOnly did not skip the test")
	})
}

func TestGetAvailableLocalIpv6Address(t *testing.T) {
	endpoint := GetAvailableLocalIPv6Address(t)

	// Endpoint should be free.
	ln0, err := net.Listen("tcp", endpoint)
	require.NoError(t, err)
	require.NotNil(t, ln0)
	t.Cleanup(func() {
		assert.NoError(t, ln0.Close())
	})

	// Ensure that the endpoint wasn't something like ":0" by checking that a
	// second listener will fail.
	ln1, err := net.Listen("tcp", endpoint)
	require.Error(t, err)
	require.Nil(t, ln1)
}

func TestCreateExclusionsList(t *testing.T) {
	// Test two examples of typical output from "netsh interface ipv4 show excludedportrange protocol=tcp"
	emptyExclusionsText := `

Protocol tcp Port Exclusion Ranges

Start Port    End Port
----------    --------

* - Administered port exclusions.`

	exclusionsText := `

Start Port    End Port
----------    --------
     49697       49796
     49797       49896

* - Administered port exclusions.
`
	exclusions := createExclusionsList(t, exclusionsText)
	require.Len(t, exclusions, 2)

	emptyExclusions := createExclusionsList(t, emptyExclusionsText)
	require.Empty(t, emptyExclusions)
}
