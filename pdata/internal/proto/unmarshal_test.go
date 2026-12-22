// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package proto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// appendLenField appends a WireTypeLen field with the given number and payload.
func appendLenField(buf []byte, fieldNum int32, payload []byte) []byte {
	buf = appendVarint(buf, uint64(fieldNum)<<3|uint64(WireTypeLen))
	buf = appendVarint(buf, uint64(len(payload)))
	return append(buf, payload...)
}

func appendVarint(buf []byte, v uint64) []byte {
	for v >= 0x80 {
		buf = append(buf, byte(v)|0x80)
		v >>= 7
	}
	return append(buf, byte(v))
}

func TestCountRepeated(t *testing.T) {
	var buf []byte
	for range 5 {
		buf = appendLenField(buf, 9, []byte("kv"))
	}
	buf = appendLenField(buf, 15, []byte("status"))
	buf = appendLenField(buf, 9, []byte("late"))

	tests := []struct {
		name     string
		buf      []byte
		fieldNum int32
		limit    int
		want     int
	}{
		{name: "contiguous run stops at other field", buf: buf, fieldNum: 9, limit: 64, want: 5},
		{name: "limit", buf: buf, fieldNum: 9, limit: 3, want: 3},
		{name: "other field first", buf: buf, fieldNum: 15, limit: 64, want: 0},
		{name: "empty", buf: nil, fieldNum: 9, limit: 64, want: 0},
		{name: "truncated value", buf: buf[:len(appendLenField(nil, 9, []byte("kv")))*2-1], fieldNum: 9, limit: 64, want: 1},
		{name: "truncated tag", buf: []byte{0x80}, fieldNum: 9, limit: 64, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, CountRepeated(tt.buf, 0, tt.fieldNum, WireTypeLen, tt.limit))
		})
	}
}

func TestGrowRepeated(t *testing.T) {
	var buf []byte
	for range 7 {
		buf = appendLenField(buf, 9, []byte("kv"))
	}
	s := []int{1}
	s = GrowRepeated(s, buf, 0, 9, WireTypeLen)
	assert.Equal(t, []int{1}, s)
	assert.GreaterOrEqual(t, cap(s), 1+1+7)
}
