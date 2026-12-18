// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gonum.org/v1/gonum/graph/simple"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/connector/connectortest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/xconsumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/testdata"
	"go.opentelemetry.io/collector/pdata/xpdata/pref"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/pipeline/xpipeline"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processortest"
	"go.opentelemetry.io/collector/processor/xprocessor"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/collector/service/internal/builders"
	"go.opentelemetry.io/collector/service/internal/status"
	"go.opentelemetry.io/collector/service/internal/testcomponents"
	"go.opentelemetry.io/collector/service/pipelines"
)

func TestConnectorPipelinesGraph(t *testing.T) {
	t.Run("with_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, true)
		testConnectorPipelinesGraph(t)
	})
	t.Run("without_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, false)
		testConnectorPipelinesGraph(t)
	})
}

func testConnectorPipelinesGraph(t *testing.T) {
	tests := []struct {
		name                string
		pipelineConfigs     pipelines.Config
		expectedPerExporter int // requires symmetry in Pipelines
	}{
		{
			name: "pipelines_simple.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_simple_mutate.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_simple_multi_proc.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor"), component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor"), component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor"), component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor"), component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_simple_no_proc.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_multi.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate"), component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate"), component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate"), component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate"), component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_multi_no_proc.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Exporters: []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers: []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Exporters: []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers: []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Exporters: []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers: []component.ID{component.MustNewID("examplereceiver"), component.MustNewIDWithName("examplereceiver", "1")},
					Exporters: []component.ID{component.MustNewID("exampleexporter"), component.MustNewIDWithName("exampleexporter", "1")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "multi_pipeline_receivers_and_exporters.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "1"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "1"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "1"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "1"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_simple_traces.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_simple_metrics.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_simple_logs.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_simple_profiles.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_fork_merge_traces.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "type0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "type1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_fork_merge_metrics.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "type0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "type1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_fork_merge_logs.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "type0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "type1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_fork_merge_profiles.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "type0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "type1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "merge")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_translate_from_traces.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_translate_from_metrics.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_translate_from_logs.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_translate_from_profiles.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_matrix_immutable.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleconnector")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers:  []component.ID{component.MustNewID("exampleconnector")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 4,
		},
		{
			name: "pipelines_conn_matrix_mutable.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewIDWithName("exampleprocessor", "mutate")}, // mutate propagates upstream to connector
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 4,
		},
		{
			name: "pipelines_conn_lanes.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers: []component.ID{component.MustNewID("examplereceiver")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 1,
		},
		{
			name: "pipelines_conn_mutate_traces.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "middle"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_mutate_metrics.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "middle"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_mutate_logs.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "middle"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
		{
			name: "pipelines_conn_mutate_profiles.yaml",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out0"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "middle"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "inherit_mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("exampleconnector", "mutate")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectedPerExporter: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Build the pipeline
			set := Settings{
				Telemetry: componenttest.NewNopTelemetrySettings(),
				BuildInfo: component.NewDefaultBuildInfo(),
				ReceiverBuilder: builders.NewReceiver(
					map[component.ID]component.Config{
						component.MustNewID("examplereceiver"):              testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
						component.MustNewIDWithName("examplereceiver", "1"): testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
					},
					map[component.Type]receiver.Factory{
						testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
					},
				),
				ProcessorBuilder: builders.NewProcessor(
					map[component.ID]component.Config{
						component.MustNewID("exampleprocessor"):                   testcomponents.ExampleProcessorFactory.CreateDefaultConfig(),
						component.MustNewIDWithName("exampleprocessor", "mutate"): testcomponents.ExampleProcessorFactory.CreateDefaultConfig(),
					},
					map[component.Type]processor.Factory{
						testcomponents.ExampleProcessorFactory.Type(): testcomponents.ExampleProcessorFactory,
					},
				),
				ExporterBuilder: builders.NewExporter(
					map[component.ID]component.Config{
						component.MustNewID("exampleexporter"):              testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
						component.MustNewIDWithName("exampleexporter", "1"): testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
					},
					map[component.Type]exporter.Factory{
						testcomponents.ExampleExporterFactory.Type(): testcomponents.ExampleExporterFactory,
					},
				),
				ConnectorBuilder: builders.NewConnector(
					map[component.ID]component.Config{
						component.MustNewID("exampleconnector"):                           testcomponents.ExampleConnectorFactory.CreateDefaultConfig(),
						component.MustNewIDWithName("exampleconnector", "merge"):          testcomponents.ExampleConnectorFactory.CreateDefaultConfig(),
						component.MustNewIDWithName("exampleconnector", "mutate"):         testcomponents.ExampleConnectorFactory.CreateDefaultConfig(),
						component.MustNewIDWithName("exampleconnector", "inherit_mutate"): testcomponents.ExampleConnectorFactory.CreateDefaultConfig(),
						component.MustNewID("mockforward"):                                testcomponents.MockForwardConnectorFactory.CreateDefaultConfig(),
					},
					map[component.Type]connector.Factory{
						testcomponents.ExampleConnectorFactory.Type():     testcomponents.ExampleConnectorFactory,
						testcomponents.MockForwardConnectorFactory.Type(): testcomponents.MockForwardConnectorFactory,
					},
				),
				PipelineConfigs: tt.pipelineConfigs,
			}

			pg, err := Build(context.Background(), set)
			require.NoError(t, err)

			assert.Len(t, pg.pipelines, len(tt.pipelineConfigs))

			require.NoError(t, pg.StartAll(context.Background(), &Host{Reporter: status.NewReporter(func(*componentstatus.InstanceID, *componentstatus.Event) {}, func(error) {})}))

			mutatingPipelines := make(map[pipeline.ID]bool, len(tt.pipelineConfigs))

			// Check each pipeline individually, ensuring that all components are started
			// and that they have observed no signals yet.
			for pipelineID, pipelineCfg := range tt.pipelineConfigs {
				pl, ok := pg.pipelines[pipelineID]
				require.True(t, ok, "expected to find pipeline: %s", pipelineID.String())

				// Determine independently if the capabilities node should report MutateData as true
				var expectMutatesData bool
				for _, expr := range pipelineCfg.Exporters {
					if strings.Contains(expr.Name(), "mutate") {
						expectMutatesData = true
					}
				}
				for _, proc := range pipelineCfg.Processors {
					if proc.Name() == "mutate" {
						expectMutatesData = true
					}
				}
				assert.Equal(t, expectMutatesData, pl.capabilitiesNode.getConsumer().Capabilities().MutatesData)
				mutatingPipelines[pipelineID] = expectMutatesData

				expectedReceivers, expectedExporters := expectedInstances(tt.pipelineConfigs, pipelineID)
				require.Len(t, pl.receivers, expectedReceivers)
				require.Len(t, pl.processors, len(pipelineCfg.Processors))
				require.Len(t, pl.exporters, expectedExporters)

				for _, n := range pl.exporters {
					switch c := n.(type) {
					case *exporterNode:
						e := c.Component.(*testcomponents.ExampleExporter)
						require.True(t, e.Started())
						require.Empty(t, e.Traces)
						require.Empty(t, e.Metrics)
						require.Empty(t, e.Logs)
						require.Empty(t, e.Profiles)
					case *connectorNode:
						require.True(t, c.Component.(*testcomponents.ExampleConnector).Started())
					default:
						require.Fail(t, fmt.Sprintf("unexpected type %T", c))
					}
				}

				for _, n := range pl.processors {
					require.True(t, n.(*processorNode).Component.(*testcomponents.ExampleProcessor).Started())
				}

				for _, n := range pl.receivers {
					switch c := n.(type) {
					case *receiverNode:
						require.True(t, c.Component.(*testcomponents.ExampleReceiver).Started())
					case *connectorNode:
						require.True(t, c.Component.(*testcomponents.ExampleConnector).Started())
					default:
						require.Fail(t, fmt.Sprintf("unexpected type %T", c))
					}
				}
			}

			// Check that Connectors are correctly inheriting mutability from downstream Pipelines
			for expPipelineID, expPipeline := range pg.pipelines {
				for _, exp := range expPipeline.exporters {
					expConn, ok := exp.(*connectorNode)
					if !ok {
						continue
					}
					if expConn.getConsumer().Capabilities().MutatesData {
						continue
					}
					// find all the Pipelines of the same type where this connector is a receiver
					var inheritMutatesData bool
					for recPipelineID, recPipeline := range pg.pipelines {
						if recPipelineID == expPipelineID || recPipelineID.Signal() != expPipelineID.Signal() {
							continue
						}
						for _, rec := range recPipeline.receivers {
							recConn, ok := rec.(*connectorNode)
							if !ok || recConn.ID() != expConn.ID() {
								continue
							}
							inheritMutatesData = inheritMutatesData || mutatingPipelines[recPipelineID]
						}
					}
					assert.Equal(t, inheritMutatesData, expConn.getConsumer().Capabilities().MutatesData)
				}
			}

			// Push data into the Pipelines. The list of Receivers is retrieved directly from the overall
			// component graph because we do not want to duplicate signal inputs to Receivers that are
			// shared between Pipelines. The `allReceivers` function also excludes Connectors, which we do
			// not want to directly inject with signals.
			allReceivers := pg.getReceivers()
			for _, c := range allReceivers[pipeline.SignalTraces] {
				tracesReceiver := c.(*testcomponents.ExampleReceiver)
				require.NoError(t, tracesReceiver.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
			}
			for _, c := range allReceivers[pipeline.SignalMetrics] {
				metricsReceiver := c.(*testcomponents.ExampleReceiver)
				require.NoError(t, metricsReceiver.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(1)))
			}
			for _, c := range allReceivers[pipeline.SignalLogs] {
				logsReceiver := c.(*testcomponents.ExampleReceiver)
				require.NoError(t, logsReceiver.ConsumeLogs(context.Background(), testdata.GenerateLogs(1)))
			}
			for _, c := range allReceivers[xpipeline.SignalProfiles] {
				profilesReceiver := c.(*testcomponents.ExampleReceiver)
				require.NoError(t, profilesReceiver.ConsumeProfiles(context.Background(), testdata.GenerateProfiles(1)))
			}

			// Shut down the entire component graph
			require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))

			// Check each pipeline individually, ensuring that all components are stopped.
			for pipelineID := range tt.pipelineConfigs {
				pl, ok := pg.pipelines[pipelineID]
				require.True(t, ok, "expected to find pipeline: %s", pipelineID.String())

				for _, n := range pl.receivers {
					switch c := n.(type) {
					case *receiverNode:
						require.True(t, c.Component.(*testcomponents.ExampleReceiver).Stopped())
					case *connectorNode:
						require.True(t, c.Component.(*testcomponents.ExampleConnector).Stopped())
					default:
						require.Fail(t, fmt.Sprintf("unexpected type %T", c))
					}
				}

				for _, n := range pl.processors {
					require.True(t, n.(*processorNode).Component.(*testcomponents.ExampleProcessor).Stopped())
				}

				for _, n := range pl.exporters {
					switch c := n.(type) {
					case *exporterNode:
						require.True(t, c.Component.(*testcomponents.ExampleExporter).Stopped())
					case *connectorNode:
						require.True(t, c.Component.(*testcomponents.ExampleConnector).Stopped())
					default:
						require.Fail(t, fmt.Sprintf("unexpected type %T", c))
					}
				}
			}

			// Get the list of Exporters directly from the overall component graph. Like Receivers,
			// exclude Connectors and validate each exporter once regardless of sharing between Pipelines.
			allExporters := pg.GetExporters()
			for _, e := range allExporters[pipeline.SignalTraces] {
				tracesExporter := e.(consumer.Traces).(*testcomponents.ExampleExporter)
				assert.Len(t, tracesExporter.Traces, tt.expectedPerExporter)
				expected := testdata.GenerateTraces(1)
				for i := 0; i < tt.expectedPerExporter; i++ {
					assert.True(t, pref.EqualTraces(expected, tracesExporter.Traces[i]))
				}
			}
			for _, e := range allExporters[pipeline.SignalMetrics] {
				metricsExporter := e.(consumer.Metrics).(*testcomponents.ExampleExporter)
				assert.Len(t, metricsExporter.Metrics, tt.expectedPerExporter)
				expected := testdata.GenerateMetrics(1)
				for i := 0; i < tt.expectedPerExporter; i++ {
					assert.True(t, pref.EqualMetrics(expected, metricsExporter.Metrics[i]))
				}
			}
			for _, e := range allExporters[pipeline.SignalLogs] {
				logsExporter := e.(consumer.Logs).(*testcomponents.ExampleExporter)
				assert.Len(t, logsExporter.Logs, tt.expectedPerExporter)
				expected := testdata.GenerateLogs(1)
				for i := 0; i < tt.expectedPerExporter; i++ {
					assert.True(t, pref.EqualLogs(expected, logsExporter.Logs[i]))
				}
			}
			for _, e := range allExporters[xpipeline.SignalProfiles] {
				profilesExporter := e.(xconsumer.Profiles).(*testcomponents.ExampleExporter)
				assert.Len(t, profilesExporter.Profiles, tt.expectedPerExporter)
				expected := testdata.GenerateProfiles(1)
				for i := 0; i < tt.expectedPerExporter; i++ {
					assert.True(t, pref.EqualProfiles(expected, profilesExporter.Profiles[i]))
				}
			}
		})
	}
}

func TestInstances(t *testing.T) {
	t.Run("with_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, true)
		testInstances(t)
	})
	t.Run("without_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, false)
		testInstances(t)
	})
}

