// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package proctelemetry

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/service/internal/metadatatest"
)

func TestProcessTelemetryWithHostProc(t *testing.T) {
	// Make the sure the environment variable value is not used.
	t.Setenv("HOST_PROC", "foo/bar")
	tel := componenttest.NewTelemetry()
	require.NoError(t, RegisterProcessMetrics(tel.NewTelemetrySettings(), WithHostProc("/proc")))

	metadatatest.AssertEqualProcessUptime(t, tel,
		[]metricdata.DataPoint[float64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())

	metadatatest.AssertEqualProcessRuntimeHeapAllocBytes(t, tel,
		[]metricdata.DataPoint[int64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())

	metadatatest.AssertEqualProcessRuntimeTotalAllocBytes(t, tel,
		[]metricdata.DataPoint[int64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())

	metadatatest.AssertEqualProcessRuntimeTotalSysMemoryBytes(t, tel,
		[]metricdata.DataPoint[int64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())

	metadatatest.AssertEqualProcessCPUSeconds(t, tel,
		[]metricdata.DataPoint[float64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())

	metadatatest.AssertEqualProcessMemoryRss(t, tel,
		[]metricdata.DataPoint[int64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())
}

func TestProcessTelemetryPIDNamespace(t *testing.T) {
	// Model a proc mount where self resolves to a different, live PID.
	root := t.TempDir()
	pid := strconv.Itoa(os.Getppid())
	require.NoError(t, os.Symlink(pid, filepath.Join(root, "self")))
	require.NoError(t, os.Symlink("/proc/self", filepath.Join(root, pid)))

	t.Setenv("HOST_PROC", root)
	tel := componenttest.NewTelemetry()
	require.NoError(t, RegisterProcessMetrics(tel.NewTelemetrySettings()))
	metadatatest.AssertEqualProcessMemoryRss(t, tel,
		[]metricdata.DataPoint[int64]{{}}, metricdatatest.IgnoreTimestamp(), metricdatatest.IgnoreValue())
}

func TestProcessPIDFallback(t *testing.T) {
	root := t.TempDir()
	want := int32(os.Getpid())
	require.Equal(t, want, processPID(root))

	require.NoError(t, os.Symlink("not-a-pid", filepath.Join(root, "self")))
	require.Equal(t, want, processPID(root))
}
