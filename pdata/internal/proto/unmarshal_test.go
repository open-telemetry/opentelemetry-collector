// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package proto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCountRepeatedLen(t *testing.T) {
	tests := []struct {
		name     string
		buf      []byte
		pos      int
		fieldNum int32
		limit    int
		expected int
	}{
		{
			name:     "empty buffer",
			buf:      nil,
			pos:      0,
			fieldNum: 1,
			limit:    64,
			expected: 0,
		},
		{
			name:     "counts contiguous values and stops at a different field",
			buf:      []byte{0x0a, 0x01, 'a', 0x0a, 0x01, 'b', 0x12, 0x01, 'c'},
			pos:      0,
			fieldNum: 1,
			limit:    64,
			expected: 2,
		},
		{
			name:     "respects the limit",
			buf:      []byte{0x0a, 0x00, 0x0a, 0x00, 0x0a, 0x00},
			pos:      0,
			fieldNum: 1,
			limit:    2,
			expected: 2,
		},
		{
			name:     "stops at a different wire type",
			buf:      []byte{0x08, 0x01, 0x0a, 0x00},
			pos:      0,
			fieldNum: 1,
			limit:    64,
			expected: 0,
		},
		{
			name:     "stops on malformed input",
			buf:      []byte{0x0a, 0x05, 'a'},
			pos:      0,
			fieldNum: 1,
			limit:    64,
			expected: 0,
		},
		{
			name:     "starts at the given position",
			buf:      []byte{0x12, 0x01, 'x', 0x0a, 0x01, 'a', 0x0a, 0x01, 'b'},
			pos:      3,
			fieldNum: 1,
			limit:    64,
			expected: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, CountRepeatedLen(tt.buf, tt.pos, tt.fieldNum, tt.limit))
		})
	}
}

func TestGrowSlice(t *testing.T) {
	empty := []int(nil)
	assert.Equal(t, 4, cap(GrowSlice(empty, 4)))

	full := make([]int, 2, 2)
	full[0], full[1] = 1, 2
	grown := GrowSlice(full, 3)
	assert.Equal(t, []int{1, 2}, grown)
	assert.GreaterOrEqual(t, cap(grown), 5)

	spare := make([]int, 1, 4)
	assert.Equal(t, cap(spare), cap(GrowSlice(spare, 3)))
}