func testInstances(t *testing.T) {
	tests := []struct {
		name            string
		pipelineConfigs pipelines.Config
		expectInstances map[component.ID]int
	}{
		{
			name: "one_pipeline_each_signal",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectInstances: map[component.ID]int{
				component.MustNewID("examplereceiver"):  4, // one per signal
				component.MustNewID("exampleprocessor"): 4, // one per pipeline
				component.MustNewID("exampleexporter"):  4, // one per signal
			},
		},
		{
			name: "shared_by_signals",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "1"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "2"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "1"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "2"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "1"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "2"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "1"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "2"): {
					Receivers:  []component.ID{component.MustNewID("examplereceiver")},
					Processors: []component.ID{component.MustNewID("exampleprocessor")},
					Exporters:  []component.ID{component.MustNewID("exampleexporter")},
				},
			},
			expectInstances: map[component.ID]int{
				component.MustNewID("examplereceiver"):  4, // one per signal
				component.MustNewID("exampleprocessor"): 8, // one per pipeline
				component.MustNewID("exampleexporter"):  4, // one per signal
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := Settings{
				Telemetry: componenttest.NewNopTelemetrySettings(),
				BuildInfo: component.NewDefaultBuildInfo(),
				ReceiverBuilder: builders.NewReceiver(
					map[component.ID]component.Config{
						component.MustNewID("examplereceiver"): testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
					},
					map[component.Type]receiver.Factory{
						testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
					},
				),
				ProcessorBuilder: builders.NewProcessor(
					map[component.ID]component.Config{
						component.MustNewID("exampleprocessor"): testcomponents.ExampleProcessorFactory.CreateDefaultConfig(),
					},
					map[component.Type]processor.Factory{
						testcomponents.ExampleProcessorFactory.Type(): testcomponents.ExampleProcessorFactory,
					},
				),
				ExporterBuilder: builders.NewExporter(
					map[component.ID]component.Config{
						component.MustNewID("exampleexporter"): testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
					},
					map[component.Type]exporter.Factory{
						testcomponents.ExampleExporterFactory.Type(): testcomponents.ExampleExporterFactory,
					},
				),
				ConnectorBuilder: builders.NewConnector(map[component.ID]component.Config{}, map[component.Type]connector.Factory{}),
				PipelineConfigs:  tt.pipelineConfigs,
			}

			pg, err := Build(context.Background(), set)
			require.NoError(t, err)

			require.Len(t, pg.pipelines, len(set.PipelineConfigs))

			// For each component id, build a map of the instances of that component.
			// Use graph.Node.ID() as the key to determine uniqueness of instances.
			componentInstances := map[component.ID]map[int64]struct{}{}
			for _, pipeline := range pg.pipelines {
				for _, n := range pipeline.receivers {
					r := n.(*receiverNode)
					if _, ok := componentInstances[r.componentID]; !ok {
						componentInstances[r.componentID] = map[int64]struct{}{}
					}
					componentInstances[r.componentID][n.ID()] = struct{}{}
				}
				for _, n := range pipeline.processors {
					p := n.(*processorNode)
					if _, ok := componentInstances[p.componentID]; !ok {
						componentInstances[p.componentID] = map[int64]struct{}{}
					}
					componentInstances[p.componentID][n.ID()] = struct{}{}
				}
				for _, n := range pipeline.exporters {
					e := n.(*exporterNode)
					if _, ok := componentInstances[e.componentID]; !ok {
						componentInstances[e.componentID] = map[int64]struct{}{}
					}
					componentInstances[e.componentID][n.ID()] = struct{}{}
				}
			}

			var totalExpected int
			for id, instances := range componentInstances {
				totalExpected += tt.expectInstances[id]
				require.Len(t, instances, tt.expectInstances[id], id.String())
			}
			totalExpected += len(tt.pipelineConfigs) * 2 // one fanout & one capabilities node per pipeline
			require.Equal(t, totalExpected, pg.componentGraph.Nodes().Len())
		})
	}
}

func TestConnectorRouter(t *testing.T) {
	t.Run("with_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, true)
		testConnectorRouter(t)
	})
	t.Run("without_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, false)
		testConnectorRouter(t)
	})
}

func testConnectorRouter(t *testing.T) {
	rcvrID := component.MustNewID("examplereceiver")
	routeTracesID := component.MustNewIDWithName("examplerouter", "traces")
	routeMetricsID := component.MustNewIDWithName("examplerouter", "metrics")
	routeLogsID := component.MustNewIDWithName("examplerouter", "logs")
	routeProfilesID := component.MustNewIDWithName("examplerouter", "profiles")
	expRightID := component.MustNewIDWithName("exampleexporter", "right")
	expLeftID := component.MustNewIDWithName("exampleexporter", "left")

	tracesInID := pipeline.NewIDWithName(pipeline.SignalTraces, "in")
	tracesRightID := pipeline.NewIDWithName(pipeline.SignalTraces, "right")
	tracesLeftID := pipeline.NewIDWithName(pipeline.SignalTraces, "left")

	metricsInID := pipeline.NewIDWithName(pipeline.SignalMetrics, "in")
	metricsRightID := pipeline.NewIDWithName(pipeline.SignalMetrics, "right")
	metricsLeftID := pipeline.NewIDWithName(pipeline.SignalMetrics, "left")

	logsInID := pipeline.NewIDWithName(pipeline.SignalLogs, "in")
	logsRightID := pipeline.NewIDWithName(pipeline.SignalLogs, "right")
	logsLeftID := pipeline.NewIDWithName(pipeline.SignalLogs, "left")

	profilesInID := pipeline.NewIDWithName(xpipeline.SignalProfiles, "in")
	profilesRightID := pipeline.NewIDWithName(xpipeline.SignalProfiles, "right")
	profilesLeftID := pipeline.NewIDWithName(xpipeline.SignalProfiles, "left")

	ctx := context.Background()
	set := Settings{
		Telemetry: componenttest.NewNopTelemetrySettings(),
		BuildInfo: component.NewDefaultBuildInfo(),
		ReceiverBuilder: builders.NewReceiver(
			map[component.ID]component.Config{
				rcvrID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
			},
			map[component.Type]receiver.Factory{
				testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
			},
		),
		ExporterBuilder: builders.NewExporter(
			map[component.ID]component.Config{
				expRightID: testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
				expLeftID:  testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
			},
			map[component.Type]exporter.Factory{
				testcomponents.ExampleExporterFactory.Type(): testcomponents.ExampleExporterFactory,
			},
		),
		ConnectorBuilder: builders.NewConnector(
			map[component.ID]component.Config{
				routeTracesID: testcomponents.ExampleRouterConfig{
					Traces: &testcomponents.LeftRightConfig{
						Right: tracesRightID,
						Left:  tracesLeftID,
					},
				},
				routeMetricsID: testcomponents.ExampleRouterConfig{
					Metrics: &testcomponents.LeftRightConfig{
						Right: metricsRightID,
						Left:  metricsLeftID,
					},
				},
				routeLogsID: testcomponents.ExampleRouterConfig{
					Logs: &testcomponents.LeftRightConfig{
						Right: logsRightID,
						Left:  logsLeftID,
					},
				},
				routeProfilesID: testcomponents.ExampleRouterConfig{
					Profiles: &testcomponents.LeftRightConfig{
						Right: profilesRightID,
						Left:  profilesLeftID,
					},
				},
			},
			map[component.Type]connector.Factory{
				testcomponents.ExampleRouterFactory.Type(): testcomponents.ExampleRouterFactory,
			},
		),
		PipelineConfigs: pipelines.Config{
			tracesInID: {
				Receivers: []component.ID{rcvrID},
				Exporters: []component.ID{routeTracesID},
			},
			tracesRightID: {
				Receivers: []component.ID{routeTracesID},
				Exporters: []component.ID{expRightID},
			},
			tracesLeftID: {
				Receivers: []component.ID{routeTracesID},
				Exporters: []component.ID{expLeftID},
			},
			metricsInID: {
				Receivers: []component.ID{rcvrID},
				Exporters: []component.ID{routeMetricsID},
			},
			metricsRightID: {
				Receivers: []component.ID{routeMetricsID},
				Exporters: []component.ID{expRightID},
			},
			metricsLeftID: {
				Receivers: []component.ID{routeMetricsID},
				Exporters: []component.ID{expLeftID},
			},
			logsInID: {
				Receivers: []component.ID{rcvrID},
				Exporters: []component.ID{routeLogsID},
			},
			logsRightID: {
				Receivers: []component.ID{routeLogsID},
				Exporters: []component.ID{expRightID},
			},
			logsLeftID: {
				Receivers: []component.ID{routeLogsID},
				Exporters: []component.ID{expLeftID},
			},
			profilesInID: {
				Receivers: []component.ID{rcvrID},
				Exporters: []component.ID{routeProfilesID},
			},
			profilesRightID: {
				Receivers: []component.ID{routeProfilesID},
				Exporters: []component.ID{expRightID},
			},
			profilesLeftID: {
				Receivers: []component.ID{routeProfilesID},
				Exporters: []component.ID{expLeftID},
			},
		},
	}

	pg, err := Build(ctx, set)
	require.NoError(t, err)

	allReceivers := pg.getReceivers()
	allExporters := pg.GetExporters()

	assert.Len(t, pg.pipelines, len(set.PipelineConfigs))

	// Get a handle for the traces receiver and both Exporters
	tracesReceiver := allReceivers[pipeline.SignalTraces][rcvrID].(*testcomponents.ExampleReceiver)
	tracesRight := allExporters[pipeline.SignalTraces][expRightID].(*testcomponents.ExampleExporter)
	tracesLeft := allExporters[pipeline.SignalTraces][expLeftID].(*testcomponents.ExampleExporter)

	// Consume 1, validate it went right
	require.NoError(t, tracesReceiver.ConsumeTraces(ctx, testdata.GenerateTraces(1)))
	assert.Len(t, tracesRight.Traces, 1)
	assert.Empty(t, tracesLeft.Traces)

	// Consume 1, validate it went left
	require.NoError(t, tracesReceiver.ConsumeTraces(ctx, testdata.GenerateTraces(1)))
	assert.Len(t, tracesRight.Traces, 1)
	assert.Len(t, tracesLeft.Traces, 1)

	// Consume 3, validate 2 went right, 1 went left
	assert.NoError(t, tracesReceiver.ConsumeTraces(ctx, testdata.GenerateTraces(1)))
	assert.NoError(t, tracesReceiver.ConsumeTraces(ctx, testdata.GenerateTraces(1)))
	assert.NoError(t, tracesReceiver.ConsumeTraces(ctx, testdata.GenerateTraces(1)))
	assert.Len(t, tracesRight.Traces, 3)
	assert.Len(t, tracesLeft.Traces, 2)

	// Get a handle for the metrics receiver and both Exporters
	metricsReceiver := allReceivers[pipeline.SignalMetrics][rcvrID].(*testcomponents.ExampleReceiver)
	metricsRight := allExporters[pipeline.SignalMetrics][expRightID].(*testcomponents.ExampleExporter)
	metricsLeft := allExporters[pipeline.SignalMetrics][expLeftID].(*testcomponents.ExampleExporter)

	// Consume 1, validate it went right
	require.NoError(t, metricsReceiver.ConsumeMetrics(ctx, testdata.GenerateMetrics(1)))
	assert.Len(t, metricsRight.Metrics, 1)
	assert.Empty(t, metricsLeft.Metrics)

	// Consume 1, validate it went left
	require.NoError(t, metricsReceiver.ConsumeMetrics(ctx, testdata.GenerateMetrics(1)))
	assert.Len(t, metricsRight.Metrics, 1)
	assert.Len(t, metricsLeft.Metrics, 1)

	// Consume 3, validate 2 went right, 1 went left
	assert.NoError(t, metricsReceiver.ConsumeMetrics(ctx, testdata.GenerateMetrics(1)))
	assert.NoError(t, metricsReceiver.ConsumeMetrics(ctx, testdata.GenerateMetrics(1)))
	assert.NoError(t, metricsReceiver.ConsumeMetrics(ctx, testdata.GenerateMetrics(1)))
	assert.Len(t, metricsRight.Metrics, 3)
	assert.Len(t, metricsLeft.Metrics, 2)

	// Get a handle for the logs receiver and both Exporters
	logsReceiver := allReceivers[pipeline.SignalLogs][rcvrID].(*testcomponents.ExampleReceiver)
	logsRight := allExporters[pipeline.SignalLogs][expRightID].(*testcomponents.ExampleExporter)
	logsLeft := allExporters[pipeline.SignalLogs][expLeftID].(*testcomponents.ExampleExporter)

	// Consume 1, validate it went right
	require.NoError(t, logsReceiver.ConsumeLogs(ctx, testdata.GenerateLogs(1)))
	assert.Len(t, logsRight.Logs, 1)
	assert.Empty(t, logsLeft.Logs)

	// Consume 1, validate it went left
	require.NoError(t, logsReceiver.ConsumeLogs(ctx, testdata.GenerateLogs(1)))
	assert.Len(t, logsRight.Logs, 1)
	assert.Len(t, logsLeft.Logs, 1)

	// Consume 3, validate 2 went right, 1 went left
	assert.NoError(t, logsReceiver.ConsumeLogs(ctx, testdata.GenerateLogs(1)))
	assert.NoError(t, logsReceiver.ConsumeLogs(ctx, testdata.GenerateLogs(1)))
	assert.NoError(t, logsReceiver.ConsumeLogs(ctx, testdata.GenerateLogs(1)))
	assert.Len(t, logsRight.Logs, 3)
	assert.Len(t, logsLeft.Logs, 2)

	// Get a handle for the profiles receiver and both Exporters
	profilesReceiver := allReceivers[xpipeline.SignalProfiles][rcvrID].(*testcomponents.ExampleReceiver)
	profilesRight := allExporters[xpipeline.SignalProfiles][expRightID].(*testcomponents.ExampleExporter)
	profilesLeft := allExporters[xpipeline.SignalProfiles][expLeftID].(*testcomponents.ExampleExporter)

	// Consume 1, validate it went right
	require.NoError(t, profilesReceiver.ConsumeProfiles(ctx, testdata.GenerateProfiles(1)))
	assert.Len(t, profilesRight.Profiles, 1)
	assert.Empty(t, profilesLeft.Profiles)

	// Consume 1, validate it went left
	require.NoError(t, profilesReceiver.ConsumeProfiles(ctx, testdata.GenerateProfiles(1)))
	assert.Len(t, profilesRight.Profiles, 1)
	assert.Len(t, profilesLeft.Profiles, 1)

	// Consume 3, validate 2 went right, 1 went left
	assert.NoError(t, profilesReceiver.ConsumeProfiles(ctx, testdata.GenerateProfiles(1)))
	assert.NoError(t, profilesReceiver.ConsumeProfiles(ctx, testdata.GenerateProfiles(1)))
	assert.NoError(t, profilesReceiver.ConsumeProfiles(ctx, testdata.GenerateProfiles(1)))
	assert.Len(t, profilesRight.Profiles, 3)
	assert.Len(t, profilesLeft.Profiles, 2)
}

