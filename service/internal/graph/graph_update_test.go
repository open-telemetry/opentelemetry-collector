// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/testdata"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/service/hostcapabilities"
	"go.opentelemetry.io/collector/service/internal/builders"
	"go.opentelemetry.io/collector/service/internal/status"
	"go.opentelemetry.io/collector/service/internal/testcomponents"
	"go.opentelemetry.io/collector/service/pipelines"
)

var (
	procA = component.MustNewIDWithName("exampleprocessor", "a")
	procB = component.MustNewIDWithName("exampleprocessor", "b")
	procC = component.MustNewIDWithName("exampleprocessor", "c")

	tracesID = pipeline.NewID(pipeline.SignalTraces)
	logsID   = pipeline.NewID(pipeline.SignalLogs)

	testProcessorFactories = map[component.Type]processor.Factory{
		tagProcessorFactory.Type(): tagProcessorFactory,
	}
)

// tagAttribute is the resource attribute that tagProcessor appends its name to.
const tagAttribute = "processors"

// tagProcessor marks the data it handles by appending its component name to
// the tagAttribute resource attribute, so tests can tell which processors
// modified the data and in what order.
type tagProcessor struct {
	tag               string
	nextTraces        consumer.Traces
	nextMetrics       consumer.Metrics
	nextLogs          consumer.Logs
	started, stopped  bool
	startSeq, stopSeq int64
}

func (p *tagProcessor) Start(context.Context, component.Host) error {
	p.started = true
	p.startSeq = lifecycleSeq.Add(1)
	return nil
}

func (p *tagProcessor) Shutdown(context.Context) error {
	p.stopped = true
	p.stopSeq = lifecycleSeq.Add(1)
	return nil
}
func (p *tagProcessor) Started() bool { return p.started }
func (p *tagProcessor) Stopped() bool { return p.stopped }
func (*tagProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: true}
}

func appendTag(attrs pcommon.Map, tag string) {
	if v, ok := attrs.Get(tagAttribute); ok {
		v.Slice().AppendEmpty().SetStr(tag)
		return
	}
	attrs.PutEmptySlice(tagAttribute).AppendEmpty().SetStr(tag)
}

func (p *tagProcessor) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	for _, rs := range td.ResourceSpans().All() {
		appendTag(rs.Resource().Attributes(), p.tag)
	}
	return p.nextTraces.ConsumeTraces(ctx, td)
}

func (p *tagProcessor) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	for _, rm := range md.ResourceMetrics().All() {
		appendTag(rm.Resource().Attributes(), p.tag)
	}
	return p.nextMetrics.ConsumeMetrics(ctx, md)
}

func (p *tagProcessor) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	for _, rl := range ld.ResourceLogs().All() {
		appendTag(rl.Resource().Attributes(), p.tag)
	}
	return p.nextLogs.ConsumeLogs(ctx, ld)
}

var tagProcessorFactory = processor.NewFactory(testcomponents.ExampleProcessorFactory.Type(),
	func() component.Config { return &struct{ _ int }{} },
	processor.WithTraces(func(_ context.Context, set processor.Settings, _ component.Config, next consumer.Traces) (processor.Traces, error) {
		return &tagProcessor{tag: set.ID.Name(), nextTraces: next}, nil
	}, component.StabilityLevelDevelopment),
	processor.WithMetrics(func(_ context.Context, set processor.Settings, _ component.Config, next consumer.Metrics) (processor.Metrics, error) {
		return &tagProcessor{tag: set.ID.Name(), nextMetrics: next}, nil
	}, component.StabilityLevelDevelopment),
	processor.WithLogs(func(_ context.Context, set processor.Settings, _ component.Config, next consumer.Logs) (processor.Logs, error) {
		return &tagProcessor{tag: set.ID.Name(), nextLogs: next}, nil
	}, component.StabilityLevelDevelopment),
)

// lifecycleSeq orders the Start and Shutdown calls of the test components, so
// tests can check the order in which a reload restarts them.
var lifecycleSeq atomic.Int64

// testReceiver is a distinct instance per build, so tests can tell whether it was rebuilt.
type testReceiver struct {
	starts, stops int
	startSeq      int64
	stopSeq       int64
	traces        consumer.Traces
	logs          consumer.Logs
}

func (r *testReceiver) Start(context.Context, component.Host) error {
	r.starts++
	r.startSeq = lifecycleSeq.Add(1)
	return nil
}

func (r *testReceiver) Shutdown(context.Context) error {
	r.stops++
	r.stopSeq = lifecycleSeq.Add(1)
	return nil
}

var (
	testReceiverType               = component.MustNewType("testreceiver")
	processorTestReceiverFactories = map[component.Type]receiver.Factory{
		testReceiverType: receiver.NewFactory(testReceiverType,
			func() component.Config { return &struct{ _ int }{} },
			receiver.WithTraces(func(_ context.Context, _ receiver.Settings, _ component.Config, next consumer.Traces) (receiver.Traces, error) {
				return &testReceiver{traces: next}, nil
			}, component.StabilityLevelDevelopment),
			receiver.WithLogs(func(_ context.Context, _ receiver.Settings, _ component.Config, next consumer.Logs) (receiver.Logs, error) {
				return &testReceiver{logs: next}, nil
			}, component.StabilityLevelDevelopment),
		),
	}
	testReceiverID  = component.NewID(testReceiverType)
	testReceiverID2 = component.NewIDWithName(testReceiverType, "2")
)

func testProcessorCfgs() map[component.ID]component.Config {
	cfgs := map[component.ID]component.Config{}
	for _, id := range []component.ID{procA, procB, procC} {
		cfgs[id] = tagProcessorFactory.CreateDefaultConfig()
	}
	return cfgs
}

func testReceiverCfgs() map[component.ID]component.Config {
	return map[component.ID]component.Config{
		testReceiverID:  processorTestReceiverFactories[testReceiverType].CreateDefaultConfig(),
		testReceiverID2: processorTestReceiverFactories[testReceiverType].CreateDefaultConfig(),
	}
}

func processorTestPipelines(traces, logs []component.ID) pipelines.Config {
	cfg := pipelines.Config{
		tracesID: {
			Receivers:  []component.ID{testReceiverID},
			Processors: traces,
			Exporters:  []component.ID{component.MustNewID("exampleexporter")},
		},
	}
	if logs != nil {
		cfg[logsID] = &pipelines.PipelineConfig{
			Receivers:  []component.ID{testReceiverID},
			Processors: logs,
			Exporters:  []component.ID{component.MustNewID("exampleexporter")},
		}
	}
	return cfg
}

func buildProcessorTestGraph(t *testing.T, pipelineCfgs pipelines.Config, connCfgs map[component.ID]component.Config) (*Graph, *Host, Settings) {
	t.Helper()
	return buildProcessorTestGraphWith(t, pipelineCfgs, connCfgs, builders.NewProcessor(testProcessorCfgs(), testProcessorFactories))
}

func buildProcessorTestGraphWith(t *testing.T, pipelineCfgs pipelines.Config, connCfgs map[component.ID]component.Config, procBuilder *builders.ProcessorBuilder) (*Graph, *Host, Settings) {
	t.Helper()
	expBuilder := builders.NewExporter(
		map[component.ID]component.Config{
			component.MustNewID("exampleexporter"): testcomponents.ExampleExporterFactory.CreateDefaultConfig(),
		},
		map[component.Type]exporter.Factory{testcomponents.ExampleExporterFactory.Type(): testcomponents.ExampleExporterFactory},
	)
	return buildTestGraph(t, pipelineCfgs, connCfgs, builders.NewReceiver(testReceiverCfgs(), processorTestReceiverFactories), procBuilder, expBuilder)
}

func buildTestGraph(t *testing.T, pipelineCfgs pipelines.Config, connCfgs map[component.ID]component.Config, recvBuilder *builders.ReceiverBuilder, procBuilder *builders.ProcessorBuilder, expBuilder *builders.ExporterBuilder) (*Graph, *Host, Settings) {
	t.Helper()
	connFactories := map[component.Type]connector.Factory{}
	if len(connCfgs) > 0 {
		connFactories[testcomponents.ExampleConnectorFactory.Type()] = testcomponents.ExampleConnectorFactory
	}
	set := Settings{
		Telemetry:        componenttest.NewNopTelemetrySettings(),
		BuildInfo:        component.NewDefaultBuildInfo(),
		ReceiverBuilder:  recvBuilder,
		ProcessorBuilder: procBuilder,
		ExporterBuilder:  expBuilder,
		ConnectorBuilder: builders.NewConnector(connCfgs, connFactories),
		PipelineConfigs:  pipelineCfgs,
	}
	pg, err := Build(context.Background(), set)
	require.NoError(t, err)
	host := &Host{
		Receivers:  set.ReceiverBuilder,
		Processors: set.ProcessorBuilder,
		Exporters:  set.ExporterBuilder,
		Reporter: status.NewReporter(
			func(*componentstatus.InstanceID, *componentstatus.Event) {},
			func(error) {},
		),
	}
	host.Pipelines = pg
	require.NoError(t, pg.StartAll(context.Background(), host))
	t.Cleanup(func() { _ = pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()) })
	return pg, host, set
}

func processorComponents(pg *Graph, pid pipeline.ID) []*tagProcessor {
	var out []*tagProcessor
	for _, n := range pg.pipelines[pid].processors {
		out = append(out, n.(*processorNode).Component.(*tagProcessor))
	}
	return out
}

func receiverComponent(pg *Graph, pid pipeline.ID) *testReceiver {
	for _, n := range pg.pipelines[pid].receivers {
		return n.(*receiverNode).Component.(*testReceiver)
	}
	return nil
}

