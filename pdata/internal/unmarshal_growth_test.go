// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func appendGrowthVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

func appendGrowthLenField(dst []byte, fieldNum uint64, payload []byte) []byte {
	dst = appendGrowthVarint(dst, fieldNum<<3|2)
	dst = appendGrowthVarint(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func attrPayload(key string) []byte {
	payload := []byte{0x0a}
	payload = appendGrowthVarint(payload, uint64(len(key)))
	return append(payload, key...)
}

func TestUnmarshalProtoRepeatedMessageContiguous(t *testing.T) {
	const count = 80
	buf := make([]byte, 0, count*8)
	for i := range count {
		buf = appendGrowthLenField(buf, 9, attrPayload(string(rune('a'+i%26))))
	}

	span := &Span{}
	require.NoError(t, span.UnmarshalProto(buf))
	require.Len(t, span.Attributes, count)
	assert.LessOrEqual(t, cap(span.Attributes), 128, "slice should grow once for contiguous values")
	for i, attr := range span.Attributes {
		assert.Equal(t, string(rune('a'+i%26)), attr.Key)
	}
}

func TestUnmarshalProtoRepeatedMessageNonContiguous(t *testing.T) {
	buf := make([]byte, 0)
	for i := range 10 {
		buf = appendGrowthLenField(buf, 9, attrPayload(string(rune('a'+i))))
		name := []byte{byte('n'), byte('0' + i)}
		buf = appendGrowthLenField(buf, 5, name)
	}

	span := &Span{}
	require.NoError(t, span.UnmarshalProto(buf))
	require.Len(t, span.Attributes, 10)
	for i, attr := range span.Attributes {
		assert.Equal(t, string(rune('a'+i)), attr.Key)
	}
	assert.Equal(t, "n9", span.Name)
}

func TestUnmarshalProtoRepeatedMessageMalformedStillErrors(t *testing.T) {
	buf := appendGrowthLenField(nil, 9, attrPayload("a"))
	buf = append(buf, 0x4a, 0x05, 'x')

	span := &Span{}
	assert.Error(t, span.UnmarshalProto(buf))
}