// TestSharedDataRefCount verifies that data sent to more than one consumer is not released
// back to the pool before every consumer has received it.
func TestSharedDataRefCount(t *testing.T) {
	for _, pooling := range []bool{false, true} {
		t.Run(map[bool]string{false: "pooling_off", true: "pooling_on"}[pooling], func(t *testing.T) {
			setProtoPoolingGateForTest(t, pooling)
			for _, sig := range []pipeline.Signal{pipeline.SignalTraces, pipeline.SignalMetrics, pipeline.SignalLogs, xpipeline.SignalProfiles} {
				t.Run(sig.String(), func(t *testing.T) {
					testSharedDataRefCount(t, sig)
				})
			}
		})
	}
}

func testSharedDataRefCount(t *testing.T, sig pipeline.Signal) {
	rcvrID := component.MustNewID("examplereceiver")
	copyID := component.MustNewID("copy")
	expAID := component.MustNewIDWithName("recorder", "a")
	expBID := component.MustNewIDWithName("recorder", "b")

	tests := []struct {
		name            string
		pipelineConfigs pipelines.Config
	}{
		{
			name: "receiver_shared_by_pipelines",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(sig, "a"): {
					Receivers: []component.ID{rcvrID},
					Exporters: []component.ID{expAID},
				},
				pipeline.NewIDWithName(sig, "b"): {
					Receivers: []component.ID{rcvrID},
					Exporters: []component.ID{expBID},
				},
			},
		},
		{
			name: "receiver_output_to_multiple_exporters",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(sig): {
					Receivers: []component.ID{rcvrID},
					Exporters: []component.ID{expAID, expBID},
				},
			},
		},
		{
			name: "processor_output_to_multiple_exporters",
			pipelineConfigs: pipelines.Config{
				pipeline.NewID(sig): {
					Receivers:  []component.ID{rcvrID},
					Processors: []component.ID{copyID},
					Exporters:  []component.ID{expAID, expBID},
				},
			},
		},
		{
			name: "connector_output_to_multiple_pipelines",
			pipelineConfigs: pipelines.Config{
				pipeline.NewIDWithName(sig, "in"): {
					Receivers: []component.ID{rcvrID},
					Exporters: []component.ID{copyID},
				},
				pipeline.NewIDWithName(sig, "a"): {
					Receivers: []component.ID{copyID},
					Exporters: []component.ID{expAID},
				},
				pipeline.NewIDWithName(sig, "b"): {
					Receivers: []component.ID{copyID},
					Exporters: []component.ID{expBID},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := Settings{
				Telemetry: componenttest.NewNopTelemetrySettings(),
				BuildInfo: component.NewDefaultBuildInfo(),
				ReceiverBuilder: builders.NewReceiver(
					map[component.ID]component.Config{
						rcvrID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
					},
					map[component.Type]receiver.Factory{
						testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
					},
				),
				ProcessorBuilder: builders.NewProcessor(
					map[component.ID]component.Config{
						copyID: &struct{}{},
					},
					map[component.Type]processor.Factory{
						copyID.Type(): newCopyProcessorFactory(),
					},
				),
				ExporterBuilder: builders.NewExporter(
					map[component.ID]component.Config{
						expAID: &struct{}{},
						expBID: &struct{}{},
					},
					map[component.Type]exporter.Factory{
						expAID.Type(): newRecordingExporterFactory(),
					},
				),
				ConnectorBuilder: builders.NewConnector(
					map[component.ID]component.Config{
						copyID: &struct{}{},
					},
					map[component.Type]connector.Factory{
						copyID.Type(): newCopyConnectorFactory(),
					},
				),
				PipelineConfigs: tt.pipelineConfigs,
			}

			pg, err := Build(context.Background(), set)
			require.NoError(t, err)
			require.NoError(t, pg.StartAll(context.Background(), &Host{Reporter: status.NewNopStatusReporter()}))

			const items = 5
			rcvr := pg.getReceivers()[sig][rcvrID].(*testcomponents.ExampleReceiver)
			switch sig {
			case pipeline.SignalTraces:
				require.NoError(t, rcvr.ConsumeTraces(context.Background(), testdata.GenerateTraces(items)))
			case pipeline.SignalMetrics:
				require.NoError(t, rcvr.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(items)))
			case pipeline.SignalLogs:
				require.NoError(t, rcvr.ConsumeLogs(context.Background(), testdata.GenerateLogs(items)))
			case xpipeline.SignalProfiles:
				require.NoError(t, rcvr.ConsumeProfiles(context.Background(), testdata.GenerateProfiles(items)))
			}

			require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))

			exps := pg.GetExporters()[sig]
			assert.Equal(t, []int{items}, exps[expAID].(*recordingExporter).counts, "exporter %s", expAID)
			assert.Equal(t, []int{items}, exps[expBID].(*recordingExporter).counts, "exporter %s", expBID)
		})
	}
}

func TestGraphBuildErrors(t *testing.T) {
	t.Run("with_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, true)
		testGraphBuildErrors(t)
	})
	t.Run("without_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, false)
		testGraphBuildErrors(t)
	})
}

func testGraphBuildErrors(t *testing.T) {
	nopReceiverFactory := receivertest.NewNopFactory()
	nopProcessorFactory := processortest.NewNopFactory()
	nopExporterFactory := exportertest.NewNopFactory()
	nopConnectorFactory := connectortest.NewNopFactory()
	mfConnectorFactory := testcomponents.MockForwardConnectorFactory
	badReceiverFactory := newBadReceiverFactory()
	badProcessorFactory := newBadProcessorFactory()
	badExporterFactory := newBadExporterFactory()
	badConnectorFactory := newBadConnectorFactory()

	tests := []struct {
		name          string
		receiverCfgs  map[component.ID]component.Config
		processorCfgs map[component.ID]component.Config
		exporterCfgs  map[component.ID]component.Config
		connectorCfgs map[component.ID]component.Config
		pipelineCfgs  pipelines.Config
		expected      string
	}{
		{
			name: "not_supported_exporter_logs",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badExporterFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
			},
			expected: "failed to create \"bf\" exporter for data type \"logs\": telemetry type is not supported",
		},
		{
			name: "not_supported_exporter_metrics",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badExporterFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
			},
			expected: "failed to create \"bf\" exporter for data type \"metrics\": telemetry type is not supported",
		},
		{
			name: "not_supported_exporter_traces",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badExporterFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
			},
			expected: "failed to create \"bf\" exporter for data type \"traces\": telemetry type is not supported",
		},
		{
			name: "not_supported_exporter_profiles",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badExporterFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
			},
			expected: "failed to create \"bf\" exporter for data type \"profiles\": telemetry type is not supported",
		},
		{
			name: "not_supported_processor_logs",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("bf")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" processor, in pipeline \"logs\": telemetry type is not supported",
		},
		{
			name: "not_supported_processor_metrics",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("bf")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" processor, in pipeline \"metrics\": telemetry type is not supported",
		},
		{
			name: "not_supported_processor_traces",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("bf")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" processor, in pipeline \"traces\": telemetry type is not supported",
		},
		{
			name: "not_supported_processor_profiles",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("bf")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" processor, in pipeline \"profiles\": telemetry type is not supported",
		},
		{
			name: "not_supported_receiver_logs",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" receiver for data type \"logs\": telemetry type is not supported",
		},
		{
			name: "not_supported_receiver_metrics",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" receiver for data type \"metrics\": telemetry type is not supported",
		},
		{
			name: "not_supported_receiver_traces",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" receiver for data type \"traces\": telemetry type is not supported",
		},
		{
			name: "not_supported_receiver_profiles",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): badReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"bf\" receiver for data type \"profiles\": telemetry type is not supported",
		},
		{
			name: "not_supported_connector_traces_traces.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [traces/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_traces_metrics.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [traces/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_traces_logs.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [traces/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_traces_profiles.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [traces/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_metrics_traces.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [metrics/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_metrics_metrics.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [metrics/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_metrics_logs.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [metrics/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_metrics_profiles.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [metrics/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_logs_traces.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [logs/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_logs_metrics.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [logs/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_logs_logs.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [logs/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_logs_profiles.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [logs/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_profiles_traces.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [profiles/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_profiles_metrics.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [profiles/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_profiles_logs.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [profiles/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "not_supported_connector_profiles_profiles.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("bf"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("bf")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers: []component.ID{component.MustNewID("bf")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector \"bf\" used as exporter in [profiles/in] pipeline but not used in any supported receiver pipeline",
		},
		{
			name: "orphaned-connector-use-as-exporter",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
			},
			expected: `connector "nop/conn" used as exporter in [metrics/in] pipeline but not used in any supported receiver pipeline`,
		},
		{
			name: "orphaned-connector-use-as-receiver",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewIDWithName("nop", "conn")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: `connector "nop/conn" used as receiver in [traces/out] pipeline but not used in any supported exporter pipeline`,
		},
		{
			name: "partially-orphaned-connector-use-as-exporter",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("mockforward"): mfConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
			},
			expected: `connector "mockforward" used as exporter in [metrics/in] pipeline but not used in any supported receiver pipeline`,
		},
		{
			name: "partially-orphaned-connector-use-as-receiver",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("mockforward"): mfConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("mockforward")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("mockforward")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: `connector "mockforward" used as receiver in [traces/out] pipeline but not used in any supported exporter pipeline`,
		},
		{
			name: "not_allowed_simple_cycle_traces.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn" (traces to traces) -> ` +
				`processor "nop" in pipeline "traces" -> ` +
				`connector "nop/conn" (traces to traces)`,
		},
		{
			name: "not_allowed_simple_cycle_metrics.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn" (metrics to metrics) -> ` +
				`processor "nop" in pipeline "metrics" -> ` +
				`connector "nop/conn" (metrics to metrics)`,
		},
		{
			name: "not_allowed_simple_cycle_logs.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn" (logs to logs) -> ` +
				`processor "nop" in pipeline "logs" -> ` +
				`connector "nop/conn" (logs to logs)`,
		},
		{
			name: "not_allowed_simple_cycle_profiles.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(xpipeline.SignalProfiles): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn" (profiles to profiles) -> ` +
				`processor "nop" in pipeline "profiles" -> ` +
				`connector "nop/conn" (profiles to profiles)`,
		},
		{
			name: "not_allowed_deep_cycle_traces.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"):  nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn1"): nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn2"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "2"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn2"), component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn2")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn1" (traces to traces) -> ` +
				`processor "nop" in pipeline "traces/2" -> ` +
				`connector "nop/conn" (traces to traces) -> ` +
				`processor "nop" in pipeline "traces/1" -> ` +
				`connector "nop/conn1" (traces to traces)`,
		},
		{
			name: "not_allowed_deep_cycle_metrics.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"):  nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn1"): nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn2"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalMetrics, "in"): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "2"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn2"), component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn2")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn1" (metrics to metrics) -> ` +
				`processor "nop" in pipeline "metrics/2" -> ` +
				`connector "nop/conn" (metrics to metrics) -> ` +
				`processor "nop" in pipeline "metrics/1" -> ` +
				`connector "nop/conn1" (metrics to metrics)`,
		},
		{
			name: "not_allowed_deep_cycle_logs.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"):  nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn1"): nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn2"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalLogs, "in"): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "2"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn2"), component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn2")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn" (logs to logs) -> ` +
				`processor "nop" in pipeline "logs/1" -> ` +
				`connector "nop/conn1" (logs to logs) -> ` +
				`processor "nop" in pipeline "logs/2" -> ` +
				`connector "nop/conn" (logs to logs)`,
		},
		{
			name: "not_allowed_deep_cycle_profiles.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "conn"):  nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn1"): nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "conn2"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "in"): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "2"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn1")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "conn2"), component.MustNewIDWithName("nop", "conn")},
				},
				pipeline.NewIDWithName(xpipeline.SignalProfiles, "out"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "conn2")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/conn1" (profiles to profiles) -> ` +
				`processor "nop" in pipeline "profiles/2" -> ` +
				`connector "nop/conn" (profiles to profiles) -> ` +
				`processor "nop" in pipeline "profiles/1" -> ` +
				`connector "nop/conn1" (profiles to profiles)`,
		},
		{
			name: "not_allowed_deep_cycle_multi_signal.yaml",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopExporterFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewIDWithName("nop", "fork"):      nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "count"):     nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "forkagain"): nopConnectorFactory.CreateDefaultConfig(),
				component.MustNewIDWithName("nop", "rawlog"):    nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "fork")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "copy1"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "fork")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "count")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "copy2"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "fork")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "forkagain")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "copy2a"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "forkagain")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "count")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "copy2b"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "forkagain")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "rawlog")},
				},
				pipeline.NewIDWithName(pipeline.SignalMetrics, "count"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "count")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
				pipeline.NewIDWithName(pipeline.SignalLogs, "raw"): {
					Receivers:  []component.ID{component.MustNewIDWithName("nop", "rawlog")},
					Processors: []component.ID{component.MustNewID("nop")},
					Exporters:  []component.ID{component.MustNewIDWithName("nop", "fork")}, // cannot loop back to "nop/fork"
				},
			},
			expected: `cycle detected: ` +
				`connector "nop/rawlog" (traces to logs) -> ` +
				`processor "nop" in pipeline "logs/raw" -> ` +
				`connector "nop/fork" (logs to traces) -> ` +
				`processor "nop" in pipeline "traces/copy2" -> ` +
				`connector "nop/forkagain" (traces to traces) -> ` +
				`processor "nop" in pipeline "traces/copy2b" -> ` +
				`connector "nop/rawlog" (traces to logs)`,
		},
		{
			name: "unknown_exporter_config",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("nop"), component.MustNewIDWithName("nop", "1")},
				},
			},
			expected: "failed to create \"nop/1\" exporter for data type \"traces\": exporter \"nop/1\" is not configured",
		},
		{
			name: "unknown_exporter_factory",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("unknown"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("unknown")},
				},
			},
			expected: "failed to create \"unknown\" exporter for data type \"traces\": exporter factory not available for: \"unknown\"",
		},
		{
			name: "unknown_processor_config",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("nop"), component.MustNewIDWithName("nop", "1")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"nop/1\" processor, in pipeline \"metrics\": processor \"nop/1\" is not configured",
		},
		{
			name: "unknown_processor_factory",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			processorCfgs: map[component.ID]component.Config{
				component.MustNewID("unknown"): nopProcessorFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalMetrics): {
					Receivers:  []component.ID{component.MustNewID("nop")},
					Processors: []component.ID{component.MustNewID("unknown")},
					Exporters:  []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"unknown\" processor, in pipeline \"metrics\": processor factory not available for: \"unknown\"",
		},
		{
			name: "unknown_receiver_config",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers: []component.ID{component.MustNewID("nop"), component.MustNewIDWithName("nop", "1")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"nop/1\" receiver for data type \"logs\": receiver \"nop/1\" is not configured",
		},
		{
			name: "unknown_receiver_factory",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("unknown"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewID(pipeline.SignalLogs): {
					Receivers: []component.ID{component.MustNewID("unknown")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "failed to create \"unknown\" receiver for data type \"logs\": receiver factory not available for: \"unknown\"",
		},
		{
			name: "unknown_connector_factory",
			receiverCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			exporterCfgs: map[component.ID]component.Config{
				component.MustNewID("nop"): nopReceiverFactory.CreateDefaultConfig(),
			},
			connectorCfgs: map[component.ID]component.Config{
				component.MustNewID("unknown"): nopConnectorFactory.CreateDefaultConfig(),
			},
			pipelineCfgs: pipelines.Config{
				pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
					Receivers: []component.ID{component.MustNewID("nop")},
					Exporters: []component.ID{component.MustNewID("unknown")},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
					Receivers: []component.ID{component.MustNewID("unknown")},
					Exporters: []component.ID{component.MustNewID("nop")},
				},
			},
			expected: "connector factory not available for: \"unknown\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := Settings{
				BuildInfo: component.NewDefaultBuildInfo(),
				Telemetry: componenttest.NewNopTelemetrySettings(),
				ReceiverBuilder: builders.NewReceiver(
					tt.receiverCfgs,
					map[component.Type]receiver.Factory{
						nopReceiverFactory.Type(): nopReceiverFactory,
						badReceiverFactory.Type(): badReceiverFactory,
					},
				),
				ProcessorBuilder: builders.NewProcessor(
					tt.processorCfgs,
					map[component.Type]processor.Factory{
						nopProcessorFactory.Type(): nopProcessorFactory,
						badProcessorFactory.Type(): badProcessorFactory,
					},
				),
				ExporterBuilder: builders.NewExporter(
					tt.exporterCfgs,
					map[component.Type]exporter.Factory{
						nopExporterFactory.Type(): nopExporterFactory,
						badExporterFactory.Type(): badExporterFactory,
					},
				),
				ConnectorBuilder: builders.NewConnector(
					tt.connectorCfgs,
					map[component.Type]connector.Factory{
						nopConnectorFactory.Type(): nopConnectorFactory,
						badConnectorFactory.Type(): badConnectorFactory,
						mfConnectorFactory.Type():  mfConnectorFactory,
					},
				),
				PipelineConfigs: tt.pipelineCfgs,
			}
			_, err := Build(context.Background(), set)
			assert.EqualError(t, err, tt.expected)
		})
	}
}