// processedBy sends traces through the given receiver consumer and returns the
// names of the processors that modified the data that reached the exporter, in
// order. It is empty when no processor touched the data.
func processedBy(t *testing.T, pg *Graph, c consumer.Traces) []string {
	t.Helper()
	exp := exporterComponent(pg)
	before := len(exp.Traces)
	require.NoError(t, c.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	require.Len(t, exp.Traces, before+1)

	v, ok := exp.Traces[before].ResourceSpans().At(0).Resource().Attributes().Get(tagAttribute)
	if !ok {
		return nil
	}
	var names []string
	for _, e := range v.Slice().All() {
		names = append(names, e.Str())
	}
	return names
}

// processorNames returns the names of the given processor IDs.
func processorNames(ids ...component.ID) []string {
	var names []string
	for _, id := range ids {
		names = append(names, id.Name())
	}
	return names
}

func exporterComponent(pg *Graph) *testcomponents.ExampleExporter {
	for _, e := range pg.GetExporters()[pipeline.SignalTraces] {
		return e.(*testcomponents.ExampleExporter)
	}
	return nil
}

func updateProcessors(t *testing.T, pg *Graph, host *Host, set Settings, newPipelines pipelines.Config, changed ...component.ID) (bool, error) {
	t.Helper()
	changedSet := map[component.ID]bool{}
	for _, id := range changed {
		changedSet[id] = true
	}
	set.PipelineConfigs = newPipelines
	return pg.Update(context.Background(), set, UpdateRequest{
		ChangedProcessors:  changedSet,
		NewProcessorCfgs:   testProcessorCfgs(),
		ProcessorFactories: testProcessorFactories,
		NewReceiverCfgs:    testReceiverCfgs(),
		ReceiverFactories:  processorTestReceiverFactories,
	}, host)
}

func TestUpdate_ProcessorsNilHost(t *testing.T) {
	pg := &Graph{}
	applied, err := pg.Update(context.Background(), Settings{}, UpdateRequest{}, nil)
	require.EqualError(t, err, "host cannot be nil")
	assert.False(t, applied)
}

func TestUpdate_ProcessorsNoChange(t *testing.T) {
	cfg := processorTestPipelines([]component.ID{procA}, nil)
	pg, host, set := buildProcessorTestGraph(t, cfg, nil)
	before := processorComponents(pg, tracesID)
	rcvr := receiverComponent(pg, tracesID)

	// A changed processor that no pipeline uses affects nothing.
	applied, err := updateProcessors(t, pg, host, set, cfg, procC)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Same(t, before[0], processorComponents(pg, tracesID)[0])
	assert.Same(t, rcvr, receiverComponent(pg, tracesID))
	assert.Zero(t, rcvr.stops)
}

func TestUpdate_ProcessorsConfigChange(t *testing.T) {
	cfg := processorTestPipelines([]component.ID{procA, procB}, []component.ID{procC})
	pg, host, set := buildProcessorTestGraph(t, cfg, nil)

	tracesProcs := processorComponents(pg, tracesID)
	tracesRcvr := receiverComponent(pg, tracesID)
	logsProcs := processorComponents(pg, logsID)
	logsRcvr := receiverComponent(pg, logsID)
	exp := exporterComponent(pg)
	expStoppedBefore := exp.Stopped()

	// Changing the last processor rebuilds all processors in the pipeline.
	applied, err := updateProcessors(t, pg, host, set, cfg, procB)
	require.NoError(t, err)
	assert.True(t, applied)

	newProcs := processorComponents(pg, tracesID)
	require.Len(t, newProcs, 2)
	for i := range newProcs {
		assert.NotSame(t, tracesProcs[i], newProcs[i])
		assert.True(t, tracesProcs[i].Stopped())
		assert.True(t, newProcs[i].Started())
	}
	assert.NotSame(t, tracesRcvr, receiverComponent(pg, tracesID))
	assert.Equal(t, 1, tracesRcvr.stops)
	assert.Equal(t, 1, receiverComponent(pg, tracesID).starts)

	// The logs receiver has the same ID, so it may share an instance and is
	// restarted too. The logs processors and the exporter keep running.
	assert.NotSame(t, logsRcvr, receiverComponent(pg, logsID))
	assert.Equal(t, 1, logsRcvr.stops)
	assert.Same(t, logsProcs[0], processorComponents(pg, logsID)[0])
	assert.False(t, logsProcs[0].Stopped())
	assert.Equal(t, expStoppedBefore, exp.Stopped())

	// Data flows through the rebuilt pipeline and is modified by both processors.
	assert.Equal(t, processorNames(procA, procB), processedBy(t, pg, receiverComponent(pg, tracesID).traces))
}

func TestUpdate_ProcessorsKeepsUnchangedDownstreamProcessors(t *testing.T) {
	cfg := processorTestPipelines([]component.ID{procA, procB}, nil)
	pg, host, set := buildProcessorTestGraph(t, cfg, nil)
	before := processorComponents(pg, tracesID)

	// The unchanged trailing processor keeps running.
	applied, err := updateProcessors(t, pg, host, set, cfg, procA)
	require.NoError(t, err)
	assert.True(t, applied)

	after := processorComponents(pg, tracesID)
	assert.NotSame(t, before[0], after[0])
	assert.True(t, before[0].Stopped())
	assert.Same(t, before[1], after[1])
	assert.False(t, before[1].Stopped())

	// The new first processor and the kept second one both modify the data.
	assert.Equal(t, processorNames(procA, procB), processedBy(t, pg, receiverComponent(pg, tracesID).traces))
}

func TestUpdate_ProcessorsListChanges(t *testing.T) {
	tests := []struct {
		name      string
		oldProcs  []component.ID
		newProcs  []component.ID
		wantKept  int // number of trailing processors expected to be reused
		wantCount int
	}{
		{"add_first", []component.ID{procB}, []component.ID{procA, procB}, 1, 2},
		{"add_last", []component.ID{procA}, []component.ID{procA, procB}, 0, 2},
		{"remove_first", []component.ID{procA, procB}, []component.ID{procB}, 1, 1},
		{"remove_last", []component.ID{procA, procB}, []component.ID{procA}, 0, 1},
		{"remove_all", []component.ID{procA}, nil, 0, 0},
		{"add_to_empty", nil, []component.ID{procA}, 0, 1},
		{"reorder", []component.ID{procA, procB}, []component.ID{procB, procA}, 0, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pg, host, set := buildProcessorTestGraph(t, processorTestPipelines(tt.oldProcs, nil), nil)
			before := processorComponents(pg, tracesID)

			applied, err := updateProcessors(t, pg, host, set, processorTestPipelines(tt.newProcs, nil))
			require.NoError(t, err)
			assert.True(t, applied)

			after := processorComponents(pg, tracesID)
			require.Len(t, after, tt.wantCount)
			for i := 1; i <= tt.wantKept; i++ {
				assert.Same(t, before[len(before)-i], after[len(after)-i])
			}
			for i := 0; i < len(after)-tt.wantKept; i++ {
				assert.True(t, after[i].Started())
			}

			// The data is modified by exactly the processors on the new list, in order.
			assert.Equal(t, processorNames(tt.newProcs...), processedBy(t, pg, receiverComponent(pg, tracesID).traces))
		})
	}
}

func TestUpdate_ProcessorsRequiresFullReload(t *testing.T) {
	t.Run("pipeline_set_changed", func(t *testing.T) {
		cfg := processorTestPipelines([]component.ID{procA}, nil)
		pg, host, set := buildProcessorTestGraph(t, cfg, nil)
		rcvr := receiverComponent(pg, tracesID)

		applied, err := updateProcessors(t, pg, host, set, processorTestPipelines([]component.ID{procA}, []component.ID{procA}), procA)
		require.NoError(t, err)
		assert.False(t, applied)
		assert.Zero(t, rcvr.stops, "graph must not be modified")
	})

	t.Run("fed_by_connector", func(t *testing.T) {
		connID := component.MustNewID("exampleconnector")
		in := pipeline.NewIDWithName(pipeline.SignalTraces, "in")
		out := pipeline.NewIDWithName(pipeline.SignalTraces, "out")
		mk := func(outProcs []component.ID) pipelines.Config {
			return pipelines.Config{
				in:  {Receivers: []component.ID{testReceiverID}, Exporters: []component.ID{connID}},
				out: {Receivers: []component.ID{connID}, Processors: outProcs, Exporters: []component.ID{component.MustNewID("exampleexporter")}},
			}
		}
		connCfgs := map[component.ID]component.Config{connID: testcomponents.ExampleConnectorFactory.CreateDefaultConfig()}
		pg, host, set := buildProcessorTestGraph(t, mk([]component.ID{procA}), connCfgs)
		rcvr := receiverComponent(pg, in)

		applied, err := updateProcessors(t, pg, host, set, mk([]component.ID{procB}))
		require.NoError(t, err)
		assert.False(t, applied)
		assert.Zero(t, rcvr.stops, "graph must not be modified")

		// The pipeline feeding the connector can reload its own processors.
		withIn := func(inProc component.ID) pipelines.Config {
			return pipelines.Config{
				in:  {Receivers: []component.ID{testReceiverID}, Processors: []component.ID{inProc}, Exporters: []component.ID{connID}},
				out: mk([]component.ID{procA})[out],
			}
		}

		// Unless it uses a processor ID that the connector-fed pipeline also
		// uses, which would have to be replaced there too.
		applied, err = updateProcessors(t, pg, host, set, withIn(procA))
		require.NoError(t, err)
		assert.False(t, applied)
		assert.Zero(t, rcvr.stops, "graph must not be modified")

		applied, err = updateProcessors(t, pg, host, set, withIn(procC))
		require.NoError(t, err)
		assert.True(t, applied)
		assert.Equal(t, 1, rcvr.stops)
	})
}

func TestUpdate_ProcessorsBuildFailure(t *testing.T) {
	cfg := processorTestPipelines([]component.ID{procA}, nil)
	pg, host, set := buildProcessorTestGraph(t, cfg, nil)

	set.PipelineConfigs = processorTestPipelines([]component.ID{procA}, nil)
	// A missing factory fails the build.
	applied, err := pg.Update(context.Background(), set, UpdateRequest{
		ChangedProcessors:  map[component.ID]bool{procA: true},
		NewProcessorCfgs:   testProcessorCfgs(),
		ProcessorFactories: map[component.Type]processor.Factory{},
		NewReceiverCfgs:    testReceiverCfgs(),
		ReceiverFactories:  processorTestReceiverFactories,
	}, host)
	require.Error(t, err)
	assert.True(t, applied, "the graph was modified, so the caller must not reuse it")

	// Shutdown skips nodes without a component.
	require.NotPanics(t, func() {
		_ = pg.ShutdownAll(context.Background(), status.NewNopStatusReporter())
	})
}

func receiverNodeFor(t *testing.T, pg *Graph, pid pipeline.ID, id component.ID) *testReceiver {
	t.Helper()
	for _, n := range pg.pipelines[pid].receivers {
		if rn, ok := n.(*receiverNode); ok && rn.componentID == id {
			return rn.Component.(*testReceiver)
		}
	}
	require.Failf(t, "receiver not found", "%s in %s", id, pid)
	return nil
}

func TestUpdate_ReceiversAndProcessorsTogether(t *testing.T) {
	mk := func(tracesRecv, tracesProcs []component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID: {
				Receivers:  tracesRecv,
				Processors: tracesProcs,
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			logsID: {
				Receivers:  []component.ID{testReceiverID2},
				Processors: []component.ID{procC},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}
	}
	update := func(pg *Graph, host *Host, set Settings, cfg pipelines.Config, changedRecv, changedProc []component.ID) (bool, error) {
		set.PipelineConfigs = cfg
		req := UpdateRequest{
			ChangedReceivers:   map[component.ID]bool{},
			ChangedProcessors:  map[component.ID]bool{},
			NewReceiverCfgs:    testReceiverCfgs(),
			ReceiverFactories:  processorTestReceiverFactories,
			NewProcessorCfgs:   testProcessorCfgs(),
			ProcessorFactories: testProcessorFactories,
		}
		for _, id := range changedRecv {
			req.ChangedReceivers[id] = true
		}
		for _, id := range changedProc {
			req.ChangedProcessors[id] = true
		}
		return pg.Update(context.Background(), set, req, host)
	}

	t.Run("changes_in_different_pipelines", func(t *testing.T) {
		cfg := mk([]component.ID{testReceiverID}, []component.ID{procA})
		pg, host, set := buildProcessorTestGraph(t, cfg, nil)
		tracesRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
		logsRcvr := receiverNodeFor(t, pg, logsID, testReceiverID2)
		tracesProc := processorComponents(pg, tracesID)[0]
		logsProc := processorComponents(pg, logsID)[0]

		// Processor change in traces, receiver change in logs.
		applied, err := update(pg, host, set, cfg, []component.ID{testReceiverID2}, []component.ID{procA})
		require.NoError(t, err)
		assert.True(t, applied)

		// Traces: the processor and its receiver restart once.
		assert.NotSame(t, tracesProc, processorComponents(pg, tracesID)[0])
		assert.Equal(t, 1, tracesRcvr.stops)
		newTracesRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
		assert.NotSame(t, tracesRcvr, newTracesRcvr)
		assert.Equal(t, 1, newTracesRcvr.starts)

		// Logs: only the receiver restarts.
		assert.Equal(t, 1, logsRcvr.stops)
		assert.NotSame(t, logsRcvr, receiverNodeFor(t, pg, logsID, testReceiverID2))
		assert.Same(t, logsProc, processorComponents(pg, logsID)[0])
		assert.False(t, logsProc.Stopped(), "logs processor must not be restarted")
	})

	t.Run("receiver_with_other_id_untouched", func(t *testing.T) {
		cfg := mk([]component.ID{testReceiverID}, []component.ID{procA})
		pg, host, set := buildProcessorTestGraph(t, cfg, nil)
		logsRcvr := receiverNodeFor(t, pg, logsID, testReceiverID2)

		applied, err := update(pg, host, set, cfg, nil, []component.ID{procA})
		require.NoError(t, err)
		assert.True(t, applied)

		assert.Zero(t, logsRcvr.stops)
		assert.Same(t, logsRcvr, receiverNodeFor(t, pg, logsID, testReceiverID2))
	})

	t.Run("same_receiver_changes_with_its_pipeline_processor", func(t *testing.T) {
		cfg := mk([]component.ID{testReceiverID}, []component.ID{procA})
		pg, host, set := buildProcessorTestGraph(t, cfg, nil)
		oldRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)

		applied, err := update(pg, host, set, cfg, []component.ID{testReceiverID}, []component.ID{procA})
		require.NoError(t, err)
		assert.True(t, applied)

		// The receiver is restarted once, not once per reason.
		assert.Equal(t, 1, oldRcvr.stops)
		newRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
		assert.NotSame(t, oldRcvr, newRcvr)
		assert.Equal(t, 1, newRcvr.starts)
		assert.Equal(t, 0, newRcvr.stops)

		assert.Equal(t, processorNames(procA), processedBy(t, pg, newRcvr.traces))
	})

	t.Run("receiver_added_and_processor_replaced", func(t *testing.T) {
		pg, host, set := buildProcessorTestGraph(t, mk([]component.ID{testReceiverID}, []component.ID{procA}), nil)
		oldRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)

		newCfg := mk([]component.ID{testReceiverID, testReceiverID2}, []component.ID{procB})
		applied, err := update(pg, host, set, newCfg, nil, nil)
		require.NoError(t, err)
		assert.True(t, applied)

		// The existing receiver feeds a rebuilt pipeline, so it restarts.
		assert.Equal(t, 1, oldRcvr.stops)
		assert.Equal(t, 1, receiverNodeFor(t, pg, tracesID, testReceiverID).starts)
		assert.Equal(t, 1, receiverNodeFor(t, pg, tracesID, testReceiverID2).starts)
		assert.Len(t, processorComponents(pg, tracesID), 1)
		assert.True(t, processorComponents(pg, tracesID)[0].Started())

		// Both receivers feed the replaced processor, not the old one.
		assert.Equal(t, processorNames(procB), processedBy(t, pg, receiverNodeFor(t, pg, tracesID, testReceiverID2).traces))
		assert.Equal(t, processorNames(procB), processedBy(t, pg, receiverNodeFor(t, pg, tracesID, testReceiverID).traces))
	})

	t.Run("receiver_removed_from_affected_pipeline", func(t *testing.T) {
		pg, host, set := buildProcessorTestGraph(t, mk([]component.ID{testReceiverID, testReceiverID2}, []component.ID{procA}), nil)
		removed := receiverNodeFor(t, pg, tracesID, testReceiverID2)
		kept := receiverNodeFor(t, pg, tracesID, testReceiverID)

		applied, err := update(pg, host, set, mk([]component.ID{testReceiverID}, []component.ID{procB}), nil, nil)
		require.NoError(t, err)
		assert.True(t, applied)

		assert.Equal(t, 1, removed.stops)
		assert.Equal(t, 1, kept.stops)
		assert.Equal(t, 1, receiverNodeFor(t, pg, tracesID, testReceiverID).starts)
		assert.Len(t, pg.pipelines[tracesID].receivers, 1)
	})
}

