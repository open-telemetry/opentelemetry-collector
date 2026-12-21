// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package request_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requesttest"
)

func TestItemsSizer(t *testing.T) {
	sz := request.NewItemsSizer()
	assert.EqualValues(t, 3, sz.Sizeof(&requesttest.FakeRequest{Items: 3}))
}

func TestSizeTypeUnmarshalText(t *testing.T) {
	var sizer request.SizerType
	require.NoError(t, sizer.UnmarshalText([]byte("bytes")))
	require.NoError(t, sizer.UnmarshalText([]byte("items")))
	require.NoError(t, sizer.UnmarshalText([]byte("requests")))
	require.Error(t, sizer.UnmarshalText([]byte("invalid")))
}

func TestSizeTypeMarshalText(t *testing.T) {
	val, err := request.SizerTypeBytes.MarshalText()
	require.NoError(t, err)
	assert.Equal(t, []byte("bytes"), val)

	val, err = request.SizerTypeItems.MarshalText()
	require.NoError(t, err)
	assert.Equal(t, []byte("items"), val)

	val, err = request.SizerTypeRequests.MarshalText()
	require.NoError(t, err)
	assert.Equal(t, []byte("requests"), val)
}

// Regression test for #16712: MarshalText was not getting called by confmap due to having a pointer receiver.
func TestSizeTypeConfmapMarshal(t *testing.T) {
	type confSizerType struct {
		Sizer request.SizerType `mapstructure:"sizer"`
	}
	conf := confmap.New()
	require.NoError(t, conf.Marshal(confSizerType{Sizer: request.SizerTypeRequests}))
	assert.Equal(t, map[string]any{"sizer": "requests"}, conf.ToStringMap())
}