func TestUpdateReceivers(t *testing.T) {
	t.Run("with_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, true)
		testUpdateReceiversAddReceiver(t)
		testUpdateReceiversRemoveReceiver(t)
		testUpdateReceiversConfigChange(t)
		testUpdateReceiversNoChange(t)
		testUpdateReceiversPipelineSetChange(t)
		testUpdateReceiversAddRemoveAndRebuild(t)
		testUpdateReceiversConnectorUntouched(t)
	})
	t.Run("without_internal_telemetry", func(t *testing.T) {
		setObsConsumerGateForTest(t, false)
		testUpdateReceiversAddReceiver(t)
		testUpdateReceiversRemoveReceiver(t)
		testUpdateReceiversConfigChange(t)
		testUpdateReceiversNoChange(t)
		testUpdateReceiversPipelineSetChange(t)
		testUpdateReceiversAddRemoveAndRebuild(t)
		testUpdateReceiversConnectorUntouched(t)
	})
}

func TestUpdateReceivers_NilHost(t *testing.T) {
	pg := &Graph{
		componentGraph: simple.NewDirectedGraph(),
		pipelines:      make(map[pipeline.ID]*pipelineNodes),
		instanceIDs:    make(map[int64]*componentstatus.InstanceID),
		telemetry:      componenttest.NewNopTelemetrySettings(),
	}
	err := pg.UpdateReceivers(context.Background(), Settings{}, nil, nil, nil, nil)
	require.EqualError(t, err, "host cannot be nil")
}

// receiverFactories returns the standard receiver factory map for UpdateReceivers tests.
var testReceiverFactories = map[component.Type]receiver.Factory{
	testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
}

// updateReceiversTestGraph builds a graph with the given pipeline configs and starts it.
// Returns the graph, host, and Settings used to build it.
func updateReceiversTestGraph(t *testing.T,
	rcvrCfgs map[component.ID]component.Config,
	connCfgs map[component.ID]component.Config,
	pipelineConfigs pipelines.Config,
) (*Graph, *Host, Settings) {
	t.Helper()
	procCfgs := map[component.ID]component.Config{
		component.MustNewID("exampleprocessor"): testcomponents.ExampleProcessorFactory.CreateDefaultConfig(),
	}
	expCfgs := map[component.ID]component.Config{
		component.MustNewID("exampleexporter"): testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
	}
	if connCfgs == nil {
		connCfgs = map[component.ID]component.Config{}
	}

	connFactories := map[component.Type]connector.Factory{}
	if len(connCfgs) > 0 {
		connFactories[testcomponents.ExampleConnectorFactory.Type()] = testcomponents.ExampleConnectorFactory
	}

	set := Settings{
		Telemetry: componenttest.NewNopTelemetrySettings(),
		BuildInfo: component.NewDefaultBuildInfo(),
		ReceiverBuilder: builders.NewReceiver(
			rcvrCfgs,
			map[component.Type]receiver.Factory{
				testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
			},
		),
		ProcessorBuilder: builders.NewProcessor(
			procCfgs,
			map[component.Type]processor.Factory{
				testcomponents.ExampleProcessorFactory.Type(): testcomponents.ExampleProcessorFactory,
			},
		),
		ExporterBuilder: builders.NewExporter(
			expCfgs,
			map[component.Type]exporter.Factory{
				testcomponents.ExampleExporterFactory.Type(): testcomponents.ExampleExporterFactory,
			},
		),
		ConnectorBuilder: builders.NewConnector(connCfgs, connFactories),
		PipelineConfigs:  pipelineConfigs,
	}

	pg, err := Build(context.Background(), set)
	require.NoError(t, err)

	host := &Host{
		Reporter: status.NewReporter(
			func(*componentstatus.InstanceID, *componentstatus.Event) {},
			func(error) {},
		),
	}
	require.NoError(t, pg.StartAll(context.Background(), host))
	return pg, host, set
}

// receiverSnapshot captures the state of all receiver nodes in a graph
// so we can assert which receivers were or were not touched after an update.
type receiverSnapshot struct {
	component     component.Component
	stoppedBefore bool
}

func captureReceiverSnapshots(t *testing.T, pg *Graph) map[int64]receiverSnapshot {
	t.Helper()
	snapshots := make(map[int64]receiverSnapshot)
	for _, pipe := range pg.pipelines {
		for nodeID, node := range pipe.receivers {
			rn, ok := node.(*receiverNode)
			if !ok {
				continue
			}
			snapshots[nodeID] = receiverSnapshot{
				component:     rn.Component,
				stoppedBefore: rn.Component.(*testcomponents.ExampleReceiver).Stopped(),
			}
		}
	}
	return snapshots
}

// countReceiverNodes returns the number of receiverNode entries in a pipeline.
func countReceiverNodes(pipe *pipelineNodes) int {
	count := 0
	for _, node := range pipe.receivers {
		if _, ok := node.(*receiverNode); ok {
			count++
		}
	}
	return count
}

// assertUnchangedReceivers verifies that all receivers present in the snapshot
// that still exist in the graph have the same component instance and were not
// shut down.
func assertUnchangedReceivers(t *testing.T, pg *Graph, snapshots map[int64]receiverSnapshot) {
	t.Helper()
	for _, pipe := range pg.pipelines {
		for nodeID, node := range pipe.receivers {
			rn, ok := node.(*receiverNode)
			if !ok {
				continue
			}
			if snap, exists := snapshots[nodeID]; exists {
				assert.Same(t, snap.component, rn.Component,
					"unchanged receiver %q should keep the same component instance", rn.componentID)
				assert.Equal(t, snap.stoppedBefore, rn.Component.(*testcomponents.ExampleReceiver).Stopped(),
					"unchanged receiver %q Stopped() state should not have changed", rn.componentID)
			}
		}
	}
}

// changedReceiverIDs returns the set of receiver IDs whose configuration
// differs between old and new. Tests build both sides directly without ever
// starting a component on them, so a plain reflect.DeepEqual is safe here.
func changedReceiverIDs(oldCfgs, newCfgs map[component.ID]component.Config) map[component.ID]bool {
	changed := map[component.ID]bool{}
	for id, newCfg := range newCfgs {
		if oldCfg, ok := oldCfgs[id]; !ok || !reflect.DeepEqual(oldCfg, newCfg) {
			changed[id] = true
		}
	}
	return changed
}

// makeUpdatedSettings creates a new Settings with updated receiver builder and pipeline configs.
func makeUpdatedSettings(base Settings, newRcvrCfgs map[component.ID]component.Config, newPipelineCfgs pipelines.Config) Settings {
	updated := base
	updated.ReceiverBuilder = builders.NewReceiver(
		newRcvrCfgs,
		map[component.Type]receiver.Factory{
			testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
		},
	)
	updated.PipelineConfigs = newPipelineCfgs
	return updated
}