// faultyProcessor fails Start or Shutdown on demand.
type faultyProcessor struct {
	consumer.Traces
	startErr, shutdownErr error
}

func (p *faultyProcessor) Start(context.Context, component.Host) error { return p.startErr }
func (p *faultyProcessor) Shutdown(context.Context) error              { return p.shutdownErr }
func (*faultyProcessor) Capabilities() consumer.Capabilities           { return consumer.Capabilities{} }

// faultyProcessorFactories returns factories whose processors fail with the given errors.
func faultyProcessorFactories(startErr, shutdownErr error) map[component.Type]processor.Factory {
	f := processor.NewFactory(testcomponents.ExampleProcessorFactory.Type(),
		func() component.Config { return &struct{ _ int }{} },
		processor.WithTraces(func(_ context.Context, _ processor.Settings, _ component.Config, next consumer.Traces) (processor.Traces, error) {
			return &faultyProcessor{Traces: next, startErr: startErr, shutdownErr: shutdownErr}, nil
		}, component.StabilityLevelDevelopment),
	)
	return map[component.Type]processor.Factory{f.Type(): f}
}

func TestUpdate_ProcessorLifecycleErrors(t *testing.T) {
	cfg := processorTestPipelines([]component.ID{procA}, nil)
	update := func(pg *Graph, host *Host, set Settings, factories map[component.Type]processor.Factory) (bool, error) {
		set.PipelineConfigs = cfg
		return pg.Update(context.Background(), set, UpdateRequest{
			ChangedProcessors:  map[component.ID]bool{procA: true},
			NewProcessorCfgs:   testProcessorCfgs(),
			ProcessorFactories: factories,
			NewReceiverCfgs:    testReceiverCfgs(),
			ReceiverFactories:  processorTestReceiverFactories,
		}, host)
	}

	t.Run("start_fails", func(t *testing.T) {
		pg, host, set := buildProcessorTestGraph(t, cfg, nil)

		applied, err := update(pg, host, set, faultyProcessorFactories(errors.New("start boom"), nil))
		require.ErrorContains(t, err, "failed to start processor")
		assert.True(t, applied)
	})

	t.Run("shutdown_fails", func(t *testing.T) {
		pg, host, set := buildProcessorTestGraph(t, cfg, nil)

		// The first reload installs a processor that fails to shut down.
		factories := faultyProcessorFactories(nil, errors.New("shutdown boom"))
		applied, err := update(pg, host, set, factories)
		require.NoError(t, err)
		require.True(t, applied)

		// The second reload shuts it down.
		recorder := &statusRecorder{Reporter: host.Reporter}
		host.Reporter = recorder
		applied, err = update(pg, host, set, factories)
		require.ErrorContains(t, err, "failed to shutdown processor")
		assert.True(t, applied)
		assert.Zero(t, recorder.removedCount(), "a failed shutdown must leave every instance known to the reporter")
	})
}

func TestUpdate_PipelineMissingFromGraph(t *testing.T) {
	pg, host, set := buildProcessorTestGraph(t, processorTestPipelines([]component.ID{procA}, nil), nil)

	// Same number of pipelines, but a different one.
	set.PipelineConfigs = pipelines.Config{
		logsID: {
			Receivers:  []component.ID{testReceiverID},
			Processors: []component.ID{procA},
			Exporters:  []component.ID{component.MustNewID("exampleexporter")},
		},
	}
	applied, err := pg.Update(context.Background(), set, UpdateRequest{}, host)
	require.NoError(t, err)
	assert.False(t, applied)
}

// A processor change restarts the receivers of its pipeline. A receiver that
// shares one instance across signals must then be rebuilt for every signal.
func TestUpdate_ProcessorChangeRebuildsSharedReceiverForAllSignals(t *testing.T) {
	var instances []*sharedReceiver
	factories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	rcvrCfgs := map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v1"}}

	pg, host, set := receiverTestGraph(t, rcvrCfgs, factories, sharedReceiverPipelines(sharedID, nil))
	require.Len(t, instances, 1)

	// Only the traces pipeline loses its processor.
	updated := sharedReceiverPipelines(sharedID, nil)
	updated[pipeline.NewID(pipeline.SignalTraces)].Processors = nil
	set.PipelineConfigs = updated
	applied, err := pg.Update(context.Background(), set, UpdateRequest{
		NewReceiverCfgs:   rcvrCfgs,
		ReceiverFactories: factories,
		NewProcessorCfgs: map[component.ID]component.Config{
			component.MustNewID("exampleprocessor"): testcomponents.ExampleProcessorFactory.CreateDefaultConfig(),
		},
		ProcessorFactories: testProcessorFactories,
	}, host)
	require.NoError(t, err)
	require.True(t, applied)

	// Both signals run on one new instance, built for both signals before it started.
	require.Len(t, instances, 2)
	assert.EqualValues(t, 1, instances[0].stopped.Load())
	rebuilt := instances[1]
	assert.EqualValues(t, 1, rebuilt.started.Load())
	assert.Equal(t, 2, rebuilt.signalsAtStart)
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, sharedID))
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, sharedID))

	require.NoError(t, rebuilt.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	require.NoError(t, rebuilt.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(1)))
	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
}

// sharedProcessorConfig is the key under which the shared processor factory
// keeps one backend for every pipeline, the way a processor built on
// internal/sharedcomponent shares one backend between the pipelines that use it.
type sharedProcessorConfig struct{ id string }

// sharedProcessorBackend starts and stops once, however many pipeline
// processors call Start and Shutdown, and is dropped from the registry when it
// is stopped, like internal/sharedcomponent.
type sharedProcessorBackend struct {
	startOnce, stopOnce sync.Once
	started, stopped    atomic.Bool
	onShutdown          func()
}

func (b *sharedProcessorBackend) start() { b.startOnce.Do(func() { b.started.Store(true) }) }
func (b *sharedProcessorBackend) stop() {
	b.stopOnce.Do(func() {
		b.stopped.Store(true)
		b.onShutdown()
	})
}

// sharedProcessor is the per-pipeline processor over a shared backend. It
// rejects data once the backend is stopped.
type sharedProcessor struct {
	backend    *sharedProcessorBackend
	nextTraces consumer.Traces
	nextLogs   consumer.Logs
}

func (p *sharedProcessor) Start(context.Context, component.Host) error {
	p.backend.start()
	return nil
}

func (p *sharedProcessor) Shutdown(context.Context) error {
	p.backend.stop()
	return nil
}

func (*sharedProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: true}
}

func (p *sharedProcessor) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	if p.backend.stopped.Load() {
		return errors.New("shared processor is stopped")
	}
	for _, rs := range td.ResourceSpans().All() {
		appendTag(rs.Resource().Attributes(), sharedProcessorTag)
	}
	return p.nextTraces.ConsumeTraces(ctx, td)
}

func (p *sharedProcessor) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	if p.backend.stopped.Load() {
		return errors.New("shared processor is stopped")
	}
	for _, rl := range ld.ResourceLogs().All() {
		appendTag(rl.Resource().Attributes(), sharedProcessorTag)
	}
	return p.nextLogs.ConsumeLogs(ctx, ld)
}

const sharedProcessorTag = "shared"

var sharedProcessorType = component.MustNewType("sharedprocessor")

// newSharedProcessorFactory returns a processor factory that hands one backend
// per config to every pipeline, and records every backend it created.
func newSharedProcessorFactory(backends *[]*sharedProcessorBackend) processor.Factory {
	registry := map[*sharedProcessorConfig]*sharedProcessorBackend{}
	loadOrStore := func(cfg component.Config) *sharedProcessorBackend {
		key := cfg.(*sharedProcessorConfig)
		if b, ok := registry[key]; ok {
			return b
		}
		b := &sharedProcessorBackend{onShutdown: func() { delete(registry, key) }}
		registry[key] = b
		*backends = append(*backends, b)
		return b
	}
	return processor.NewFactory(sharedProcessorType,
		func() component.Config { return &sharedProcessorConfig{} },
		processor.WithTraces(func(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Traces) (processor.Traces, error) {
			return &sharedProcessor{backend: loadOrStore(cfg), nextTraces: next}, nil
		}, component.StabilityLevelDevelopment),
		processor.WithLogs(func(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Logs) (processor.Logs, error) {
			return &sharedProcessor{backend: loadOrStore(cfg), nextLogs: next}, nil
		}, component.StabilityLevelDevelopment),
	)
}

// logsProcessedBy is processedBy for logs.
func logsProcessedBy(t *testing.T, pg *Graph) ([]string, error) {
	t.Helper()
	var exp *testcomponents.ExampleExporter
	for _, e := range pg.GetExporters()[pipeline.SignalLogs] {
		exp = e.(*testcomponents.ExampleExporter)
	}
	before := len(exp.Logs)
	if err := receiverComponent(pg, logsID).logs.ConsumeLogs(context.Background(), testdata.GenerateLogs(1)); err != nil {
		return nil, err
	}
	require.Len(t, exp.Logs, before+1)

	v, ok := exp.Logs[before].ResourceLogs().At(0).Resource().Attributes().Get(tagAttribute)
	if !ok {
		return nil, nil
	}
	var names []string
	for _, e := range v.Slice().All() {
		names = append(names, e.Str())
	}
	return names, nil
}

