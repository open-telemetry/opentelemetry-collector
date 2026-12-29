// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelgrpc

import (
	"errors"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"go.opentelemetry.io/collector/pdata/internal"
)

func genMetricsRequestWithSize(minBytes int) *internal.ExportMetricsServiceRequest {
	req := internal.NewExportMetricsServiceRequest()
	for req.SizeProto() < minBytes {
		req.ResourceMetrics = append(req.ResourceMetrics, internal.GenTestResourceMetrics())
	}
	return req
}

func TestCodecV2MarshalRoundTrip(t *testing.T) {
	codec := encoding.GetCodecV2(Name)
	require.NotNil(t, codec)

	req := genMetricsRequestWithSize(48 << 10)
	bufs, err := codec.Marshal(req)
	require.NoError(t, err)
	defer bufs.Free()

	out := internal.NewExportMetricsServiceRequest()
	require.NoError(t, codec.Unmarshal(bufs, out))
	assert.Equal(t, req.SizeProto(), out.SizeProto())
}

func TestLookupCodecNotRegistered(t *testing.T) {
	assert.Nil(t, lookupCodec("test-unregistered"))
}

func TestCodecV2ProtoDelegate(t *testing.T) {
	codec := encoding.GetCodecV2(Name)
	require.NotNil(t, codec)
	bufs, err := codec.Marshal(wrapperspb.String("other RPC"))
	require.NoError(t, err)
	defer bufs.Free()

	var out wrapperspb.StringValue
	require.NoError(t, codec.Unmarshal(bufs, &out))
	assert.Equal(t, "other RPC", out.GetValue())
}

// Register under a separate name so the tests leave gRPC's proto codec intact.
func init() {
	encoding.RegisterCodec(legacyCodec{})
}

type legacyCodec struct{}

func (legacyCodec) Name() string { return "test-legacy" }

func (legacyCodec) Marshal(v any) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, errors.New("expected string")
	}
	return []byte(s), nil
}

func (legacyCodec) Unmarshal(data []byte, v any) error {
	s, ok := v.(*string)
	if !ok {
		return errors.New("expected string pointer")
	}
	*s = string(data)
	return nil
}

func TestCodecV2LegacyDelegate(t *testing.T) {
	codec := &codecV2{delegate: lookupCodec(legacyCodec{}.Name())}
	require.NotNil(t, codec.delegate)

	bufs, err := codec.Marshal("other RPC")
	require.NoError(t, err)
	defer bufs.Free()
	assert.Equal(t, []byte("other RPC"), bufs.Materialize())

	var out string
	data := mem.BufferSlice{mem.SliceBuffer("other "), mem.SliceBuffer("RPC")}
	defer data.Free()
	require.NoError(t, codec.Unmarshal(data, &out))
	assert.Equal(t, "other RPC", out)

	bufs, err = codec.Marshal(42)
	require.EqualError(t, err, "expected string")
	assert.Nil(t, bufs)
	require.EqualError(t, codec.Unmarshal(data, 42), "expected string pointer")
}

// Recommended CLI invocation:
//
//	export bench=marshal-before && go test ./internal/otelgrpc -run '^$' -bench '^BenchmarkCodecMarshal' -benchtime 1s -count 6 -cpu 2 -timeout 999m -benchmem | tee ${bench}.txt
func BenchmarkCodecMarshal(b *testing.B) {
	codec := encoding.GetCodecV2(Name)

	for _, tc := range []struct {
		name     string
		minBytes int
	}{
		{name: "size=48KiB", minBytes: 48 << 10},
		{name: "size=100KiB", minBytes: 100 << 10},
		{name: "size=200KiB", minBytes: 200 << 10},
	} {
		req := genMetricsRequestWithSize(tc.minBytes)
		b.Run(tc.name+"/pool=warm", func(b *testing.B) {
			runtime.GC()
			runtime.GC()
			bufs, err := codec.Marshal(req)
			require.NoError(b, err)
			bufs.Free()

			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				bufs, err := codec.Marshal(req)
				if err != nil {
					b.Fatal(err)
				}
				bufs.Free()
			}
		})
		b.Run(tc.name+"/pool=cold", func(b *testing.B) {
			otelBufferPool = mem.NewTieredBufferPool(defaultBufferPoolSizes...)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, err := codec.Marshal(req)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