// testUpdateReceiversAddReceiver verifies that adding a new receiver to
// an existing pipeline creates and starts only the new receiver while
// leaving existing receivers untouched.
func testUpdateReceiversAddReceiver(t *testing.T) {
	t.Run("add_receiver", func(t *testing.T) {
		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"):              testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
			component.MustNewIDWithName("examplereceiver", "2"): testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		}
		initialPipelines := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			pipeline.NewID(pipeline.SignalMetrics): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, initialPipelines)
		snapshots := captureReceiverSnapshots(t, pg)

		// Add examplereceiver/2 to traces pipeline.
		updatedPipelines := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers: []component.ID{
					component.MustNewID("examplereceiver"),
					component.MustNewIDWithName("examplereceiver", "2"),
				},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			pipeline.NewID(pipeline.SignalMetrics): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		updatedSet := makeUpdatedSettings(set, rcvrCfgs, updatedPipelines)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, testReceiverFactories, host))

		// Existing receivers must be untouched.
		assertUnchangedReceivers(t, pg, snapshots)

		// Traces pipeline should now have 2 receivers, metrics still 1.
		assert.Equal(t, 2, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalTraces)]))
		assert.Equal(t, 1, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalMetrics)]))

		// New receiver should be started.
		for _, node := range pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers {
			rn, ok := node.(*receiverNode)
			if !ok {
				continue
			}
			assert.True(t, rn.Component.(*testcomponents.ExampleReceiver).Started(),
				"receiver %q should be started", rn.componentID)
		}

		// Data flows through the new receiver to the exporter.
		allReceivers := pg.getReceivers()
		for _, c := range allReceivers[pipeline.SignalTraces] {
			require.NoError(t, c.(*testcomponents.ExampleReceiver).ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		}
		for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
			assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// testUpdateReceiversRemoveReceiver verifies that removing a receiver from a
// pipeline shuts down and removes only the removed receiver.
func testUpdateReceiversRemoveReceiver(t *testing.T) {
	t.Run("remove_receiver", func(t *testing.T) {
		cfg1 := testcomponents.ExampleReceiverFactory.CreateDefaultConfig()
		cfg2 := testcomponents.ExampleReceiverFactory.CreateDefaultConfig()
		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"):              cfg1,
			component.MustNewIDWithName("examplereceiver", "2"): cfg2,
		}
		initialPipelines := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers: []component.ID{
					component.MustNewID("examplereceiver"),
					component.MustNewIDWithName("examplereceiver", "2"),
				},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, initialPipelines)
		assert.Equal(t, 2, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalTraces)]))

		// Capture the component that will be removed so we can verify it was shut down.
		var removedComponent *testcomponents.ExampleReceiver
		removedNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewIDWithName("examplereceiver", "2")).ID()
		for _, pipe := range pg.pipelines {
			for nodeID, node := range pipe.receivers {
				if nodeID == removedNodeID {
					removedComponent = node.(*receiverNode).Component.(*testcomponents.ExampleReceiver)
				}
			}
		}
		require.NotNil(t, removedComponent)
		stoppedBefore := removedComponent.Stopped()

		// Capture snapshot of the receiver that should survive.
		survivorNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewID("examplereceiver")).ID()
		snapshots := map[int64]receiverSnapshot{
			survivorNodeID: {
				component:     pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[survivorNodeID].(*receiverNode).Component,
				stoppedBefore: pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[survivorNodeID].(*receiverNode).Component.(*testcomponents.ExampleReceiver).Stopped(),
			},
		}

		// Remove examplereceiver/2 from the traces pipeline.
		updatedRcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"): cfg1,
		}
		updatedPipelines := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		updatedSet := makeUpdatedSettings(set, updatedRcvrCfgs, updatedPipelines)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, updatedRcvrCfgs), updatedRcvrCfgs, testReceiverFactories, host))

		// Should now have 1 receiver.
		assert.Equal(t, 1, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalTraces)]))

		// Surviving receiver should be untouched.
		assertUnchangedReceivers(t, pg, snapshots)

		// Removed receiver should have been shut down (Stopped changed from before).
		if !stoppedBefore {
			assert.True(t, removedComponent.Stopped(), "removed receiver should have been shut down")
		}

		// Removed node should no longer be in the graph.
		assert.Nil(t, pg.componentGraph.Node(removedNodeID), "removed receiver node should not exist in graph")

		// Data still flows through the remaining receiver.
		allReceivers := pg.getReceivers()
		for _, c := range allReceivers[pipeline.SignalTraces] {
			require.NoError(t, c.(*testcomponents.ExampleReceiver).ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		}
		for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
			assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// testUpdateReceiversConfigChange verifies that when a receiver's configuration
// changes (detected by reflect.DeepEqual), it is shut down and rebuilt while
// other receivers are left untouched.
//
// Note: the test component factory caches receiver instances by config value in
// a global map. To ensure the factory creates a genuinely new instance for the
// rebuilt receiver, we use struct configs with a distinguishing field so that
// the old and new configs are both different by DeepEqual and produce distinct
// cache keys in the factory.
func testUpdateReceiversConfigChange(t *testing.T) {
	t.Run("config_change_rebuilds_receiver", func(t *testing.T) {
		// Use struct values with a field so configs are distinguishable.
		type namedCfg struct{ Name string }
		cfg1 := &namedCfg{Name: "unchanged"}
		cfg2 := &namedCfg{Name: "original"}
		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"):              cfg1,
			component.MustNewIDWithName("examplereceiver", "2"): cfg2,
		}
		pipelineCfgs := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers: []component.ID{
					component.MustNewID("examplereceiver"),
					component.MustNewIDWithName("examplereceiver", "2"),
				},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, pipelineCfgs)

		// Capture the component that will be rebuilt.
		rebuiltNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewIDWithName("examplereceiver", "2")).ID()
		originalRebuilt := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[rebuiltNodeID].(*receiverNode).Component
		originalRebuiltStopped := originalRebuilt.(*testcomponents.ExampleReceiver).Stopped()

		// Capture snapshot for the unchanged receiver.
		unchangedNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewID("examplereceiver")).ID()
		snapshots := map[int64]receiverSnapshot{
			unchangedNodeID: {
				component:     pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[unchangedNodeID].(*receiverNode).Component,
				stoppedBefore: pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[unchangedNodeID].(*receiverNode).Component.(*testcomponents.ExampleReceiver).Stopped(),
			},
		}

		// Change the config for examplereceiver/2 to a structurally different value.
		newCfg2 := &namedCfg{Name: "changed"}
		newRcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"):              cfg1, // same
			component.MustNewIDWithName("examplereceiver", "2"): newCfg2,
		}

		updatedSet := makeUpdatedSettings(set, newRcvrCfgs, pipelineCfgs)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testReceiverFactories, host))

		// Still have 2 receivers.
		assert.Equal(t, 2, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalTraces)]))

		// Unchanged receiver should be the same instance.
		assertUnchangedReceivers(t, pg, snapshots)

		// The old receiver should have been shut down.
		if !originalRebuiltStopped {
			assert.True(t, originalRebuilt.(*testcomponents.ExampleReceiver).Stopped(),
				"old receiver should be shut down after config change")
		}

		// Rebuilt receiver should be a different component instance.
		newRebuilt := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[rebuiltNodeID].(*receiverNode).Component
		assert.NotSame(t, originalRebuilt, newRebuilt,
			"rebuilt receiver should be a new component instance")
		assert.True(t, newRebuilt.(*testcomponents.ExampleReceiver).Started(),
			"rebuilt receiver should be started")

		// Data flows through rebuilt receiver.
		allReceivers := pg.getReceivers()
		for _, c := range allReceivers[pipeline.SignalTraces] {
			require.NoError(t, c.(*testcomponents.ExampleReceiver).ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		}
		for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
			assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// testUpdateReceiversNoChange verifies that when nothing has changed in
// the receiver configuration, no receivers are stopped or rebuilt.
func testUpdateReceiversNoChange(t *testing.T) {
	t.Run("no_change_is_noop", func(t *testing.T) {
		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"): testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		}
		pipelineCfgs := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			pipeline.NewID(pipeline.SignalMetrics): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			pipeline.NewID(pipeline.SignalLogs): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, pipelineCfgs)
		snapshots := captureReceiverSnapshots(t, pg)
		nodeCountBefore := pg.componentGraph.Nodes().Len()

		// Call update with identical configs.
		updatedSet := makeUpdatedSettings(set, rcvrCfgs, pipelineCfgs)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, testReceiverFactories, host))

		// Every receiver should be the exact same instance as before.
		assertUnchangedReceivers(t, pg, snapshots)

		// Graph should have the same number of nodes.
		assert.Equal(t, nodeCountBefore, pg.componentGraph.Nodes().Len(),
			"graph node count should not change on no-op update")

		// Pipeline receiver counts should be unchanged.
		for pid := range pipelineCfgs {
			assert.Equal(t, 1, countReceiverNodes(pg.pipelines[pid]),
				"pipeline %s should still have 1 receiver", pid)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// testUpdateReceiversPipelineSetChange verifies that when a receiver's pipeline
// membership changes (e.g. the receiver is added to a new pipeline of the same
// signal type), it is rebuilt even though its config hasn't changed.
//
// Note: the test component factory caches receiver instances by config, so
// after rebuild the component pointer may be reused. We verify the rebuild
// occurred by confirming the old receiver was shut down and the receiver
// is present in both pipelines after the update.
func testUpdateReceiversPipelineSetChange(t *testing.T) {
	t.Run("pipeline_set_change_rebuilds_receiver", func(t *testing.T) {
		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"): testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		}
		// Start with the receiver in one traces pipeline only.
		initialPipelines := pipelines.Config{
			pipeline.NewIDWithName(pipeline.SignalTraces, "a"): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			pipeline.NewIDWithName(pipeline.SignalTraces, "b"): {
				Receivers:  []component.ID{},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, initialPipelines)

		rcvrNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewID("examplereceiver")).ID()
		originalComponent := pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "a")].receivers[rcvrNodeID].(*receiverNode).Component
		originalStopped := originalComponent.(*testcomponents.ExampleReceiver).Stopped()

		// Pipeline "b" should not have the receiver yet.
		_, hasBefore := pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "b")].receivers[rcvrNodeID]
		assert.False(t, hasBefore, "pipeline b should not have the receiver initially")

		// Update: add the same receiver to pipeline "b" as well.
		updatedPipelines := pipelines.Config{
			pipeline.NewIDWithName(pipeline.SignalTraces, "a"): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			pipeline.NewIDWithName(pipeline.SignalTraces, "b"): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		updatedSet := makeUpdatedSettings(set, rcvrCfgs, updatedPipelines)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, testReceiverFactories, host))

		// The old receiver should have been shut down as part of the rebuild.
		if !originalStopped {
			assert.True(t, originalComponent.(*testcomponents.ExampleReceiver).Stopped(),
				"old receiver should be shut down when pipeline set changes")
		}

		// Both pipelines should now have the receiver.
		assert.Equal(t, 1, countReceiverNodes(pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "a")]))
		assert.Equal(t, 1, countReceiverNodes(pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "b")]))

		// The rebuilt receiver should be started.
		newComponent := pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "a")].receivers[rcvrNodeID].(*receiverNode).Component
		assert.True(t, newComponent.(*testcomponents.ExampleReceiver).Started(),
			"rebuilt receiver should be started")

		// Data flows from the receiver to exporters in both pipelines.
		allReceivers := pg.getReceivers()
		for _, c := range allReceivers[pipeline.SignalTraces] {
			require.NoError(t, c.(*testcomponents.ExampleReceiver).ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		}
		for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
			assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// testUpdateReceiversAddRemoveAndRebuild tests a scenario where multiple
// changes happen at once: one receiver is added, one is removed, and one
// has its config changed. Unchanged receivers remain untouched.
func testUpdateReceiversAddRemoveAndRebuild(t *testing.T) {
	t.Run("add_remove_and_rebuild_simultaneously", func(t *testing.T) {
		// Use struct configs with a field so DeepEqual can distinguish them
		// and the factory cache creates separate instances.
		type namedCfg struct{ Name string }
		cfgKeep := &namedCfg{Name: "keep"}
		cfgRemove := &namedCfg{Name: "remove"}
		cfgRebuild := &namedCfg{Name: "rebuild_v1"}

		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewIDWithName("examplereceiver", "keep"):    cfgKeep,
			component.MustNewIDWithName("examplereceiver", "remove"):  cfgRemove,
			component.MustNewIDWithName("examplereceiver", "rebuild"): cfgRebuild,
		}
		initialPipelines := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers: []component.ID{
					component.MustNewIDWithName("examplereceiver", "keep"),
					component.MustNewIDWithName("examplereceiver", "remove"),
					component.MustNewIDWithName("examplereceiver", "rebuild"),
				},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, initialPipelines)
		assert.Equal(t, 3, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalTraces)]))

		// Capture snapshots.
		keepNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewIDWithName("examplereceiver", "keep")).ID()
		removeNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewIDWithName("examplereceiver", "remove")).ID()
		rebuildNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewIDWithName("examplereceiver", "rebuild")).ID()

		keepSnap := receiverSnapshot{
			component:     pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[keepNodeID].(*receiverNode).Component,
			stoppedBefore: pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[keepNodeID].(*receiverNode).Component.(*testcomponents.ExampleReceiver).Stopped(),
		}
		removedComponent := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[removeNodeID].(*receiverNode).Component.(*testcomponents.ExampleReceiver)
		removedStoppedBefore := removedComponent.Stopped()
		originalRebuild := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[rebuildNodeID].(*receiverNode).Component
		originalRebuildStopped := originalRebuild.(*testcomponents.ExampleReceiver).Stopped()

		// New config: remove "remove", change config of "rebuild", add "add".
		cfgAdd := &namedCfg{Name: "add"}
		newCfgRebuild := &namedCfg{Name: "rebuild_v2"}
		newRcvrCfgs := map[component.ID]component.Config{
			component.MustNewIDWithName("examplereceiver", "keep"):    cfgKeep,
			component.MustNewIDWithName("examplereceiver", "rebuild"): newCfgRebuild,
			component.MustNewIDWithName("examplereceiver", "add"):     cfgAdd,
		}
		updatedPipelines := pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers: []component.ID{
					component.MustNewIDWithName("examplereceiver", "keep"),
					component.MustNewIDWithName("examplereceiver", "rebuild"),
					component.MustNewIDWithName("examplereceiver", "add"),
				},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		updatedSet := makeUpdatedSettings(set, newRcvrCfgs, updatedPipelines)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testReceiverFactories, host))

		// Should have 3 receivers: keep, rebuild, add.
		assert.Equal(t, 3, countReceiverNodes(pg.pipelines[pipeline.NewID(pipeline.SignalTraces)]))

		// "keep" should be the same instance.
		keepNode := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[keepNodeID].(*receiverNode)
		assert.Same(t, keepSnap.component, keepNode.Component, "kept receiver should be same instance")
		assert.Equal(t, keepSnap.stoppedBefore, keepNode.Component.(*testcomponents.ExampleReceiver).Stopped(),
			"kept receiver Stopped() should not change")

		// "remove" should have been shut down and removed from graph.
		if !removedStoppedBefore {
			assert.True(t, removedComponent.Stopped(), "removed receiver should be stopped")
		}
		assert.Nil(t, pg.componentGraph.Node(removeNodeID), "removed receiver should not be in graph")

		// "rebuild" old component should have been shut down.
		if !originalRebuildStopped {
			assert.True(t, originalRebuild.(*testcomponents.ExampleReceiver).Stopped(),
				"old rebuild receiver should be stopped")
		}

		// "rebuild" should be a new component instance.
		rebuildNode := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[rebuildNodeID].(*receiverNode)
		assert.NotSame(t, originalRebuild, rebuildNode.Component, "rebuilt receiver should be new instance")
		assert.True(t, rebuildNode.Component.(*testcomponents.ExampleReceiver).Started(), "rebuilt receiver should be started")

		// "add" should be present and started.
		addNodeID := newReceiverNode(pipeline.SignalTraces, component.MustNewIDWithName("examplereceiver", "add")).ID()
		addNode, exists := pg.pipelines[pipeline.NewID(pipeline.SignalTraces)].receivers[addNodeID]
		require.True(t, exists, "added receiver should be in pipeline")
		assert.True(t, addNode.(*receiverNode).Component.(*testcomponents.ExampleReceiver).Started(), "added receiver should be started")

		// Data flows through all remaining receivers.
		allReceivers := pg.getReceivers()
		for _, c := range allReceivers[pipeline.SignalTraces] {
			require.NoError(t, c.(*testcomponents.ExampleReceiver).ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		}
		for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
			assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// testUpdateReceiversConnectorUntouched verifies that connector-as-receiver
// entries in pipeline receiver lists are not affected by UpdateReceivers.
func testUpdateReceiversConnectorUntouched(t *testing.T) {
	t.Run("connector_as_receiver_untouched", func(t *testing.T) {
		rcvrCfgs := map[component.ID]component.Config{
			component.MustNewID("examplereceiver"):              testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
			component.MustNewIDWithName("examplereceiver", "2"): testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		}
		connCfgs := map[component.ID]component.Config{
			component.MustNewID("exampleconnector"): testcomponents.ExampleConnectorFactory.CreateDefaultConfig(),
		}

		// Two pipelines connected by a connector:
		// traces/in -> exampleconnector -> traces/out
		initialPipelines := pipelines.Config{
			pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
				Receivers:  []component.ID{component.MustNewID("examplereceiver")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleconnector")},
			},
			pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
				Receivers:  []component.ID{component.MustNewID("exampleconnector")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, connCfgs, initialPipelines)

		// Count connector nodes in the "out" pipeline's receivers.
		outPipe := pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "out")]
		connectorCountBefore := 0
		var connectorNodeIDs []int64
		for nodeID, node := range outPipe.receivers {
			if _, ok := node.(*connectorNode); ok {
				connectorCountBefore++
				connectorNodeIDs = append(connectorNodeIDs, nodeID)
			}
		}
		assert.Equal(t, 1, connectorCountBefore, "out pipeline should have 1 connector-as-receiver")

		// Capture connector component reference.
		connectorComponents := make(map[int64]component.Component)
		for _, nodeID := range connectorNodeIDs {
			connectorComponents[nodeID] = outPipe.receivers[nodeID].(*connectorNode).Component
		}

		// Add a new receiver to the "in" pipeline. The connector in "out" should be unaffected.
		updatedPipelines := pipelines.Config{
			pipeline.NewIDWithName(pipeline.SignalTraces, "in"): {
				Receivers: []component.ID{
					component.MustNewID("examplereceiver"),
					component.MustNewIDWithName("examplereceiver", "2"),
				},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleconnector")},
			},
			pipeline.NewIDWithName(pipeline.SignalTraces, "out"): {
				Receivers:  []component.ID{component.MustNewID("exampleconnector")},
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}

		updatedSet := makeUpdatedSettings(set, rcvrCfgs, updatedPipelines)
		require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, testReceiverFactories, host))

		// Connector-as-receiver in "out" pipeline should be the same instance.
		outPipeAfter := pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "out")]
		for _, nodeID := range connectorNodeIDs {
			node, exists := outPipeAfter.receivers[nodeID]
			require.True(t, exists, "connector node should still exist in pipeline")
			cn, ok := node.(*connectorNode)
			require.True(t, ok, "node should still be a connectorNode")
			assert.Same(t, connectorComponents[nodeID], cn.Component,
				"connector component should be the same instance after receiver update")
		}

		// "in" pipeline should now have 2 receivers.
		assert.Equal(t, 2, countReceiverNodes(pg.pipelines[pipeline.NewIDWithName(pipeline.SignalTraces, "in")]))

		// Data flows end-to-end: receiver -> connector -> exporter.
		allReceivers := pg.getReceivers()
		for _, c := range allReceivers[pipeline.SignalTraces] {
			require.NoError(t, c.(*testcomponents.ExampleReceiver).ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		}
		for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
			assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
		}

		require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	})
}