// A processor can share one backend across pipelines of different signals.
// Replacing it in one pipeline stops that backend for all of them, so the
// other pipelines must replace it too.
func TestUpdate_ProcessorSharingBackendAcrossSignals(t *testing.T) {
	sharedID := component.MustNewID("sharedprocessor")
	build := func(t *testing.T) (*Graph, *Host, Settings, *[]*sharedProcessorBackend, map[component.Type]processor.Factory) {
		var backends []*sharedProcessorBackend
		factories := map[component.Type]processor.Factory{
			sharedProcessorType:        newSharedProcessorFactory(&backends),
			tagProcessorFactory.Type(): tagProcessorFactory,
		}
		cfgs := testProcessorCfgs()
		cfgs[sharedID] = &sharedProcessorConfig{id: "v1"}
		cfg := pipelines.Config{
			tracesID: {
				Receivers:  []component.ID{testReceiverID},
				Processors: []component.ID{sharedID, procB},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			logsID: {
				Receivers:  []component.ID{testReceiverID},
				Processors: []component.ID{sharedID},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}
		pg, host, set := buildProcessorTestGraphWith(t, cfg, nil, builders.NewProcessor(cfgs, factories))
		require.Len(t, backends, 1, "one backend serves both pipelines")
		return pg, host, set, &backends, factories
	}
	update := func(t *testing.T, pg *Graph, host *Host, set Settings, factories map[component.Type]processor.Factory, cfg pipelines.Config) {
		t.Helper()
		// A reload decodes fresh configs.
		cfgs := testProcessorCfgs()
		cfgs[sharedID] = &sharedProcessorConfig{id: "v2"}
		set.PipelineConfigs = cfg
		applied, err := pg.Update(context.Background(), set, UpdateRequest{
			NewProcessorCfgs:   cfgs,
			ProcessorFactories: factories,
			NewReceiverCfgs:    testReceiverCfgs(),
			ReceiverFactories:  processorTestReceiverFactories,
		}, host)
		require.NoError(t, err)
		require.True(t, applied)
	}
	pipelinesWith := func(traces []component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID: {
				Receivers:  []component.ID{testReceiverID},
				Processors: traces,
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			logsID: {
				Receivers:  []component.ID{testReceiverID},
				Processors: []component.ID{sharedID},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}
	}

	t.Run("replaced_upstream_of_a_changed_processor", func(t *testing.T) {
		pg, host, set, backends, factories := build(t)

		// Only the last processor of traces changes, which replaces the shared
		// processor upstream of it.
		update(t, pg, host, set, factories, pipelinesWith([]component.ID{sharedID, procC}))

		assert.True(t, (*backends)[0].stopped.Load())
		require.Len(t, *backends, 2)
		assert.False(t, (*backends)[1].stopped.Load())

		assert.Equal(t, []string{sharedProcessorTag, "c"}, processedBy(t, pg, receiverComponent(pg, tracesID).traces))
		logs, err := logsProcessedBy(t, pg)
		require.NoError(t, err, "the logs pipeline must not keep the stopped backend")
		assert.Equal(t, []string{sharedProcessorTag}, logs)
	})

	t.Run("removed_from_one_pipeline", func(t *testing.T) {
		pg, host, set, backends, factories := build(t)

		update(t, pg, host, set, factories, pipelinesWith([]component.ID{procB}))

		assert.True(t, (*backends)[0].stopped.Load())
		assert.Equal(t, []string{"b"}, processedBy(t, pg, receiverComponent(pg, tracesID).traces))
		logs, err := logsProcessedBy(t, pg)
		require.NoError(t, err, "the logs pipeline must not keep the stopped backend")
		assert.Equal(t, []string{sharedProcessorTag}, logs)
	})
}

// Processors with the same ID in other pipelines are replaced too, since the
// graph cannot tell whether they share an instance, and so are the processors
// upstream of them.
func TestUpdate_ReplacesProcessorsWithSameIDInOtherPipelines(t *testing.T) {
	pipelinesFor := func(traces, logs []component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID: {
				Receivers:  []component.ID{testReceiverID},
				Processors: traces,
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
			logsID: {
				Receivers:  []component.ID{testReceiverID},
				Processors: logs,
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			},
		}
	}

	t.Run("same_id", func(t *testing.T) {
		pg, host, set := buildProcessorTestGraph(t, pipelinesFor([]component.ID{procA}, []component.ID{procA}), nil)
		oldLogs := processorComponents(pg, logsID)[0]

		applied, err := updateProcessors(t, pg, host, set, pipelinesFor(nil, []component.ID{procA}))
		require.NoError(t, err)
		require.True(t, applied)

		assert.True(t, oldLogs.Stopped())
		assert.NotSame(t, oldLogs, processorComponents(pg, logsID)[0])
		assert.True(t, processorComponents(pg, logsID)[0].Started())
		logs, err := logsProcessedBy(t, pg)
		require.NoError(t, err)
		assert.Equal(t, processorNames(procA), logs)
		assert.Empty(t, processedBy(t, pg, receiverComponent(pg, tracesID).traces))
	})

	t.Run("cascades_upstream_and_to_further_pipelines", func(t *testing.T) {
		// Removing procA from traces replaces procA in logs, and procC upstream
		// of it, which in turn replaces procC in traces/2.
		traces2ID := pipeline.NewIDWithName(pipeline.SignalTraces, "2")
		cfg := func(traces []component.ID) pipelines.Config {
			c := pipelinesFor(traces, []component.ID{procC, procA})
			c[traces2ID] = &pipelines.PipelineConfig{
				Receivers:  []component.ID{testReceiverID},
				Processors: []component.ID{procC},
				Exporters:  []component.ID{component.MustNewID("exampleexporter")},
			}
			return c
		}
		pg, host, set := buildProcessorTestGraph(t, cfg([]component.ID{procA}), nil)
		oldTraces2 := processorComponents(pg, traces2ID)[0]
		oldLogs := processorComponents(pg, logsID)

		applied, err := updateProcessors(t, pg, host, set, cfg(nil))
		require.NoError(t, err)
		require.True(t, applied)

		for _, p := range oldLogs {
			assert.True(t, p.Stopped())
		}
		assert.True(t, oldTraces2.Stopped())
		logs, err := logsProcessedBy(t, pg)
		require.NoError(t, err)
		assert.Equal(t, processorNames(procC, procA), logs)
	})
}

// A partial reload removes from the status reporter the instances of the
// processors it removes or rebuilds, in every pipeline and only after reporting
// them stopped, and keeps the instance of an unchanged trailing processor.
func TestUpdate_ProcessorsRemovesReplacedInstances(t *testing.T) {
	cfg := processorTestPipelines([]component.ID{procA, procB, procC}, []component.ID{procB})
	pg, host, set := buildProcessorTestGraph(t, cfg, nil)
	recorder := &statusRecorder{Reporter: host.Reporter}
	host.Reporter = recorder

	instanceOf := func(pid pipeline.ID, id component.ID) *componentstatus.InstanceID {
		return pg.instanceIDs[newProcessorNode(pid, id).ID()]
	}
	removed := instanceOf(tracesID, procA)
	rebuilt := instanceOf(tracesID, procB)
	rebuiltInLogs := instanceOf(logsID, procB)
	kept := instanceOf(tracesID, procC)
	require.NotNil(t, removed)
	require.NotNil(t, rebuilt)
	require.NotNil(t, rebuiltInLogs)
	require.NotNil(t, kept)

	// Remove procA from traces and change the config of procB, which logs uses too.
	newCfg := processorTestPipelines([]component.ID{procB, procC}, []component.ID{procB})
	applied, err := updateProcessors(t, pg, host, set, newCfg, procB)
	require.NoError(t, err)
	require.True(t, applied)

	assert.Equal(t, stopThenRemove, recorder.history(removed), "the removed processor")
	assert.Equal(t, stopThenRemove, recorder.history(rebuilt), "the old instance of the rebuilt processor")
	assert.Equal(t, stopThenRemove, recorder.history(rebuiltInLogs), "the old instance of the processor rebuilt in the other pipeline")
	assert.Empty(t, recorder.history(kept), "the unchanged trailing processor")
	assert.Equal(t, 5, recorder.removedCount(), "three processors and the receiver of each pipeline")

	assert.NotContains(t, pg.instanceIDs, newProcessorNode(tracesID, procA).ID(), "the removed processor")
	assert.Same(t, kept, instanceOf(tracesID, procC), "the unchanged trailing processor should keep its instance")
	for _, id := range pg.instanceIDs {
		assert.NotContains(t, recorder.history(id), removedEvent, "an instance of the graph must stay known to the reporter")
	}
}

func TestAddSharedProcessorToSecondPipeline(t *testing.T) {
	sharedID := component.MustNewID("sharedprocessor")
	var backends []*sharedProcessorBackend
	factories := map[component.Type]processor.Factory{sharedProcessorType: newSharedProcessorFactory(&backends)}
	exp := []component.ID{component.MustNewID("exampleexporter")}
	mk := func(traces []component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID: {Receivers: []component.ID{testReceiverID}, Processors: traces, Exporters: exp},
			logsID:   {Receivers: []component.ID{testReceiverID}, Processors: []component.ID{sharedID}, Exporters: exp},
		}
	}
	cfgs := map[component.ID]component.Config{sharedID: &sharedProcessorConfig{}}
	pg, host, set := buildProcessorTestGraphWith(t, mk(nil), nil, builders.NewProcessor(cfgs, factories))

	// Unchanged config, freshly decoded as on any reload.
	set.PipelineConfigs = mk([]component.ID{sharedID})
	applied, err := pg.Update(context.Background(), set, UpdateRequest{
		NewProcessorCfgs:   map[component.ID]component.Config{sharedID: &sharedProcessorConfig{}},
		ProcessorFactories: factories,
		NewReceiverCfgs:    testReceiverCfgs(),
		ReceiverFactories:  processorTestReceiverFactories,
	}, host)
	require.NoError(t, err)
	require.True(t, applied)

	live := 0
	for _, b := range backends {
		if !b.stopped.Load() {
			live++
		}
	}
	assert.Equal(t, 1, live, "backends created=%d live=%d", len(backends), live)
}

var (
	testExporterType = component.MustNewType("testexporter")
	expA             = component.NewID(testExporterType)
	expB             = component.NewIDWithName(testExporterType, "b")
	expC             = component.NewIDWithName(testExporterType, "c")

	traces2ID = pipeline.NewIDWithName(pipeline.SignalTraces, "2")
)

type testExporterConfig struct {
	_       int
	mutates bool
}

// testExporter records what happens to it. It starts and stops once however
// many nodes call Start and Shutdown, and rejects data once stopped.
type testExporter struct {
	startOnce, stopOnce sync.Once
	started, stopped    bool
	// stopCalls counts every Shutdown call, to catch components that are shut
	// down twice. startSeq and stopSeq order the first Start and Shutdown.
	stopCalls         int
	startSeq, stopSeq int64
	mutates           bool
	onShutdown        func()
	startErr          error
	shutdownErr       error
	traces            []ptrace.Traces
	metrics           []pmetric.Metrics
	logs              []plog.Logs
}

func (e *testExporter) Start(context.Context, component.Host) error {
	e.startOnce.Do(func() {
		e.started = true
		e.startSeq = lifecycleSeq.Add(1)
	})
	return e.startErr
}

func (e *testExporter) Shutdown(context.Context) error {
	e.stopCalls++
	e.stopOnce.Do(func() {
		e.stopped = true
		e.stopSeq = lifecycleSeq.Add(1)
		if e.onShutdown != nil {
			e.onShutdown()
		}
	})
	return e.shutdownErr
}

func (e *testExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: e.mutates}
}

func (e *testExporter) ConsumeTraces(_ context.Context, td ptrace.Traces) error {
	if e.stopped {
		return errors.New("exporter is stopped")
	}
	if e.mutates {
		for _, rs := range td.ResourceSpans().All() {
			rs.Resource().Attributes().PutBool("mutated", true)
		}
	}
	e.traces = append(e.traces, td)
	return nil
}

func (e *testExporter) ConsumeMetrics(_ context.Context, md pmetric.Metrics) error {
	if e.stopped {
		return errors.New("exporter is stopped")
	}
	e.metrics = append(e.metrics, md)
	return nil
}

func (e *testExporter) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	if e.stopped {
		return errors.New("exporter is stopped")
	}
	e.logs = append(e.logs, ld)
	return nil
}

// exporterEnv creates test exporters and records every instance. With share
// set, an instance is shared by every signal that uses the same config, and
// dropped from the registry when it is stopped, like internal/sharedcomponent.
type exporterEnv struct {
	share       bool
	mutating    map[component.ID]bool
	startErr    error
	shutdownErr error
	instances   []*testExporter
	registry    map[*testExporterConfig]*testExporter
}

func newExporterEnv(share bool) *exporterEnv {
	return &exporterEnv{share: share, registry: map[*testExporterConfig]*testExporter{}}
}

func (e *exporterEnv) create(cfg component.Config) *testExporter {
	key := cfg.(*testExporterConfig)
	if e.share {
		if inst, ok := e.registry[key]; ok {
			return inst
		}
	}
	inst := &testExporter{startErr: e.startErr, shutdownErr: e.shutdownErr, mutates: key.mutates}
	if e.share {
		e.registry[key] = inst
		inst.onShutdown = func() { delete(e.registry, key) }
	}
	e.instances = append(e.instances, inst)
	return inst
}

func (e *exporterEnv) factories() map[component.Type]exporter.Factory {
	f := exporter.NewFactory(testExporterType,
		func() component.Config { return &testExporterConfig{} },
		exporter.WithTraces(func(_ context.Context, _ exporter.Settings, cfg component.Config) (exporter.Traces, error) {
			return e.create(cfg), nil
		}, component.StabilityLevelDevelopment),
		exporter.WithMetrics(func(_ context.Context, _ exporter.Settings, cfg component.Config) (exporter.Metrics, error) {
			return e.create(cfg), nil
		}, component.StabilityLevelDevelopment),
		exporter.WithLogs(func(_ context.Context, _ exporter.Settings, cfg component.Config) (exporter.Logs, error) {
			return e.create(cfg), nil
		}, component.StabilityLevelDevelopment),
	)
	return map[component.Type]exporter.Factory{f.Type(): f}
}

// cfgs returns freshly decoded configs, as a reload does.
func (e *exporterEnv) cfgs() map[component.ID]component.Config {
	return map[component.ID]component.Config{
		expA: &testExporterConfig{mutates: e.mutating[expA]},
		expB: &testExporterConfig{mutates: e.mutating[expB]},
		expC: &testExporterConfig{mutates: e.mutating[expC]},
	}
}

func (e *exporterEnv) build(t *testing.T, cfg pipelines.Config, connCfgs map[component.ID]component.Config) (*Graph, *Host, Settings) {
	t.Helper()
	return buildTestGraph(t, cfg, connCfgs,
		builders.NewReceiver(testReceiverCfgs(), processorTestReceiverFactories),
		builders.NewProcessor(testProcessorCfgs(), testProcessorFactories),
		builders.NewExporter(e.cfgs(), e.factories()))
}

// update reloads the graph to cfg. changed are the exporters whose config changed.
func (e *exporterEnv) update(t *testing.T, pg *Graph, host *Host, set Settings, cfg pipelines.Config, changed ...component.ID) (bool, error) {
	t.Helper()
	changedSet := map[component.ID]bool{}
	for _, id := range changed {
		changedSet[id] = true
	}
	set.PipelineConfigs = cfg
	return pg.Update(context.Background(), set, UpdateRequest{
		NewReceiverCfgs:    testReceiverCfgs(),
		ReceiverFactories:  processorTestReceiverFactories,
		NewProcessorCfgs:   testProcessorCfgs(),
		ProcessorFactories: testProcessorFactories,
		ChangedExporters:   changedSet,
		NewExporterCfgs:    e.cfgs(),
		ExporterFactories:  e.factories(),
	}, host)
}

func pipelineOf(recv component.ID, procs []component.ID, exps ...component.ID) *pipelines.PipelineConfig {
	return &pipelines.PipelineConfig{Receivers: []component.ID{recv}, Processors: procs, Exporters: exps}
}

func exporterInstance(t *testing.T, pg *Graph, pid pipeline.ID, id component.ID) *testExporter {
	t.Helper()
	for _, node := range pg.pipelines[pid].exporters {
		if en, ok := node.(*exporterNode); ok && en.componentID == id {
			return en.Component.(*testExporter)
		}
	}
	require.Failf(t, "exporter not found", "%s in %s", id, pid)
	return nil
}

// sendTraces sends traces into the receiver of a pipeline and returns the
// names of the processors that modified the traces the exporter received.
func sendTraces(t *testing.T, pg *Graph, pid pipeline.ID, recv component.ID, exp *testExporter) []string {
	t.Helper()
	before := len(exp.traces)
	require.NoError(t, receiverNodeFor(t, pg, pid, recv).traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	require.Len(t, exp.traces, before+1)
	v, ok := exp.traces[before].ResourceSpans().At(0).Resource().Attributes().Get(tagAttribute)
	if !ok {
		return nil
	}
	var names []string
	for _, e := range v.Slice().All() {
		names = append(names, e.Str())
	}
	return names
}

func TestUpdate_ExporterConfigChange(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{
		tracesID: pipelineOf(testReceiverID, []component.ID{procA, procB}, expA),
		logsID:   pipelineOf(testReceiverID2, []component.ID{procC}, expB),
	}
	pg, host, set := env.build(t, cfg, nil)
	oldExp := exporterInstance(t, pg, tracesID, expA)
	oldProcs := processorComponents(pg, tracesID)
	oldRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
	logsExp := exporterInstance(t, pg, logsID, expB)
	logsProcs := processorComponents(pg, logsID)
	logsRcvr := receiverNodeFor(t, pg, logsID, testReceiverID2)

	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	require.True(t, applied)

	// The exporter, every processor, and the receiver of its pipeline restart.
	newExp := exporterInstance(t, pg, tracesID, expA)
	assert.NotSame(t, oldExp, newExp)
	assert.True(t, oldExp.stopped)
	assert.True(t, newExp.started)
	for i, p := range processorComponents(pg, tracesID) {
		assert.NotSame(t, oldProcs[i], p)
		assert.True(t, oldProcs[i].Stopped())
		assert.True(t, p.Started())
	}
	assert.Equal(t, 1, oldRcvr.stops)
	assert.Equal(t, 1, receiverNodeFor(t, pg, tracesID, testReceiverID).starts)

	// The other pipeline is untouched.
	assert.Same(t, logsExp, exporterInstance(t, pg, logsID, expB))
	assert.False(t, logsExp.stopped)
	assert.Same(t, logsProcs[0], processorComponents(pg, logsID)[0])
	assert.Zero(t, logsRcvr.stops)

	// Data reaches the new exporter through the new processors, not the old one.
	assert.Equal(t, processorNames(procA, procB), sendTraces(t, pg, tracesID, testReceiverID, newExp))
	assert.Empty(t, oldExp.traces)
}

func TestUpdate_ExporterListChanges(t *testing.T) {
	tests := []struct {
		name     string
		procs    []component.ID
		oldExps  []component.ID
		newExps  []component.ID
		wantKept []component.ID // exporters expected to keep running
	}{
		{"add", []component.ID{procA}, []component.ID{expA}, []component.ID{expA, expB}, []component.ID{expA}},
		{"remove", []component.ID{procA}, []component.ID{expA, expB}, []component.ID{expA}, []component.ID{expA}},
		{"replace", []component.ID{procA}, []component.ID{expA}, []component.ID{expB}, nil},
		{"add_without_processors", nil, []component.ID{expA}, []component.ID{expA, expB}, []component.ID{expA}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newExporterEnv(false)
			pg, host, set := env.build(t, pipelines.Config{tracesID: pipelineOf(testReceiverID, tt.procs, tt.oldExps...)}, nil)
			before := map[component.ID]*testExporter{}
			for _, id := range tt.oldExps {
				before[id] = exporterInstance(t, pg, tracesID, id)
			}
			oldProcs := processorComponents(pg, tracesID)
			oldRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)

			applied, err := env.update(t, pg, host, set, pipelines.Config{tracesID: pipelineOf(testReceiverID, tt.procs, tt.newExps...)})
			require.NoError(t, err)
			require.True(t, applied)

			// The pipeline is rebuilt around the exporters.
			assert.Equal(t, 1, oldRcvr.stops)
			for _, p := range oldProcs {
				assert.True(t, p.Stopped())
			}

			// Exporters kept in the pipeline keep running and are not rebuilt.
			for _, id := range tt.wantKept {
				assert.Same(t, before[id], exporterInstance(t, pg, tracesID, id))
				assert.False(t, before[id].stopped, id.String())
			}
			// Removed exporters are stopped, added ones started.
			for _, id := range tt.oldExps {
				if !slices.Contains(tt.newExps, id) {
					assert.True(t, before[id].stopped, id.String())
				}
			}
			for _, id := range tt.newExps {
				assert.True(t, exporterInstance(t, pg, tracesID, id).started, id.String())
			}

			// The data reaches exactly the exporters on the new list, modified by the processors.
			for _, id := range tt.newExps {
				assert.Equal(t, processorNames(tt.procs...), sendTraces(t, pg, tracesID, testReceiverID, exporterInstance(t, pg, tracesID, id)), id.String())
			}
			for _, id := range tt.oldExps {
				if !slices.Contains(tt.newExps, id) {
					assert.Empty(t, before[id].traces, id.String())
				}
			}
		})
	}
}

func TestUpdate_ExporterSharedByPipelines(t *testing.T) {
	cfg := func(exps2 ...component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID:  pipelineOf(testReceiverID, []component.ID{procA}, expA),
			traces2ID: pipelineOf(testReceiverID2, []component.ID{procB}, exps2...),
		}
	}

	t.Run("config_change_rebuilds_every_pipeline_using_it", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg(expA), nil)
		oldExp := exporterInstance(t, pg, tracesID, expA)
		old1 := processorComponents(pg, tracesID)[0]
		old2 := processorComponents(pg, traces2ID)[0]

		applied, err := env.update(t, pg, host, set, cfg(expA), expA)
		require.NoError(t, err)
		require.True(t, applied)

		newExp := exporterInstance(t, pg, tracesID, expA)
		assert.NotSame(t, oldExp, newExp)
		assert.Same(t, newExp, exporterInstance(t, pg, traces2ID, expA), "one node serves both pipelines")
		assert.True(t, old1.Stopped())
		assert.True(t, old2.Stopped())
		assert.Equal(t, processorNames(procA), sendTraces(t, pg, tracesID, testReceiverID, newExp))
		assert.Equal(t, processorNames(procB), sendTraces(t, pg, traces2ID, testReceiverID2, newExp))
	})

	t.Run("removed_from_one_pipeline_rebuilds_both", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg(expA), nil)
		oldExp := exporterInstance(t, pg, tracesID, expA)
		old2 := processorComponents(pg, traces2ID)[0]

		applied, err := env.update(t, pg, host, set, cfg(expB))
		require.NoError(t, err)
		require.True(t, applied)

		// The exporter changed membership, so it is rebuilt for the pipeline that keeps it.
		assert.True(t, oldExp.stopped)
		assert.NotSame(t, oldExp, exporterInstance(t, pg, tracesID, expA))
		assert.True(t, old2.Stopped())
		assert.Equal(t, processorNames(procA), sendTraces(t, pg, tracesID, testReceiverID, exporterInstance(t, pg, tracesID, expA)))
		assert.Equal(t, processorNames(procB), sendTraces(t, pg, traces2ID, testReceiverID2, exporterInstance(t, pg, traces2ID, expB)))
	})
}

// An exporter can share one instance across signals. Restarting it for one
// signal stops it for all of them, so the other signals must restart it too.
func TestUpdate_ExporterSharedAcrossSignals(t *testing.T) {
	logsWith := func(exps ...component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID: pipelineOf(testReceiverID, nil, expA),
			logsID:   pipelineOf(testReceiverID2, nil, exps...),
		}
	}
	sendBoth := func(t *testing.T, pg *Graph) {
		t.Helper()
		require.NoError(t, receiverNodeFor(t, pg, tracesID, testReceiverID).traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		require.NoError(t, receiverNodeFor(t, pg, logsID, testReceiverID2).logs.ConsumeLogs(context.Background(), testdata.GenerateLogs(1)))
	}

	t.Run("removed_from_one_signal", func(t *testing.T) {
		env := newExporterEnv(true)
		pg, host, set := env.build(t, logsWith(expA), nil)
		shared := exporterInstance(t, pg, tracesID, expA)
		require.Same(t, shared, exporterInstance(t, pg, logsID, expA), "one instance serves both signals")

		// The logs pipeline drops the exporter, which stops the shared instance.
		applied, err := env.update(t, pg, host, set, logsWith(expB))
		require.NoError(t, err)
		require.True(t, applied)

		assert.True(t, shared.stopped)
		rebuilt := exporterInstance(t, pg, tracesID, expA)
		assert.NotSame(t, shared, rebuilt)
		assert.False(t, rebuilt.stopped, "traces must not keep the stopped instance")
		assert.True(t, rebuilt.started)
		sendBoth(t, pg)
		assert.NotEmpty(t, rebuilt.traces)
		assert.NotEmpty(t, exporterInstance(t, pg, logsID, expB).logs)
	})

	t.Run("added_to_another_signal", func(t *testing.T) {
		env := newExporterEnv(true)
		pg, host, set := env.build(t, logsWith(expB), nil)
		old := exporterInstance(t, pg, tracesID, expA)

		// Adding it to logs must not leave a second live instance next to the traces one.
		applied, err := env.update(t, pg, host, set, logsWith(expB, expA))
		require.NoError(t, err)
		require.True(t, applied)

		assert.True(t, old.stopped)
		shared := exporterInstance(t, pg, tracesID, expA)
		assert.Same(t, shared, exporterInstance(t, pg, logsID, expA))
		assert.False(t, shared.stopped)
		assert.True(t, shared.started)
		sendBoth(t, pg)
		assert.NotEmpty(t, shared.traces)
		assert.NotEmpty(t, shared.logs)
	})
}