// errReceiverConfig drives the failure behavior of errReceiver. The id field
// lets two otherwise-identical configs compare as different so a receiver can be
// forced to rebuild.
type errReceiverConfig struct {
	id           string
	failBuild    bool
	failStart    bool
	failShutdown bool
}

type errReceiver struct {
	consumer.ConsumeTracesFunc
	failStart    bool
	failShutdown bool
}

func (e *errReceiver) Start(context.Context, component.Host) error {
	if e.failStart {
		return errors.New("forced start error")
	}
	return nil
}

func (e *errReceiver) Shutdown(context.Context) error {
	if e.failShutdown {
		return errors.New("forced shutdown error")
	}
	return nil
}

var errReceiverType = component.MustNewType("errreceiver")

func newPartialErrReceiverFactory() receiver.Factory {
	return receiver.NewFactory(
		errReceiverType,
		func() component.Config { return &errReceiverConfig{} },
		receiver.WithTraces(func(_ context.Context, _ receiver.Settings, cfg component.Config, next consumer.Traces) (receiver.Traces, error) {
			c := cfg.(*errReceiverConfig)
			if c.failBuild {
				return nil, errors.New("forced build error")
			}
			return &errReceiver{ConsumeTracesFunc: next.ConsumeTraces, failStart: c.failStart, failShutdown: c.failShutdown}, nil
		}, component.StabilityLevelDevelopment),
	)
}

var testErrReceiverFactories = map[component.Type]receiver.Factory{
	testcomponents.ExampleReceiverFactory.Type(): testcomponents.ExampleReceiverFactory,
	errReceiverType: newPartialErrReceiverFactory(),
}

// errReceiverTestGraph builds and starts a traces graph whose receiver factory
// map includes both examplereceiver and errreceiver, for exercising the
// partial-reload failure paths in UpdateReceivers.
func errReceiverTestGraph(t *testing.T,
	rcvrCfgs map[component.ID]component.Config,
	pipelineConfigs pipelines.Config,
) (*Graph, *Host, Settings) {
	t.Helper()
	return receiverTestGraph(t, rcvrCfgs, testErrReceiverFactories, pipelineConfigs)
}

// receiverTestGraph builds and starts a graph with the given receivers and
// pipelines, an exampleprocessor and an exampleexporter.
func receiverTestGraph(t *testing.T,
	rcvrCfgs map[component.ID]component.Config,
	rcvrFactories map[component.Type]receiver.Factory,
	pipelineConfigs pipelines.Config,
) (*Graph, *Host, Settings) {
	t.Helper()
	procCfgs := map[component.ID]component.Config{
		component.MustNewID("exampleprocessor"): testcomponents.ExampleProcessorFactory.CreateDefaultConfig(),
	}
	expCfgs := map[component.ID]component.Config{
		component.MustNewID("exampleexporter"): testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
	}
	set := Settings{
		Telemetry:       componenttest.NewNopTelemetrySettings(),
		BuildInfo:       component.NewDefaultBuildInfo(),
		ReceiverBuilder: builders.NewReceiver(rcvrCfgs, rcvrFactories),
		ProcessorBuilder: builders.NewProcessor(
			procCfgs,
			map[component.Type]processor.Factory{testcomponents.ExampleProcessorFactory.Type(): testcomponents.ExampleProcessorFactory},
		),
		ExporterBuilder: builders.NewExporter(
			expCfgs,
			map[component.Type]exporter.Factory{testcomponents.ExampleExporterFactory.Type(): testcomponents.ExampleExporterFactory},
		),
		ConnectorBuilder: builders.NewConnector(map[component.ID]component.Config{}, map[component.Type]connector.Factory{}),
		PipelineConfigs:  pipelineConfigs,
	}

	pg, err := Build(context.Background(), set)
	require.NoError(t, err)
	host := &Host{
		Reporter: status.NewReporter(
			func(*componentstatus.InstanceID, *componentstatus.Event) {},
			func(error) {},
		),
	}
	require.NoError(t, pg.StartAll(context.Background(), host))
	return pg, host, set
}

func makeErrUpdatedSettings(base Settings, newRcvrCfgs map[component.ID]component.Config, newPipelineCfgs pipelines.Config) Settings {
	updated := base
	updated.ReceiverBuilder = builders.NewReceiver(newRcvrCfgs, testErrReceiverFactories)
	updated.PipelineConfigs = newPipelineCfgs
	return updated
}

func errTracesPipeline(receiverIDs ...component.ID) pipelines.Config {
	return pipelines.Config{
		pipeline.NewID(pipeline.SignalTraces): {
			Receivers:  receiverIDs,
			Processors: []component.ID{component.MustNewID("exampleprocessor")},
			Exporters:  []component.ID{component.MustNewID("exampleexporter")},
		},
	}
}

// The following tests cover the UpdateReceivers failure paths in the order the
// phases execute: shutting down removed/rebuilt receivers, then building, then
// starting the new ones.

func TestUpdateReceiversShutdownErrorOnRemove(t *testing.T) {
	exampleID := component.MustNewID("examplereceiver")
	errID := component.MustNewID("errreceiver")

	rcvrCfgs := map[component.ID]component.Config{
		exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		errID:     &errReceiverConfig{failShutdown: true},
	}
	pg, host, set := errReceiverTestGraph(t, rcvrCfgs, errTracesPipeline(exampleID, errID))

	// Remove the receiver whose Shutdown fails.
	newRcvrCfgs := map[component.ID]component.Config{exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig()}
	updatedSet := makeErrUpdatedSettings(set, newRcvrCfgs, errTracesPipeline(exampleID))

	err := pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testErrReceiverFactories, host)
	require.ErrorContains(t, err, "failed to shutdown receiver")
}

func TestUpdateReceiversShutdownErrorOnRebuild(t *testing.T) {
	exampleID := component.MustNewID("examplereceiver")
	errID := component.MustNewID("errreceiver")

	rcvrCfgs := map[component.ID]component.Config{
		exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		errID:     &errReceiverConfig{id: "v1", failShutdown: true},
	}
	pg, host, set := errReceiverTestGraph(t, rcvrCfgs, errTracesPipeline(exampleID, errID))

	// Change the receiver's config so it must be rebuilt; the old instance's
	// Shutdown fails.
	newRcvrCfgs := map[component.ID]component.Config{
		exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		errID:     &errReceiverConfig{id: "v2", failShutdown: true},
	}
	updatedSet := makeErrUpdatedSettings(set, newRcvrCfgs, errTracesPipeline(exampleID, errID))

	err := pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testErrReceiverFactories, host)
	require.ErrorContains(t, err, "failed to shutdown receiver")
}

func TestUpdateReceiversBuildError(t *testing.T) {
	exampleID := component.MustNewID("examplereceiver")
	errID := component.MustNewID("errreceiver")

	rcvrCfgs := map[component.ID]component.Config{exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig()}
	pg, host, set := errReceiverTestGraph(t, rcvrCfgs, errTracesPipeline(exampleID))

	// Add a receiver that fails to build.
	newRcvrCfgs := map[component.ID]component.Config{
		exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		errID:     &errReceiverConfig{failBuild: true},
	}
	updatedSet := makeErrUpdatedSettings(set, newRcvrCfgs, errTracesPipeline(exampleID, errID))

	err := pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testErrReceiverFactories, host)
	require.ErrorContains(t, err, "failed to build receiver")
}

func TestUpdateReceiversStartError(t *testing.T) {
	exampleID := component.MustNewID("examplereceiver")
	errID := component.MustNewID("errreceiver")

	rcvrCfgs := map[component.ID]component.Config{exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig()}
	pg, host, set := errReceiverTestGraph(t, rcvrCfgs, errTracesPipeline(exampleID))

	// Add a receiver that builds but fails to start.
	newRcvrCfgs := map[component.ID]component.Config{
		exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		errID:     &errReceiverConfig{failStart: true},
	}
	updatedSet := makeErrUpdatedSettings(set, newRcvrCfgs, errTracesPipeline(exampleID, errID))

	err := pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testErrReceiverFactories, host)
	require.ErrorContains(t, err, "failed to start receiver")
}

// sharedReceiverConfig is the key under which sharedReceiverFactory keeps one
// instance for every signal, the way the OTLP receiver keeps one server for
// traces, metrics and logs. The id field lets two configs compare as different
// so the receiver can be forced to rebuild.
type sharedReceiverConfig struct{ id string }

// sharedReceiver serves every signal from one instance. Each signal registers
// its next consumer when the factory is asked for that signal, as the OTLP
// receiver registers a handler per signal, so data for a signal that was not
// registered on this instance is rejected.
type sharedReceiver struct {
	// started and stopped are 1 once the instance was started or stopped.
	// Like internal/sharedcomponent, the instance starts and stops once no
	// matter how many nodes call Start and Shutdown.
	started atomic.Int32
	stopped atomic.Int32
	// signalsAtStart records how many signals were registered when the
	// instance started. A shared instance must be built for every signal
	// before it is started, or the signals built later are never served.
	signalsAtStart int
	nextTraces     consumer.Traces
	nextMetrics    consumer.Metrics
	onShutdown     func()
}

func (r *sharedReceiver) Start(context.Context, component.Host) error {
	if !r.started.CompareAndSwap(0, 1) {
		return nil
	}
	if r.nextTraces != nil {
		r.signalsAtStart++
	}
	if r.nextMetrics != nil {
		r.signalsAtStart++
	}
	return nil
}

func (r *sharedReceiver) Shutdown(context.Context) error {
	if r.stopped.CompareAndSwap(0, 1) && r.onShutdown != nil {
		r.onShutdown()
	}
	return nil
}

func (r *sharedReceiver) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	if r.stopped.Load() > 0 {
		return errors.New("shared receiver is stopped")
	}
	if r.nextTraces == nil {
		return errors.New("traces are not registered on this instance")
	}
	return r.nextTraces.ConsumeTraces(ctx, td)
}

func (r *sharedReceiver) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	if r.stopped.Load() > 0 {
		return errors.New("shared receiver is stopped")
	}
	if r.nextMetrics == nil {
		return errors.New("metrics are not registered on this instance")
	}
	return r.nextMetrics.ConsumeMetrics(ctx, md)
}

var sharedReceiverType = component.MustNewType("sharedreceiver")

// newSharedReceiverFactory returns a receiver factory that hands out one
// sharedReceiver per config to every signal, drops it from its registry when
// it is shut down (so that the next build creates a fresh instance) and
// records every instance it created in instances. This mirrors what
// internal/sharedcomponent does for the OTLP receiver.
func newSharedReceiverFactory(instances *[]*sharedReceiver) receiver.Factory {
	registry := map[*sharedReceiverConfig]*sharedReceiver{}
	loadOrStore := func(cfg component.Config) *sharedReceiver {
		key := cfg.(*sharedReceiverConfig)
		if r, ok := registry[key]; ok {
			return r
		}
		r := &sharedReceiver{onShutdown: func() { delete(registry, key) }}
		registry[key] = r
		*instances = append(*instances, r)
		return r
	}
	return receiver.NewFactory(
		sharedReceiverType,
		func() component.Config { return &sharedReceiverConfig{} },
		receiver.WithTraces(func(_ context.Context, _ receiver.Settings, cfg component.Config, next consumer.Traces) (receiver.Traces, error) {
			r := loadOrStore(cfg)
			r.nextTraces = next
			return r, nil
		}, component.StabilityLevelDevelopment),
		receiver.WithMetrics(func(_ context.Context, _ receiver.Settings, cfg component.Config, next consumer.Metrics) (receiver.Metrics, error) {
			r := loadOrStore(cfg)
			r.nextMetrics = next
			return r, nil
		}, component.StabilityLevelDevelopment),
	)
}

// newPerSignalReceiverFactory returns a receiver factory of the same type as
// newSharedReceiverFactory that creates a separate instance for every signal.
func newPerSignalReceiverFactory() receiver.Factory {
	return receiver.NewFactory(
		sharedReceiverType,
		func() component.Config { return &sharedReceiverConfig{} },
		receiver.WithTraces(func(_ context.Context, _ receiver.Settings, _ component.Config, next consumer.Traces) (receiver.Traces, error) {
			return &sharedReceiver{nextTraces: next}, nil
		}, component.StabilityLevelDevelopment),
		receiver.WithMetrics(func(_ context.Context, _ receiver.Settings, _ component.Config, next consumer.Metrics) (receiver.Metrics, error) {
			return &sharedReceiver{nextMetrics: next}, nil
		}, component.StabilityLevelDevelopment),
	)
}

// wrappedReceiver wraps a sharedReceiver, so that the nodes of every signal
// hold a different component while the instance behind them is shared.
type wrappedReceiver struct{ inner *sharedReceiver }

func (w *wrappedReceiver) Start(ctx context.Context, host component.Host) error {
	return w.inner.Start(ctx, host)
}

func (w *wrappedReceiver) Shutdown(ctx context.Context) error {
	return w.inner.Shutdown(ctx)
}

// newWrappedReceiverFactory returns a receiver factory of the same type as
// newSharedReceiverFactory that shares one instance per config but hands every
// signal its own wrapper around it.
func newWrappedReceiverFactory(instances *[]*sharedReceiver) receiver.Factory {
	shared := newSharedReceiverFactory(instances)
	return receiver.NewFactory(
		sharedReceiverType,
		func() component.Config { return &sharedReceiverConfig{} },
		receiver.WithTraces(func(ctx context.Context, set receiver.Settings, cfg component.Config, next consumer.Traces) (receiver.Traces, error) {
			r, err := shared.CreateTraces(ctx, set, cfg, next)
			if err != nil {
				return nil, err
			}
			return &wrappedReceiver{inner: r.(*sharedReceiver)}, nil
		}, component.StabilityLevelDevelopment),
		receiver.WithMetrics(func(ctx context.Context, set receiver.Settings, cfg component.Config, next consumer.Metrics) (receiver.Metrics, error) {
			r, err := shared.CreateMetrics(ctx, set, cfg, next)
			if err != nil {
				return nil, err
			}
			return &wrappedReceiver{inner: r.(*sharedReceiver)}, nil
		}, component.StabilityLevelDevelopment),
	)
}