func TestUpdate_ExporterWithConnector(t *testing.T) {
	connID := component.MustNewID("exampleconnector")
	in := pipeline.NewIDWithName(pipeline.SignalTraces, "in")
	out := pipeline.NewIDWithName(pipeline.SignalTraces, "out")
	connCfgs := map[component.ID]component.Config{connID: testcomponents.ExampleConnectorFactory.CreateDefaultConfig()}
	cfg := func(inExps, outExps []component.ID) pipelines.Config {
		return pipelines.Config{
			in:  pipelineOf(testReceiverID, nil, inExps...),
			out: {Receivers: []component.ID{connID}, Exporters: outExps},
		}
	}

	t.Run("pipeline_exporting_to_a_connector_reloads", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg([]component.ID{expA, connID}, []component.ID{expB}), connCfgs)
		oldOut := exporterInstance(t, pg, out, expB)
		oldIn := exporterInstance(t, pg, in, expA)

		applied, err := env.update(t, pg, host, set, cfg([]component.ID{expA, connID}, []component.ID{expB}), expA)
		require.NoError(t, err)
		require.True(t, applied)

		// The fan-out keeps the connector, so data still flows through it to the next pipeline.
		assert.True(t, oldIn.stopped)
		newIn := exporterInstance(t, pg, in, expA)
		assert.NotSame(t, oldIn, newIn)
		require.NoError(t, receiverNodeFor(t, pg, in, testReceiverID).traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
		assert.Len(t, newIn.traces, 1)
		assert.Same(t, oldOut, exporterInstance(t, pg, out, expB), "the pipeline behind the connector is untouched")
		assert.False(t, oldOut.stopped)
		assert.Len(t, oldOut.traces, 1, "data reached the next pipeline through the connector")
	})

	t.Run("pipeline_fed_by_a_connector_requires_full_reload", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg([]component.ID{connID}, []component.ID{expA}), connCfgs)
		old := exporterInstance(t, pg, out, expA)

		applied, err := env.update(t, pg, host, set, cfg([]component.ID{connID}, []component.ID{expA}), expA)
		require.NoError(t, err)
		assert.False(t, applied)
		assert.False(t, old.stopped, "graph must not be modified")
		assert.Same(t, old, exporterInstance(t, pg, out, expA))
	})

	t.Run("connector_exporters_changing_requires_full_reload", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg([]component.ID{expA, connID}, []component.ID{expB}), connCfgs)
		old := exporterInstance(t, pg, in, expA)

		// Dropping the connector from the exporters is a change the graph cannot apply.
		applied, err := env.update(t, pg, host, set, cfg([]component.ID{expA}, []component.ID{expB}))
		require.NoError(t, err)
		assert.False(t, applied)
		assert.False(t, old.stopped, "graph must not be modified")
	})
}

func TestUpdate_ExporterLifecycleErrors(t *testing.T) {
	cfg := pipelines.Config{tracesID: pipelineOf(testReceiverID, nil, expA)}

	t.Run("shutdown_fails", func(t *testing.T) {
		env := newExporterEnv(false)
		env.shutdownErr = errors.New("shutdown boom")
		pg, host, set := env.build(t, cfg, nil)

		applied, err := env.update(t, pg, host, set, cfg, expA)
		require.ErrorContains(t, err, "failed to shutdown exporter")
		assert.True(t, applied)
	})

	t.Run("shutdown_of_a_removed_exporter_fails", func(t *testing.T) {
		env := newExporterEnv(false)
		env.shutdownErr = errors.New("shutdown boom")
		both := pipelines.Config{tracesID: pipelineOf(testReceiverID, nil, expA, expB)}
		pg, host, set := env.build(t, both, nil)

		applied, err := env.update(t, pg, host, set, cfg)
		require.ErrorContains(t, err, "failed to shutdown exporter")
		assert.True(t, applied)
	})

	t.Run("start_fails", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg, nil)
		env.startErr = errors.New("start boom")

		applied, err := env.update(t, pg, host, set, cfg, expA)
		require.ErrorContains(t, err, "failed to start exporter")
		assert.True(t, applied)
		// The full reload that follows must not trip over the half-built graph.
		require.NotPanics(t, func() { _ = pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()) })
	})

	t.Run("build_fails", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := env.build(t, cfg, nil)

		// No factory for the exporter type.
		set.PipelineConfigs = cfg
		applied, err := pg.Update(context.Background(), set, UpdateRequest{
			NewReceiverCfgs:   testReceiverCfgs(),
			ReceiverFactories: processorTestReceiverFactories,
			ChangedExporters:  map[component.ID]bool{expA: true},
			NewExporterCfgs:   env.cfgs(),
			ExporterFactories: map[component.Type]exporter.Factory{},
		}, host)
		require.ErrorContains(t, err, "failed to build exporter")
		assert.True(t, applied)
		require.NotPanics(t, func() { _ = pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()) })
	})
}

// Replacing the processors of a pipeline because its exporter changed also
// replaces the processors with the same ID in other pipelines.
func TestUpdate_ExporterChangeReplacesSharedProcessorIDs(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{
		tracesID:  pipelineOf(testReceiverID, []component.ID{procA}, expA),
		traces2ID: pipelineOf(testReceiverID2, []component.ID{procA}, expB),
	}
	pg, host, set := env.build(t, cfg, nil)
	old2 := processorComponents(pg, traces2ID)[0]
	exp2 := exporterInstance(t, pg, traces2ID, expB)

	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	require.True(t, applied)

	assert.True(t, old2.Stopped())
	assert.NotSame(t, old2, processorComponents(pg, traces2ID)[0])
	assert.Same(t, exp2, exporterInstance(t, pg, traces2ID, expB), "its exporter keeps running")
	assert.False(t, exp2.stopped)
	assert.Equal(t, processorNames(procA), sendTraces(t, pg, traces2ID, testReceiverID2, exp2))
}

// Receiver, processor and exporter changes in different pipelines are applied
// together, restarting each component once.
func TestUpdate_ReceiverProcessorAndExporterChangesTogether(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{
		tracesID:  pipelineOf(testReceiverID, []component.ID{procA}, expA),
		traces2ID: pipelineOf(testReceiverID2, []component.ID{procB}, expB),
	}
	pg, host, set := env.build(t, cfg, nil)
	oldExpA := exporterInstance(t, pg, tracesID, expA)
	oldExpB := exporterInstance(t, pg, traces2ID, expB)
	oldProcB := processorComponents(pg, traces2ID)[0]

	// The exporter of traces changes; the processor of traces/2 changes.
	set.PipelineConfigs = cfg
	applied, err := pg.Update(context.Background(), set, UpdateRequest{
		NewReceiverCfgs:    testReceiverCfgs(),
		ReceiverFactories:  processorTestReceiverFactories,
		ChangedProcessors:  map[component.ID]bool{procB: true},
		NewProcessorCfgs:   testProcessorCfgs(),
		ProcessorFactories: testProcessorFactories,
		ChangedExporters:   map[component.ID]bool{expA: true},
		NewExporterCfgs:    env.cfgs(),
		ExporterFactories:  env.factories(),
	}, host)
	require.NoError(t, err)
	require.True(t, applied)

	assert.True(t, oldExpA.stopped)
	assert.NotSame(t, oldExpA, exporterInstance(t, pg, tracesID, expA))
	assert.True(t, oldProcB.Stopped())
	assert.Same(t, oldExpB, exporterInstance(t, pg, traces2ID, expB), "the exporter of traces/2 is untouched")
	assert.False(t, oldExpB.stopped)

	assert.Equal(t, processorNames(procA), sendTraces(t, pg, tracesID, testReceiverID, exporterInstance(t, pg, tracesID, expA)))
	assert.Equal(t, processorNames(procB), sendTraces(t, pg, traces2ID, testReceiverID2, oldExpB))
}

// A reload restarts receivers, processors and exporters in dependency order:
// nothing is sending when a component stops, and every component is up before
// the one that feeds it starts.
func TestUpdate_ExporterRestartOrder(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{tracesID: pipelineOf(testReceiverID, []component.ID{procA, procB}, expA)}
	pg, host, set := env.build(t, cfg, nil)
	oldRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
	oldProcs := processorComponents(pg, tracesID)
	oldExp := exporterInstance(t, pg, tracesID, expA)

	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	require.True(t, applied)

	// Stop upstream to downstream.
	assert.Less(t, oldRcvr.stopSeq, oldProcs[0].stopSeq)
	assert.Less(t, oldProcs[0].stopSeq, oldProcs[1].stopSeq)
	assert.Less(t, oldProcs[1].stopSeq, oldExp.stopSeq)

	// Start downstream to upstream.
	newProcs := processorComponents(pg, tracesID)
	newExp := exporterInstance(t, pg, tracesID, expA)
	newRcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
	assert.Less(t, newExp.startSeq, newProcs[1].startSeq)
	assert.Less(t, newProcs[1].startSeq, newProcs[0].startSeq)
	assert.Less(t, newProcs[0].startSeq, newRcvr.startSeq)

	// Everything old stopped before anything new started.
	assert.Less(t, oldExp.stopSeq, newExp.startSeq)
}

// Reloading repeatedly, then shutting down, stops every component exactly once.
func TestUpdate_ExporterReloadsInSequence(t *testing.T) {
	env := newExporterEnv(false)
	procs := []component.ID{procA}
	cfg := func(exps ...component.ID) pipelines.Config {
		return pipelines.Config{tracesID: pipelineOf(testReceiverID, procs, exps...)}
	}
	pg, host, set := env.build(t, cfg(expA), nil)

	steps := []struct {
		name    string
		exps    []component.ID
		changed []component.ID
	}{
		{"change", []component.ID{expA}, []component.ID{expA}},
		{"add", []component.ID{expA, expB}, nil},
		{"remove", []component.ID{expB}, nil},
		{"change_again", []component.ID{expB}, []component.ID{expB}},
		{"replace", []component.ID{expA}, nil},
	}
	for _, step := range steps {
		applied, err := env.update(t, pg, host, set, cfg(step.exps...), step.changed...)
		require.NoError(t, err, step.name)
		require.True(t, applied, step.name)
		for _, id := range step.exps {
			assert.Equal(t, processorNames(procs...), sendTraces(t, pg, tracesID, testReceiverID, exporterInstance(t, pg, tracesID, id)), step.name+" "+id.String())
		}
		assert.Len(t, pg.pipelines[tracesID].exporters, len(step.exps), step.name)
	}

	require.NoError(t, pg.ShutdownAll(context.Background(), status.NewNopStatusReporter()))
	for i, inst := range env.instances {
		assert.True(t, inst.stopped, "instance %d must be stopped", i)
		assert.Equal(t, 1, inst.stopCalls, "instance %d must be shut down exactly once", i)
	}
}

func TestUpdate_ExporterAddedToSecondPipelineOfSameSignal(t *testing.T) {
	env := newExporterEnv(false)
	cfg := func(exps2 ...component.ID) pipelines.Config {
		return pipelines.Config{
			tracesID:  pipelineOf(testReceiverID, []component.ID{procA}, expA),
			traces2ID: pipelineOf(testReceiverID2, []component.ID{procB}, exps2...),
		}
	}
	pg, host, set := env.build(t, cfg(expB), nil)
	oldA := exporterInstance(t, pg, tracesID, expA)
	oldB := exporterInstance(t, pg, traces2ID, expB)

	// expA also joins traces/2: one node now serves both pipelines.
	applied, err := env.update(t, pg, host, set, cfg(expB, expA))
	require.NoError(t, err)
	require.True(t, applied)

	assert.True(t, oldA.stopped)
	newA := exporterInstance(t, pg, tracesID, expA)
	assert.Same(t, newA, exporterInstance(t, pg, traces2ID, expA))
	assert.Same(t, oldB, exporterInstance(t, pg, traces2ID, expB), "the exporter that did not change keeps running")
	assert.False(t, oldB.stopped)

	assert.Equal(t, processorNames(procA), sendTraces(t, pg, tracesID, testReceiverID, newA))
	assert.Equal(t, processorNames(procB), sendTraces(t, pg, traces2ID, testReceiverID2, newA))
	assert.Len(t, oldB.traces, 1, "traces/2 still reaches its other exporter")
}

func TestUpdate_ExporterReorderedIsNoChange(t *testing.T) {
	env := newExporterEnv(false)
	pg, host, set := env.build(t, pipelines.Config{tracesID: pipelineOf(testReceiverID, []component.ID{procA}, expA, expB)}, nil)
	a := exporterInstance(t, pg, tracesID, expA)
	b := exporterInstance(t, pg, tracesID, expB)
	rcvr := receiverNodeFor(t, pg, tracesID, testReceiverID)
	proc := processorComponents(pg, tracesID)[0]

	applied, err := env.update(t, pg, host, set, pipelines.Config{tracesID: pipelineOf(testReceiverID, []component.ID{procA}, expB, expA)})
	require.NoError(t, err)
	require.True(t, applied)

	assert.Same(t, a, exporterInstance(t, pg, tracesID, expA))
	assert.Same(t, b, exporterInstance(t, pg, tracesID, expB))
	assert.False(t, a.stopped)
	assert.False(t, b.stopped)
	assert.Zero(t, rcvr.stops)
	assert.Same(t, proc, processorComponents(pg, tracesID)[0])
}

// A pipeline can export only to a connector. The exporters of such a pipeline
// can be removed and added again.
func TestUpdate_ExporterListWithOnlyConnector(t *testing.T) {
	env := newExporterEnv(false)
	connID := component.MustNewID("exampleconnector")
	in := pipeline.NewIDWithName(pipeline.SignalTraces, "in")
	out := pipeline.NewIDWithName(pipeline.SignalTraces, "out")
	connCfgs := map[component.ID]component.Config{connID: testcomponents.ExampleConnectorFactory.CreateDefaultConfig()}
	cfg := func(inExps ...component.ID) pipelines.Config {
		return pipelines.Config{
			in:  pipelineOf(testReceiverID, nil, inExps...),
			out: {Receivers: []component.ID{connID}, Exporters: []component.ID{expB}},
		}
	}
	pg, host, set := env.build(t, cfg(expA, connID), connCfgs)
	outExp := exporterInstance(t, pg, out, expB)
	oldA := exporterInstance(t, pg, in, expA)

	applied, err := env.update(t, pg, host, set, cfg(connID))
	require.NoError(t, err)
	require.True(t, applied)
	assert.True(t, oldA.stopped)
	assert.Empty(t, pg.pipelines[in].exporters[exporterNodeID(in, expA)], "the exporter is gone from the pipeline")
	require.NoError(t, receiverNodeFor(t, pg, in, testReceiverID).traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	assert.Len(t, outExp.traces, 1, "the connector still delivers to the next pipeline")

	applied, err = env.update(t, pg, host, set, cfg(expA, connID))
	require.NoError(t, err)
	require.True(t, applied)
	newA := exporterInstance(t, pg, in, expA)
	require.NoError(t, receiverNodeFor(t, pg, in, testReceiverID).traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	assert.Len(t, newA.traces, 1)
	assert.Len(t, outExp.traces, 2)
	assert.False(t, outExp.stopped, "the pipeline behind the connector is untouched")
}

func exporterNodeID(pid pipeline.ID, id component.ID) int64 {
	return newExporterNode(pid.Signal(), id).ID()
}

// An exporter shared with a pipeline that is fed by a connector cannot be
// rebuilt, since that pipeline cannot be rebuilt.
func TestUpdate_ExporterSharedWithConnectorFedPipelineRequiresFullReload(t *testing.T) {
	env := newExporterEnv(false)
	connID := component.MustNewID("exampleconnector")
	in := pipeline.NewIDWithName(pipeline.SignalTraces, "in")
	out := pipeline.NewIDWithName(pipeline.SignalTraces, "out")
	connCfgs := map[component.ID]component.Config{connID: testcomponents.ExampleConnectorFactory.CreateDefaultConfig()}
	cfg := pipelines.Config{
		in:  pipelineOf(testReceiverID, nil, expA, connID),
		out: {Receivers: []component.ID{connID}, Exporters: []component.ID{expA}},
	}
	pg, host, set := env.build(t, cfg, connCfgs)
	old := exporterInstance(t, pg, in, expA)
	rcvr := receiverNodeFor(t, pg, in, testReceiverID)

	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.False(t, old.stopped, "graph must not be modified")
	assert.Zero(t, rcvr.stops)
	assert.Same(t, old, exporterInstance(t, pg, out, expA))
}

// An exporter that mutates data changes what the pipeline tells its receivers
// when it is the only kind of exporter, and must never change the data that
// the other exporters see.
func TestUpdate_ExporterCapabilitiesAndDataIsolation(t *testing.T) {
	env := newExporterEnv(false)
	env.mutating = map[component.ID]bool{expB: true}
	cfg := func(exps ...component.ID) pipelines.Config {
		return pipelines.Config{tracesID: pipelineOf(testReceiverID, nil, exps...)}
	}
	mutates := func(pg *Graph) bool {
		return pg.pipelines[tracesID].capabilitiesNode.Capabilities().MutatesData
	}
	pg, host, set := env.build(t, cfg(expA), nil)
	require.False(t, mutates(pg))

	// The fan-out clones the data for the mutating exporter while a read-only
	// one is present, so the pipeline still does not mutate data.
	applied, err := env.update(t, pg, host, set, cfg(expA, expB))
	require.NoError(t, err)
	require.True(t, applied)
	assert.False(t, mutates(pg))
	require.NoError(t, receiverNodeFor(t, pg, tracesID, testReceiverID).traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	readOnly := exporterInstance(t, pg, tracesID, expA)
	require.Len(t, readOnly.traces, 1)
	_, mutated := readOnly.traces[0].ResourceSpans().At(0).Resource().Attributes().Get("mutated")
	assert.False(t, mutated, "the other exporter must not see the mutation")
	mutating := exporterInstance(t, pg, tracesID, expB)
	require.Len(t, mutating.traces, 1)
	_, mutated = mutating.traces[0].ResourceSpans().At(0).Resource().Attributes().Get("mutated")
	assert.True(t, mutated)

	// Only mutating exporters left: the pipeline mutates data.
	applied, err = env.update(t, pg, host, set, cfg(expB))
	require.NoError(t, err)
	require.True(t, applied)
	assert.True(t, mutates(pg), "the pipeline now mutates data")

	// And a read-only exporter again.
	applied, err = env.update(t, pg, host, set, cfg(expA))
	require.NoError(t, err)
	require.True(t, applied)
	assert.False(t, mutates(pg), "the pipeline no longer mutates data")
}

// A receiver that shares one instance across signals must be rebuilt for every
// signal when an exporter change restarts the receivers of one pipeline.
func TestUpdate_ExporterChangeRebuildsSharedReceiverForAllSignals(t *testing.T) {
	env := newExporterEnv(false)
	var instances []*sharedReceiver
	rcvrFactories := map[component.Type]receiver.Factory{sharedReceiverType: newSharedReceiverFactory(&instances)}
	sharedID := component.MustNewID("sharedreceiver")
	rcvrCfgs := func() map[component.ID]component.Config {
		return map[component.ID]component.Config{sharedID: &sharedReceiverConfig{id: "v"}}
	}
	cfg := pipelines.Config{
		tracesID:                               pipelineOf(sharedID, nil, expA),
		pipeline.NewID(pipeline.SignalMetrics): pipelineOf(sharedID, nil, expB),
	}
	pg, host, set := buildTestGraph(t, cfg, nil,
		builders.NewReceiver(rcvrCfgs(), rcvrFactories),
		builders.NewProcessor(testProcessorCfgs(), testProcessorFactories),
		builders.NewExporter(env.cfgs(), env.factories()))
	require.Len(t, instances, 1)
	metricsExp := exporterInstance(t, pg, pipeline.NewID(pipeline.SignalMetrics), expB)

	set.PipelineConfigs = cfg
	applied, err := pg.Update(context.Background(), set, UpdateRequest{
		NewReceiverCfgs:    rcvrCfgs(),
		ReceiverFactories:  rcvrFactories,
		NewProcessorCfgs:   testProcessorCfgs(),
		ProcessorFactories: testProcessorFactories,
		ChangedExporters:   map[component.ID]bool{expA: true},
		NewExporterCfgs:    env.cfgs(),
		ExporterFactories:  env.factories(),
	}, host)
	require.NoError(t, err)
	require.True(t, applied)

	// Only the traces exporter changed, but the receiver serves both signals.
	require.Len(t, instances, 2)
	assert.EqualValues(t, 1, instances[0].stopped.Load())
	rebuilt := instances[1]
	assert.EqualValues(t, 1, rebuilt.started.Load())
	assert.Equal(t, 2, rebuilt.signalsAtStart, "both signals must be built before the shared instance starts")
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalTraces, sharedID))
	assert.Same(t, rebuilt, sharedReceiverNodeComponent(t, pg, pipeline.SignalMetrics, sharedID))

	require.NoError(t, rebuilt.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
	require.NoError(t, rebuilt.ConsumeMetrics(context.Background(), testdata.GenerateMetrics(1)))
	assert.Len(t, exporterInstance(t, pg, tracesID, expA).traces, 1)
	assert.Len(t, metricsExp.metrics, 1)
	assert.False(t, metricsExp.stopped, "the exporter of the other signal keeps running")
}

// What the graph reports about its exporters follows a reload.
func TestUpdate_ExporterAccessorsFollowReload(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{
		tracesID:  pipelineOf(testReceiverID, nil, expA),
		traces2ID: pipelineOf(testReceiverID2, nil, expA),
	}
	pg, host, set := env.build(t, cfg, nil)
	old := exporterInstance(t, pg, tracesID, expA)
	require.Same(t, old, pg.GetExporters()[pipeline.SignalTraces][expA])

	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	require.True(t, applied)

	renewed := exporterInstance(t, pg, tracesID, expA)
	require.NotSame(t, old, renewed)
	assert.Same(t, renewed, pg.GetExporters()[pipeline.SignalTraces][expA], "the exporters exposed to extensions are the new ones")

	// The status of the rebuilt exporter is still reported for every pipeline that uses it.
	var pipelineIDs []pipeline.ID
	pg.instanceIDs[exporterNodeID(tracesID, expA)].AllPipelineIDs(func(id pipeline.ID) bool {
		pipelineIDs = append(pipelineIDs, id)
		return true
	})
	assert.ElementsMatch(t, []pipeline.ID{tracesID, traces2ID}, pipelineIDs)
}

// tagsOf returns the processor names that tagged the resource attributes.
func tagsOf(attrs pcommon.Map) string {
	v, ok := attrs.Get(tagAttribute)
	if !ok {
		return ""
	}
	var names []string
	for _, e := range v.Slice().All() {
		names = append(names, e.Str())
	}
	return strings.Join(names, ">")
}

// tagNames returns the names the given processors tag the data with.
func tagNames(ids []component.ID) []string {
	var names []string
	for _, id := range ids {
		if id.Type() == sharedProcessorType {
			names = append(names, sharedProcessorTag)
		} else {
			names = append(names, id.Name())
		}
	}
	return names
}

// checkGraphMatchesConfig sends data through every receiver and checks that
// every exporter got exactly the data the config routes to it, modified by the
// processors of the pipeline it came through, and that no exporter instance is
// left running without a node or stopped under a node.
func checkGraphMatchesConfig(t *testing.T, pg *Graph, env *exporterEnv, cfg pipelines.Config) {
	t.Helper()

	type key struct {
		signal pipeline.Signal
		exp    component.ID
	}
	instanceOf := func(signal pipeline.Signal, exp component.ID) *testExporter {
		for pid, pc := range cfg {
			if pid.Signal() == signal && slices.Contains(pc.Exporters, exp) {
				return exporterInstance(t, pg, pid, exp)
			}
		}
		return nil
	}

	// What each exporter has received so far.
	seen := map[key]int{}
	for pid, pc := range cfg {
		for _, exp := range pc.Exporters {
			inst := exporterInstance(t, pg, pid, exp)
			if pid.Signal() == pipeline.SignalLogs {
				seen[key{pid.Signal(), exp}] = len(inst.logs)
			} else {
				seen[key{pid.Signal(), exp}] = len(inst.traces)
			}
		}
	}

	// Send one item through every receiver, and work out what should arrive.
	expected := map[key][]string{}
	type receiverKey struct {
		signal pipeline.Signal
		id     component.ID
	}
	sent := map[receiverKey]bool{}
	for pid, pc := range cfg {
		rk := receiverKey{pid.Signal(), pc.Receivers[0]}
		if !sent[rk] {
			sent[rk] = true
			rcvr := receiverNodeFor(t, pg, pid, pc.Receivers[0])
			if pid.Signal() == pipeline.SignalLogs {
				require.NoError(t, rcvr.logs.ConsumeLogs(context.Background(), testdata.GenerateLogs(1)))
			} else {
				require.NoError(t, rcvr.traces.ConsumeTraces(context.Background(), testdata.GenerateTraces(1)))
			}
		}
	}
	for pid, pc := range cfg {
		for _, exp := range pc.Exporters {
			k := key{pid.Signal(), exp}
			expected[k] = append(expected[k], strings.Join(tagNames(pc.Processors), ">"))
		}
	}

	for k, want := range expected {
		inst := instanceOf(k.signal, k.exp)
		var got []string
		if k.signal == pipeline.SignalLogs {
			for _, ld := range inst.logs[seen[k]:] {
				got = append(got, tagsOf(ld.ResourceLogs().At(0).Resource().Attributes()))
			}
		} else {
			for _, td := range inst.traces[seen[k]:] {
				got = append(got, tagsOf(td.ResourceSpans().At(0).Resource().Attributes()))
			}
		}
		assert.ElementsMatch(t, want, got, "data that reached exporter %s of %s", k.exp, k.signal)
	}

	// Every instance is either in the graph and running, or stopped.
	inGraph := map[*testExporter]bool{}
	for _, pipe := range pg.pipelines {
		for _, node := range pipe.exporters {
			inGraph[node.(*exporterNode).Component.(*testExporter)] = true
		}
	}
	for i, inst := range env.instances {
		if inGraph[inst] {
			assert.False(t, inst.stopped, "instance %d is in the graph but stopped", i)
		} else {
			assert.True(t, inst.stopped, "instance %d is not in the graph but still running", i)
		}
		if !env.share {
			assert.LessOrEqual(t, inst.stopCalls, 1, "instance %d was shut down more than once", i)
		}
	}
}

// Applying random changes one after the other leaves the graph routing data
// exactly as the config says, as a freshly built graph would.
func TestUpdate_RandomReloadsMatchTheConfig(t *testing.T) {
	pids := []pipeline.ID{tracesID, traces2ID, logsID}
	sharedProcID := component.NewID(sharedProcessorType)
	procIDs := []component.ID{procA, procB, procC, sharedProcID}
	expIDs := []component.ID{expA, expB}
	rcvrIDs := []component.ID{testReceiverID, testReceiverID2}

	for _, share := range []bool{false, true} {
		for seed := range uint64(80) {
			t.Run(fmt.Sprintf("share=%v/seed=%d", share, seed), func(t *testing.T) {
				rng := rand.New(rand.NewPCG(seed, 7))
				pick := func(ids []component.ID, atLeast int) []component.ID {
					out := slices.Clone(ids)
					rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
					return out[:atLeast+rng.IntN(len(out)-atLeast+1)]
				}
				randomConfig := func() pipelines.Config {
					cfg := pipelines.Config{}
					for _, pid := range pids {
						cfg[pid] = &pipelines.PipelineConfig{
							Receivers:  []component.ID{rcvrIDs[rng.IntN(len(rcvrIDs))]},
							Processors: pick(procIDs, 0),
							Exporters:  pick(expIDs, 1),
						}
					}
					return cfg
				}
				// Each step changes one aspect of one pipeline, so most of the graph is
				// left alone and has to keep working.
				mutate := func(cfg pipelines.Config) pipelines.Config {
					next := pipelines.Config{}
					for pid, pc := range cfg {
						next[pid] = &pipelines.PipelineConfig{
							Receivers:  slices.Clone(pc.Receivers),
							Processors: slices.Clone(pc.Processors),
							Exporters:  slices.Clone(pc.Exporters),
						}
					}
					pc := next[pids[rng.IntN(len(pids))]]
					switch rng.IntN(3) {
					case 0:
						pc.Receivers = []component.ID{rcvrIDs[rng.IntN(len(rcvrIDs))]}
					case 1:
						pc.Processors = pick(procIDs, 0)
					default:
						pc.Exporters = pick(expIDs, 1)
					}
					return next
				}
				// Now and then a component reports a config change.
				flags := func(ids []component.ID) map[component.ID]bool {
					m := map[component.ID]bool{}
					if rng.IntN(4) == 0 {
						m[ids[rng.IntN(len(ids))]] = true
					}
					return m
				}

				// One of the processors shares a backend between the pipelines that use it.
				var backends []*sharedProcessorBackend
				procFactories := map[component.Type]processor.Factory{
					sharedProcessorType:        newSharedProcessorFactory(&backends),
					tagProcessorFactory.Type(): tagProcessorFactory,
				}
				procCfgs := func() map[component.ID]component.Config {
					cfgs := testProcessorCfgs()
					cfgs[sharedProcID] = &sharedProcessorConfig{}
					return cfgs
				}

				env := newExporterEnv(share)
				cfg := randomConfig()
				pg, host, set := buildTestGraph(t, cfg, nil,
					builders.NewReceiver(testReceiverCfgs(), processorTestReceiverFactories),
					builders.NewProcessor(procCfgs(), procFactories),
					builders.NewExporter(env.cfgs(), env.factories()))
				checkGraphMatchesConfig(t, pg, env, cfg)

				for step := range 12 {
					cfg = mutate(cfg)
					set.PipelineConfigs = cfg
					applied, err := pg.Update(context.Background(), set, UpdateRequest{
						ChangedReceivers:   flags(rcvrIDs),
						NewReceiverCfgs:    testReceiverCfgs(),
						ReceiverFactories:  processorTestReceiverFactories,
						ChangedProcessors:  flags(procIDs),
						NewProcessorCfgs:   procCfgs(),
						ProcessorFactories: procFactories,
						ChangedExporters:   flags(expIDs),
						NewExporterCfgs:    env.cfgs(),
						ExporterFactories:  env.factories(),
					}, host)
					require.NoError(t, err, "step %d", step)
					require.True(t, applied, "step %d", step)
					checkGraphMatchesConfig(t, pg, env, cfg)
					if t.Failed() {
						t.Fatalf("graph does not match the config after step %d", step)
					}
				}
			})
		}
	}
}

// Replacing the processors of a pipeline because its exporter changed also
// replaces the processors with the same ID elsewhere. That cannot be done in a
// pipeline fed by a connector, so nothing is changed.
func TestUpdate_ExporterChangeWithProcessorSharedWithConnectorFedPipelineRequiresFullReload(t *testing.T) {
	env := newExporterEnv(false)
	connID := component.MustNewID("exampleconnector")
	in := pipeline.NewIDWithName(pipeline.SignalTraces, "in")
	out := pipeline.NewIDWithName(pipeline.SignalTraces, "out")
	connCfgs := map[component.ID]component.Config{connID: testcomponents.ExampleConnectorFactory.CreateDefaultConfig()}
	cfg := pipelines.Config{
		// in uses procA and expA, and sends to the connector.
		in: pipelineOf(testReceiverID, []component.ID{procA}, expA, connID),
		// out is fed by the connector, uses procA too and its own exporter.
		out: {Receivers: []component.ID{connID}, Processors: []component.ID{procA}, Exporters: []component.ID{expB}},
	}
	pg, host, set := env.build(t, cfg, connCfgs)
	oldExp := exporterInstance(t, pg, in, expA)
	oldProc := processorComponents(pg, out)[0]
	rcvr := receiverNodeFor(t, pg, in, testReceiverID)

	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.False(t, oldExp.stopped, "graph must not be modified")
	assert.False(t, oldProc.Stopped())
	assert.Zero(t, rcvr.stops)
}

// exposingReceiver gets the exporters from the host when it starts, and keeps
// them, the way the Kubernetes cluster receiver does for its metadata exporters.
type exposingReceiver struct {
	starts    int
	exporters map[pipeline.Signal]map[component.ID]component.Component
}

func (r *exposingReceiver) Start(_ context.Context, host component.Host) error {
	r.starts++
	//nolint:staticcheck // SA1019 the deprecated capability is what is being tested.
	r.exporters = host.(hostcapabilities.ExposeExporters).GetExporters()
	return nil
}

func (*exposingReceiver) Shutdown(context.Context) error { return nil }

var exposingReceiverID = component.MustNewID("exposingreceiver")

// buildExposingGraph builds two traces pipelines. The first has a receiver
// that was handed the exporters, and exports to expB. The second exports to expA.
func buildExposingGraph(t *testing.T, env *exporterEnv) (*Graph, *Host, Settings) {
	t.Helper()
	exposing := receiver.NewFactory(component.MustNewType("exposingreceiver"),
		func() component.Config { return &struct{ _ int }{} },
		receiver.WithTraces(func(context.Context, receiver.Settings, component.Config, consumer.Traces) (receiver.Traces, error) {
			return &exposingReceiver{}, nil
		}, component.StabilityLevelDevelopment),
	)
	factories := map[component.Type]receiver.Factory{exposing.Type(): exposing}
	maps.Copy(factories, processorTestReceiverFactories)
	cfgs := testReceiverCfgs()
	cfgs[exposingReceiverID] = exposing.CreateDefaultConfig()

	cfg := pipelines.Config{
		tracesID:  pipelineOf(exposingReceiverID, []component.ID{procA}, expB),
		traces2ID: pipelineOf(testReceiverID2, []component.ID{procB}, expA),
	}
	return buildTestGraph(t, cfg, nil,
		builders.NewReceiver(cfgs, factories),
		builders.NewProcessor(testProcessorCfgs(), testProcessorFactories),
		builders.NewExporter(env.cfgs(), env.factories()))
}

// Once a component has been handed the exporters, replacing one could leave it
// with a stopped instance, and the graph cannot tell which component it is.
func TestUpdate_ExporterReplacedAfterExportersWereExposedRequiresFullReload(t *testing.T) {
	tests := []struct {
		name    string
		traces2 []component.ID
		changed []component.ID
	}{
		{"config_changed", []component.ID{expA}, []component.ID{expA}},
		{"removed", []component.ID{expC}, nil},
		{"membership_changed", []component.ID{expA, expB}, nil}, // expB is in the other traces pipeline too
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newExporterEnv(false)
			pg, host, set := buildExposingGraph(t, env)
			require.True(t, host.exportersExposed.Load(), "the receiver was handed the exporters")
			oldA := exporterInstance(t, pg, traces2ID, expA)
			oldB := exporterInstance(t, pg, tracesID, expB)

			applied, err := env.update(t, pg, host, set, pipelines.Config{
				tracesID:  pipelineOf(exposingReceiverID, []component.ID{procA}, expB),
				traces2ID: pipelineOf(testReceiverID2, []component.ID{procB}, tt.traces2...),
			}, tt.changed...)
			require.NoError(t, err)
			assert.False(t, applied)

			// Nothing was touched, so what the receiver holds is still running.
			assert.False(t, oldA.stopped)
			assert.False(t, oldB.stopped)
			assert.Same(t, oldA, exporterInstance(t, pg, traces2ID, expA))
			assert.Same(t, oldB, exporterInstance(t, pg, tracesID, expB))
			for _, held := range pg.pipelines[tracesID].receivers {
				r := held.(*receiverNode).Component.(*exposingReceiver)
				assert.Equal(t, 1, r.starts)
				assert.Same(t, oldB, r.exporters[pipeline.SignalTraces][expB])
			}
		})
	}
}