// sharedReceiverPipelines returns a traces and a metrics pipeline, both fed by
// recvID, plus any extra pipelines.
func sharedReceiverPipelines(recvID component.ID, extra pipelines.Config) pipelines.Config {
	cfg := pipelines.Config{
		pipeline.NewID(pipeline.SignalTraces): {
			Receivers:  []component.ID{recvID},
			Processors: []component.ID{component.MustNewID("exampleprocessor")},
			Exporters:  []component.ID{component.MustNewID("exampleexporter")},
		},
		pipeline.NewID(pipeline.SignalMetrics): {
			Receivers:  []component.ID{recvID},
			Processors: []component.ID{component.MustNewID("exampleprocessor")},
			Exporters:  []component.ID{component.MustNewID("exampleexporter")},
		},
	}
	maps.Copy(cfg, extra)
	return cfg
}

// sharedReceiverNodeComponent returns the receiver component held by the node
// of recvID in the pipeline of the given signal.
func sharedReceiverNodeComponent(t *testing.T, pg *Graph, signal pipeline.Signal, recvID component.ID) component.Component {
	t.Helper()
	nodeID := newReceiverNode(signal, recvID).ID()
	node := pg.componentGraph.Node(nodeID)
	require.NotNil(t, node, "receiver %q should have a node for signal %q", recvID, signal)
	return node.(*receiverNode).Component
}

// TestUpdateReceiversSharedInstanceRemovedFromOneSignal verifies that removing
// a receiver from the metrics pipeline while it stays in the traces pipeline
// rebuilds the traces node when both nodes hold one shared instance. Shutting
// down the metrics node stops the shared instance for traces as well, so the
// traces node must not be left holding a stopped component.
func TestUpdateReceiversSharedInstanceRemovedFromOneSignal(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	sharedCfg := &sharedReceiverConfig{id: "v1"}
	rcvrCfgs := map[component.ID]component.Config{sharedID: sharedCfg}

	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(sharedID, nil))
	require.Len(t, instances, 1, "one instance serves both signals")
	assert.Equal(t, 2, instances[0].signalsAtStart)

	// Same receiver config, metrics pipeline drops the receiver.
	updatedPipelines := sharedReceiverPipelines(sharedID, nil)
	updatedPipelines[pipeline.NewID(pipeline.SignalMetrics)].Receivers = nil
	updatedSet := makeErrUpdatedSettings(set, rcvrCfgs, updatedPipelines)
	updatedSet.ReceiverBuilder = builders.NewReceiver(rcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, factories, host))

	assert.Nil(t, pg.componentGraph.Node(newReceiverNode(pipeline.SignalMetrics, sharedID).ID()), "metrics node should be removed")
	assert.EqualValues(t, 1, instances[0].stopped.Load(), "the shared instance is stopped by the metrics removal")

	// The traces node must hold a running instance that serves traces.
	tracesRcvr := sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, sharedID).(*sharedReceiver)
	assert.EqualValues(t, 0, tracesRcvr.stopped.Load(), "the traces node must not hold a stopped instance")
	assert.EqualValues(t, 1, tracesRcvr.started.Load())
	require.NoError(t, tracesRcvr.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
		assert.NotEmpty(t, e.(*testcomponents.ExampleExporter).Traces)
	}
	require.Error(t, tracesRcvr.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(1)),
		"metrics are no longer registered on the rebuilt instance")

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestUpdateReceiversSharedInstanceAddedToSignal verifies that adding a
// receiver to the metrics pipeline while it already runs in the traces
// pipeline rebuilds the traces node. Otherwise the metrics node would be built
// on the instance that is already running, which never serves metrics.
func TestUpdateReceiversSharedInstanceAddedToSignal(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v1"}}

	// The metrics pipeline starts out without the receiver.
	initialPipelines := sharedReceiverPipelines(sharedID, nil)
	initialPipelines[pipeline.NewID(pipeline.SignalMetrics)].Receivers = nil
	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, initialPipelines)
	require.Len(t, instances, 1)
	assert.Equal(t, 1, instances[0].signalsAtStart)

	// Same receiver config, metrics pipeline adds the receiver.
	updatedSet := makeErrUpdatedSettings(set, rcvrCfgs, sharedReceiverPipelines(sharedID, nil))
	updatedSet.ReceiverBuilder = builders.NewReceiver(rcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, factories, host))

	require.Len(t, instances, 2, "the traces node is rebuilt together with the added metrics node")
	assert.EqualValues(t, 1, instances[0].stopped.Load())
	rebuilt := instances[1]
	assert.EqualValues(t, 1, rebuilt.started.Load())
	assert.Equal(t, 2, rebuilt.signalsAtStart, "both signals must be built before the shared instance starts")
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, sharedID))
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, sharedID))

	require.NoError(t, rebuilt.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	require.NoError(t, rebuilt.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(1)))
	exporters := pg.GetExporters()
	expID := component.MustNewID("exampleexporter")
	assert.Len(t, exporters[pipeline.SignalTraces][expID].(*testcomponents.ExampleExporter).Traces, 1)
	assert.Len(t, exporters[pipeline.SignalMetrics][expID].(*testcomponents.ExampleExporter).Metrics, 1)

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestUpdateReceiversSharedInstanceMembershipChange verifies that a pipeline
// membership change seen by one signal's node rebuilds every node that holds
// the shared instance, that all of them are built before any is started, and
// that data for every signal flows after the reload.
func TestUpdateReceiversSharedInstanceMembershipChange(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v1"}}

	// A second metrics pipeline starts out without the receiver.
	metrics2 := pipeline.NewIDWithName(pipeline.SignalMetrics, "2")
	metrics2Cfg := func(receivers ...component.ID) pipelines.Config {
		return pipelines.Config{
			metrics2: {
				Receivers:  receivers,
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}
	}
	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(sharedID, metrics2Cfg()))
	require.Len(t, instances, 1)

	// Add the receiver to the second metrics pipeline. Only the metrics node
	// sees a membership change.
	updatedPipelines := sharedReceiverPipelines(sharedID, metrics2Cfg(sharedID))
	updatedSet := makeErrUpdatedSettings(set, rcvrCfgs, updatedPipelines)
	updatedSet.ReceiverBuilder = builders.NewReceiver(rcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, factories, host))

	require.Len(t, instances, 2, "the shared instance is rebuilt once")
	assert.EqualValues(t, 1, instances[0].stopped.Load())
	rebuilt := instances[1]
	assert.EqualValues(t, 1, rebuilt.started.Load())
	assert.EqualValues(t, 0, rebuilt.stopped.Load())
	assert.Equal(t, 2, rebuilt.signalsAtStart, "both signals must be built before the shared instance starts")
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, sharedID))
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, sharedID))
	assert.Same(t, pg.pipelines[pipeline.NewID(pipeline.SignalMetrics)].receivers[newReceiverNode(pipeline.SignalMetrics, sharedID).ID()],
		pg.pipelines[metrics2].receivers[newReceiverNode(pipeline.SignalMetrics, sharedID).ID()])

	// Data for both signals flows again. The two metrics pipelines share one
	// exporter node, which therefore receives the metrics twice.
	require.NoError(t, rebuilt.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	require.NoError(t, rebuilt.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(1)))
	exporters := pg.GetExporters()
	expID := component.MustNewID("exampleexporter")
	assert.Len(t, exporters[pipeline.SignalTraces][expID].(*testcomponents.ExampleExporter).Traces, 1)
	assert.Len(t, exporters[pipeline.SignalMetrics][expID].(*testcomponents.ExampleExporter).Metrics, 2)

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestUpdateReceiversSharedInstanceConfigChange verifies the order in which a
// shared instance is rebuilt after its configuration changed: every signal's
// node is built before the instance is started.
func TestUpdateReceiversSharedInstanceConfigChange(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v1"}}

	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(sharedID, nil))

	newRcvrCfgs := map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v2"}}
	updatedSet := makeErrUpdatedSettings(set, newRcvrCfgs, sharedReceiverPipelines(sharedID, nil))
	updatedSet.ReceiverBuilder = builders.NewReceiver(newRcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, factories, host))

	require.Len(t, instances, 2)
	assert.EqualValues(t, 1, instances[0].stopped.Load())
	assert.EqualValues(t, 1, instances[1].started.Load())
	assert.Equal(t, 2, instances[1].signalsAtStart, "both signals must be built before the shared instance starts")
	assert.Same(t, instances[1], sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, sharedID))
	assert.Same(t, instances[1], sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, sharedID))

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestUpdateReceiversSeparateInstancesPerSignal verifies that a receiver whose
// factory creates a separate instance for every signal is rebuilt for the
// signals that did not change as well, since the graph cannot tell that its
// instances are separate: the traces node is restarted with a new instance
// when the receiver is removed from the metrics pipeline.
func TestUpdateReceiversSeparateInstancesPerSignal(t *testing.T) {
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newPerSignalReceiverFactory()}
	recvID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{recvID: &sharedReceiverConfig{id: "v1"}}

	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(recvID, nil))
	tracesRcvr := sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, recvID).(*sharedReceiver)
	metricsRcvr := sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, recvID).(*sharedReceiver)
	require.NotSame(t, tracesRcvr, metricsRcvr)

	updatedPipelines := sharedReceiverPipelines(recvID, nil)
	updatedPipelines[pipeline.NewID(pipeline.SignalMetrics)].Receivers = nil
	updatedSet := makeErrUpdatedSettings(set, rcvrCfgs, updatedPipelines)
	updatedSet.ReceiverBuilder = builders.NewReceiver(rcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, factories, host))

	assert.EqualValues(t, 1, metricsRcvr.stopped.Load())
	assert.EqualValues(t, 1, tracesRcvr.stopped.Load())
	rebuilt := sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, recvID).(*sharedReceiver)
	assert.NotSame(t, tracesRcvr, rebuilt, "the traces node is rebuilt")
	assert.EqualValues(t, 1, rebuilt.started.Load())
	assert.EqualValues(t, 0, rebuilt.stopped.Load())
	require.NoError(t, rebuilt.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestUpdateReceiversSharedInstanceBehindWrappers verifies that the nodes of
// one receiver ID are rebuilt together when the factory hands every signal a
// different wrapper around one shared instance, so that the components held by
// the nodes differ while the instance behind them is the same.
func TestUpdateReceiversSharedInstanceBehindWrappers(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newWrappedReceiverFactory(&instances)}
	recvID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{recvID: &sharedReceiverConfig{id: "v1"}}

	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(recvID, nil))
	require.Len(t, instances, 1)
	require.NotSame(t,
		sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, recvID),
		sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, recvID))

	updatedPipelines := sharedReceiverPipelines(recvID, nil)
	updatedPipelines[pipeline.NewID(pipeline.SignalMetrics)].Receivers = nil
	updatedSet := makeErrUpdatedSettings(set, rcvrCfgs, updatedPipelines)
	updatedSet.ReceiverBuilder = builders.NewReceiver(rcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, factories, host))

	require.Len(t, instances, 2, "the traces node is rebuilt together with the removed metrics node")
	assert.EqualValues(t, 1, instances[0].stopped.Load())
	tracesRcvr := sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, recvID).(*wrappedReceiver).inner
	assert.Same(t, instances[1], tracesRcvr)
	assert.EqualValues(t, 1, tracesRcvr.started.Load())
	assert.EqualValues(t, 0, tracesRcvr.stopped.Load())

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// statusRecorder is a status.Reporter that records, in order, the statuses
// reported for each instance and its removal, and forwards every call to the
// wrapped reporter.
type statusRecorder struct {
	status.Reporter
	mu      sync.Mutex
	records []statusRecord
}

type statusRecord struct {
	id    *componentstatus.InstanceID
	event string
}

var removedEvent = componentstatus.StatusRemoved.String()

func (r *statusRecorder) ReportStatus(id *componentstatus.InstanceID, ev *componentstatus.Event) {
	r.record(id, ev.Status().String())
	r.Reporter.ReportStatus(id, ev)
}

func (r *statusRecorder) ReportRemoved(id *componentstatus.InstanceID) {
	r.record(id, removedEvent)
	r.Reporter.ReportRemoved(id)
}

func (r *statusRecorder) record(id *componentstatus.InstanceID, event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, statusRecord{id: id, event: event})
}

// history returns, in order, what was recorded for id.
func (r *statusRecorder) history(id *componentstatus.InstanceID) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var events []string
	for _, rec := range r.records {
		if rec.id == id {
			events = append(events, rec.event)
		}
	}
	return events
}

// removedCount returns how many removals were recorded.
func (r *statusRecorder) removedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, rec := range r.records {
		if rec.event == removedEvent {
			count++
		}
	}
	return count
}

// stopThenRemove is what a partial reload records for an instance it replaces:
// the graph reports the node stopped, then removes the instance.
var stopThenRemove = []string{
	componentstatus.StatusStopping.String(),
	componentstatus.StatusStopped.String(),
	removedEvent,
}