// Changes that leave the exporters in place still reload partially, and so
// does adding an exporter, which cannot leave a component with a stopped one.
func TestUpdate_ExposedExportersDoNotBlockOtherChanges(t *testing.T) {
	t.Run("processor_change", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := buildExposingGraph(t, env)
		oldB := exporterInstance(t, pg, tracesID, expB)
		oldProc := processorComponents(pg, traces2ID)[0]

		applied, err := env.update(t, pg, host, set, pipelines.Config{
			tracesID:  pipelineOf(exposingReceiverID, []component.ID{procA}, expB),
			traces2ID: pipelineOf(testReceiverID2, []component.ID{procC}, expA),
		})
		require.NoError(t, err)
		require.True(t, applied)
		assert.True(t, oldProc.Stopped())
		assert.Same(t, oldB, exporterInstance(t, pg, tracesID, expB))
	})

	t.Run("exporter_added", func(t *testing.T) {
		env := newExporterEnv(false)
		pg, host, set := buildExposingGraph(t, env)
		oldA := exporterInstance(t, pg, traces2ID, expA)
		oldB := exporterInstance(t, pg, tracesID, expB)

		applied, err := env.update(t, pg, host, set, pipelines.Config{
			tracesID:  pipelineOf(exposingReceiverID, []component.ID{procA}, expB),
			traces2ID: pipelineOf(testReceiverID2, []component.ID{procB}, expA, expC),
		})
		require.NoError(t, err)
		require.True(t, applied)

		// The exporters that were already running are kept, and so is what the receiver holds.
		assert.Same(t, oldA, exporterInstance(t, pg, traces2ID, expA))
		assert.False(t, oldA.stopped)
		assert.False(t, oldB.stopped)
		assert.True(t, exporterInstance(t, pg, traces2ID, expC).started)
		assert.Equal(t, processorNames(procB), sendTraces(t, pg, traces2ID, testReceiverID2, exporterInstance(t, pg, traces2ID, expC)))
	})
}

// Any caller counts, not only a receiver: an extension gets the exporters
// through the same host.
func TestUpdate_ExporterReplacedAfterAnyCallerGotTheExportersRequiresFullReload(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{tracesID: pipelineOf(testReceiverID, nil, expA)}
	pg, host, set := env.build(t, cfg, nil)
	old := exporterInstance(t, pg, tracesID, expA)

	// Nothing has asked for the exporters yet, so the exporter can be replaced.
	require.False(t, host.exportersExposed.Load())
	applied, err := env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	require.True(t, applied)
	assert.True(t, old.stopped)

	// Once something has, it cannot.
	current := exporterInstance(t, pg, tracesID, expA)
	_ = host.GetExporters()
	applied, err = env.update(t, pg, host, set, cfg, expA)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.False(t, current.stopped, "graph must not be modified")
}