// TestUpdateReceiversRemovesReplacedInstances verifies that a partial reload
// removes from the status reporter the instances of the receiver nodes it
// removes or rebuilds, only after reporting them stopped, and keeps the
// instance of an unchanged receiver.
func TestUpdateReceiversRemovesReplacedInstances(t *testing.T) {
	type namedCfg struct{ Name string }
	keepID := component.MustNewIDWithName("examplereceiver", "keep")
	removeID := component.MustNewIDWithName("examplereceiver", "remove")
	rebuildID := component.MustNewIDWithName("examplereceiver", "rebuild")
	rcvrCfgs := map[component.ID]component.Config{
		keepID:    &namedCfg{Name: "keep"},
		removeID:  &namedCfg{Name: "remove"},
		rebuildID: &namedCfg{Name: "rebuild_v1"},
	}
	tracesPipeline := func(recvIDs ...component.ID) pipelines.Config {
		return pipelines.Config{
			pipeline.NewID(pipeline.SignalTraces): {
				Receivers:  recvIDs,
				Processors: []component.ID{component.MustNewID("exampleprocessor")},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}
	}

	pg, host, set := updateReceiversTestGraph(t, rcvrCfgs, nil, tracesPipeline(keepID, removeID, rebuildID))
	recorder := &statusRecorder{Reporter: host.Reporter}
	host.Reporter = recorder

	keepNodeID := newReceiverNode(pipeline.SignalTraces, keepID).ID()
	rebuildNodeID := newReceiverNode(pipeline.SignalTraces, rebuildID).ID()
	keepInstance := pg.instanceIDs[keepNodeID]
	removedInstance := pg.instanceIDs[newReceiverNode(pipeline.SignalTraces, removeID).ID()]
	oldRebuildInstance := pg.instanceIDs[rebuildNodeID]
	require.NotNil(t, keepInstance)
	require.NotNil(t, removedInstance)
	require.NotNil(t, oldRebuildInstance)

	// Remove "remove" and change the config of "rebuild".
	newRcvrCfgs := map[component.ID]component.Config{
		keepID:    rcvrCfgs[keepID],
		rebuildID: &namedCfg{Name: "rebuild_v2"},
	}
	updatedSet := makeUpdatedSettings(set, newRcvrCfgs, tracesPipeline(keepID, rebuildID))
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testReceiverFactories, host))

	assert.Equal(t, stopThenRemove, recorder.history(removedInstance), "the removed receiver")
	assert.Equal(t, stopThenRemove, recorder.history(oldRebuildInstance), "the old instance of the rebuilt receiver")
	assert.Empty(t, recorder.history(keepInstance), "the unchanged receiver")
	assert.Equal(t, 2, recorder.removedCount())
	assert.Same(t, keepInstance, pg.instanceIDs[keepNodeID], "the unchanged receiver should keep its instance")
	newRebuildInstance := pg.instanceIDs[rebuildNodeID]
	require.NotNil(t, newRebuildInstance)
	assert.NotSame(t, oldRebuildInstance, newRebuildInstance, "the rebuilt receiver should get a new instance")
	assert.NotContains(t, recorder.history(newRebuildInstance), removedEvent)

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestUpdateReceiversRemovesSharedInstanceNodes verifies that when a receiver
// shares one instance across signals, a partial reload removes from the status
// reporter the instances of all nodes that held it, including the node that is
// rebuilt only because it shares the instance.
func TestUpdateReceiversRemovesSharedInstanceNodes(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v1"}}

	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(sharedID, nil))
	require.Len(t, instances, 1, "one instance serves both signals")
	recorder := &statusRecorder{Reporter: host.Reporter}
	host.Reporter = recorder

	tracesNodeID := newReceiverNode(pipeline.SignalTraces, sharedID).ID()
	oldTracesInstance := pg.instanceIDs[tracesNodeID]
	oldMetricsInstance := pg.instanceIDs[newReceiverNode(pipeline.SignalMetrics, sharedID).ID()]
	require.NotNil(t, oldTracesInstance)
	require.NotNil(t, oldMetricsInstance)

	// The metrics pipeline drops the receiver, so the traces node is rebuilt too.
	updatedPipelines := sharedReceiverPipelines(sharedID, nil)
	updatedPipelines[pipeline.NewID(pipeline.SignalMetrics)].Receivers = nil
	updatedSet := makeErrUpdatedSettings(set, rcvrCfgs, updatedPipelines)
	updatedSet.ReceiverBuilder = builders.NewReceiver(rcvrCfgs, factories)
	require.NoError(t, pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, rcvrCfgs), rcvrCfgs, factories, host))
	require.Len(t, instances, 2, "the traces node is rebuilt on a new instance")

	assert.Equal(t, stopThenRemove, recorder.history(oldMetricsInstance), "the removed metrics node")
	assert.Equal(t, stopThenRemove, recorder.history(oldTracesInstance), "the traces node rebuilt because it shares the instance")
	assert.Equal(t, 2, recorder.removedCount())
	newTracesInstance := pg.instanceIDs[tracesNodeID]
	require.NotNil(t, newTracesInstance)
	assert.NotSame(t, oldTracesInstance, newTracesInstance, "the rebuilt traces node should get a new instance")
	assert.NotContains(t, recorder.history(newTracesInstance), removedEvent)

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// TestShutdownAllAfterUpdateReceiversBuildError verifies that the graph can
// still be shut down after a partial reload failed while building a receiver.
// The failed node stays in the graph without a component, and the collector
// falls back to a full reload that shuts the whole service down, so
// ShutdownAll must skip that node and still stop every other component.
func TestShutdownAllAfterUpdateReceiversBuildError(t *testing.T) {
	exampleID := component.MustNewID("examplereceiver")
	errID := component.MustNewID("errreceiver")

	rcvrCfgs := map[component.ID]component.Config{exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig()}
	pg, host, set := errReceiverTestGraph(t, rcvrCfgs, errTracesPipeline(exampleID))

	newRcvrCfgs := map[component.ID]component.Config{
		exampleID: testcomponents.ExampleReceiverFactory.CreateDefaultConfig(),
		errID:     &errReceiverConfig{failBuild: true},
	}
	updatedSet := makeErrUpdatedSettings(set, newRcvrCfgs, errTracesPipeline(exampleID, errID))

	err := pg.UpdateReceivers(context.Background(), updatedSet, changedReceiverIDs(rcvrCfgs, newRcvrCfgs), newRcvrCfgs, testErrReceiverFactories, host)
	require.ErrorContains(t, err, "failed to build receiver")

	require.NotPanics(t, func() {
		err = pg.ShutdownAll(context.Background(), host.Reporter)
	})
	require.NoError(t, err)

	for _, pipe := range pg.pipelines {
		for _, node := range pipe.receivers {
			rn := node.(*receiverNode)
			if rn.componentID == errID {
				assert.Nil(t, rn.Component, "the receiver that failed to build has no component")
				continue
			}
			assert.True(t, rn.Component.(*testcomponents.ExampleReceiver).Stopped(),
				"receiver %q should be shut down", rn.componentID)
		}
		for _, node := range pipe.exporters {
			assert.True(t, node.(*exporterNode).Component.(*testcomponents.ExampleExporter).Stopped(),
				"exporter %q should be shut down", node.(*exporterNode).componentID)
		}
	}
}

// This receiver sends a dummy payload to all its consumers as soon as it starts
type testEagerReceiver struct {
	next []consumer.Traces
}

func (ter *testEagerReceiver) Start(ctx context.Context, _ component.Host) error {
	td := ptrace.NewTraces()
	var err error
	for _, consumer := range ter.next {
		err = errors.Join(err, consumer.ConsumeTraces(ctx, td))
	}
	return err
}

func (ter *testEagerReceiver) Shutdown(context.Context) error {
	return nil
}

var _ receiver.Traces = (*testEagerReceiver)(nil)

// This exporter returns an error if it receives traces before it has been started
type testStartableExporter struct {
	started bool
}

func (tse *testStartableExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{}
}

func (tse *testStartableExporter) ConsumeTraces(context.Context, ptrace.Traces) error {
	if !tse.started {
		return errors.New("not started")
	}
	return nil
}

func (tse *testStartableExporter) Start(context.Context, component.Host) error {
	tse.started = true
	return nil
}

func (tse *testStartableExporter) Shutdown(context.Context) error {
	return nil
}

var _ exporter.Traces = (*testStartableExporter)(nil)

func TestSharedReceiverStartOrder(t *testing.T) {
	// Test that a shared receiver will not start before an exporter it sends to

	// Define component factories

	sharedType := component.MustNewType("shared")
	var sharedReceiver *testEagerReceiver
	sharedReceiverFactory := receiver.NewFactory(
		sharedType,
		func() component.Config { return nil },
		receiver.WithTraces(func(_ context.Context, _ receiver.Settings, _ component.Config, next consumer.Traces) (receiver.Traces, error) {
			sharedReceiver.next = append(sharedReceiver.next, next)
			return sharedReceiver, nil
		}, component.StabilityLevelStable),
	)

	startableType := component.MustNewType("startable")
	startableExporterFactory := exporter.NewFactory(
		startableType,
		func() component.Config { return nil },
		exporter.WithTraces(func(context.Context, exporter.Settings, component.Config) (exporter.Traces, error) {
			return &testStartableExporter{}, nil
		}, component.StabilityLevelStable),
	)

	// To check that the outcome isn't affected by how the topological sort decides to arbitrarily order nodes from separate pipelines,
	// we try 10 different names for one instance of the shared receiver, resulting in 10 different node IDs and 10 different initial node orders.
	for i := range 10 {
		sharedReceiver = &testEagerReceiver{} // Reset shared instance
		otherReceiverName := strconv.Itoa(i)

		// Build the pipeline
		set := Settings{
			Telemetry: componenttest.NewNopTelemetrySettings(),
			BuildInfo: component.NewDefaultBuildInfo(),
			ReceiverBuilder: builders.NewReceiver(
				map[component.ID]component.Config{
					component.NewID(sharedType):                            sharedReceiverFactory.CreateDefaultConfig(),
					component.NewIDWithName(sharedType, otherReceiverName): sharedReceiverFactory.CreateDefaultConfig(),
				},
				map[component.Type]receiver.Factory{sharedType: sharedReceiverFactory},
			),
			ProcessorBuilder: builders.NewProcessor(nil, nil),
			ExporterBuilder: builders.NewExporter(
				map[component.ID]component.Config{
					component.NewID(startableType):              startableExporterFactory.CreateDefaultConfig(),
					component.NewIDWithName(startableType, "2"): startableExporterFactory.CreateDefaultConfig(),
				},
				map[component.Type]exporter.Factory{startableType: startableExporterFactory},
			),
			ConnectorBuilder: builders.NewConnector(nil, nil),
			PipelineConfigs: pipelines.Config{
				pipeline.NewID(pipeline.SignalTraces): {
					Receivers: []component.ID{component.NewID(sharedType)},
					Exporters: []component.ID{component.NewID(startableType)},
				},
				pipeline.NewIDWithName(pipeline.SignalTraces, "2"): {
					Receivers: []component.ID{component.NewIDWithName(sharedType, otherReceiverName)},
					Exporters: []component.ID{component.NewIDWithName(startableType, "2")},
				},
			},
		}

		pg, err := Build(context.Background(), set)
		require.NoError(t, err)

		// Check that no "not started" errors bubble up from the processors during startup
		require.NoError(t, pg.StartAll(context.Background(), &Host{
			Reporter: status.NewReporter(func(*componentstatus.InstanceID, *componentstatus.Event) {}, func(error) {}),
		}))
	}
}

func TestProcessorSettingsPipelineID(t *testing.T) {
	procType := component.MustNewType("recording")
	sharedProcID := component.NewIDWithName(procType, "shared")

	var gotSettings []processor.Settings
	procFactory := xprocessor.NewFactory(
		procType,
		func() component.Config { return &struct{}{} },
		xprocessor.WithTraces(func(_ context.Context, set processor.Settings, _ component.Config, _ consumer.Traces) (processor.Traces, error) {
			gotSettings = append(gotSettings, set)
			return &errComponent{}, nil
		}, component.StabilityLevelDevelopment),
		xprocessor.WithMetrics(func(_ context.Context, set processor.Settings, _ component.Config, _ consumer.Metrics) (processor.Metrics, error) {
			gotSettings = append(gotSettings, set)
			return &errComponent{}, nil
		}, component.StabilityLevelDevelopment),
		xprocessor.WithLogs(func(_ context.Context, set processor.Settings, _ component.Config, _ consumer.Logs) (processor.Logs, error) {
			gotSettings = append(gotSettings, set)
			return &errComponent{}, nil
		}, component.StabilityLevelDevelopment),
		xprocessor.WithProfiles(func(_ context.Context, set processor.Settings, _ component.Config, _ xconsumer.Profiles) (xprocessor.Profiles, error) {
			gotSettings = append(gotSettings, set)
			return &errComponent{}, nil
		}, component.StabilityLevelDevelopment),
	)

	nopRecvID := component.NewID(receivertest.NopType)
	nopExpID := component.NewID(exportertest.NopType)

	tracesP1 := pipeline.NewIDWithName(pipeline.SignalTraces, "1")
	tracesP2 := pipeline.NewIDWithName(pipeline.SignalTraces, "2")
	metricsP := pipeline.NewID(pipeline.SignalMetrics)
	logsP := pipeline.NewID(pipeline.SignalLogs)
	profilesP := pipeline.NewID(xpipeline.SignalProfiles)

	set := Settings{
		Telemetry: componenttest.NewNopTelemetrySettings(),
		BuildInfo: component.NewDefaultBuildInfo(),
		ReceiverBuilder: builders.NewReceiver(
			map[component.ID]component.Config{nopRecvID: receivertest.NewNopFactory().CreateDefaultConfig()},
			map[component.Type]receiver.Factory{receivertest.NopType: receivertest.NewNopFactory()},
		),
		ProcessorBuilder: builders.NewProcessor(
			map[component.ID]component.Config{sharedProcID: procFactory.CreateDefaultConfig()},
			map[component.Type]processor.Factory{procType: procFactory},
		),
		ExporterBuilder: builders.NewExporter(
			map[component.ID]component.Config{nopExpID: exportertest.NewNopFactory().CreateDefaultConfig()},
			map[component.Type]exporter.Factory{exportertest.NopType: exportertest.NewNopFactory()},
		),
		ConnectorBuilder: builders.NewConnector(nil, nil),
		PipelineConfigs: pipelines.Config{
			tracesP1: {
				Receivers:  []component.ID{nopRecvID},
				Processors: []component.ID{sharedProcID},
				Exporters:  []component.ID{nopExpID},
			},
			tracesP2: {
				Receivers:  []component.ID{nopRecvID},
				Processors: []component.ID{sharedProcID},
				Exporters:  []component.ID{nopExpID},
			},
			metricsP: {
				Receivers:  []component.ID{nopRecvID},
				Processors: []component.ID{sharedProcID},
				Exporters:  []component.ID{nopExpID},
			},
			logsP: {
				Receivers:  []component.ID{nopRecvID},
				Processors: []component.ID{sharedProcID},
				Exporters:  []component.ID{nopExpID},
			},
			profilesP: {
				Receivers:  []component.ID{nopRecvID},
				Processors: []component.ID{sharedProcID},
				Exporters:  []component.ID{nopExpID},
			},
		},
	}

	_, err := Build(context.Background(), set)
	require.NoError(t, err)
	require.Len(t, gotSettings, 5)

	gotPipelineIDs := make([]pipeline.ID, 0, len(gotSettings))
	for _, s := range gotSettings {
		assert.Equal(t, sharedProcID, s.ID)
		gotPipelineIDs = append(gotPipelineIDs, s.PipelineID)
	}
	assert.ElementsMatch(t, []pipeline.ID{tracesP1, tracesP2, metricsP, logsP, profilesP}, gotPipelineIDs)
}
