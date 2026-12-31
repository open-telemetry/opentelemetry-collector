// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/service/internal/status"
	"go.opentelemetry.io/collector/service/pipelines"
)

// Capture delivered events, rather than calls into the reporter, so rejected
// transitions cannot make the graph's event-ordering tests pass.
func recordDeliveredStatuses(pg *Graph, host *Host) *statusRecorder {
	r := &statusRecorder{}
	host.Reporter = status.NewReporter(func(id *componentstatus.InstanceID, ev *componentstatus.Event) {
		r.record(id, ev.Status().String())
	}, func(error) {})
	for _, id := range pg.instanceIDs {
		host.Reporter.ReportStatus(id, componentstatus.NewEvent(componentstatus.StatusStarting))
		host.Reporter.ReportOKIfStarting(id)
	}
	r.records = nil
	return r
}

func TestUpdateRemovedDelivery(t *testing.T) {
	env := newExporterEnv(false)
	cfg := pipelines.Config{
		tracesID: pipelineOf(testReceiverID, []component.ID{procA}, expA, expC),
		logsID:   pipelineOf(testReceiverID2, nil, expB),
	}
	pg, host, set := env.build(t, cfg, nil)
	r := recordDeliveredStatuses(pg, host)
	unchanged := pg.instanceIDs[newExporterNode(logsID.Signal(), expB).ID()]

	for i := range 20 {
		old := make(map[*componentstatus.InstanceID]bool)
		for _, id := range pg.instanceIDs {
			id.AllPipelineIDs(func(pid pipeline.ID) bool {
				if pid == tracesID {
					old[id] = true
				}
				return true
			})
		}
		// Remove expC on the first update; subsequent updates rebuild expA.
		cfg[tracesID] = pipelineOf(testReceiverID, []component.ID{procA}, expA)
		r.records = nil
		applied, err := env.update(t, pg, host, set, cfg, expA)
		require.NoError(t, err)
		require.True(t, applied)
		removed := make(map[*componentstatus.InstanceID]bool)
		for _, rec := range r.records {
			if rec.event == removedEvent {
				assert.True(t, old[rec.id], "only an old instance may be removed")
				assert.False(t, removed[rec.id], "one notification per old instance")
				removed[rec.id] = true
			}
			if rec.event == componentstatus.StatusStarting.String() {
				assert.Len(t, removed, len(old), "all removals must precede replacement startup, reload %d", i)
			}
		}
		assert.Len(t, removed, len(old))
		for id := range old {
			assert.Equal(t, stopThenRemove, r.history(id))
		}
		assert.Empty(t, r.history(unchanged))
		assert.Len(t, pg.instanceIDs, 5)
	}

	r.records = nil
	_, err := env.update(t, pg, host, set, cfg)
	require.NoError(t, err)
	assert.Empty(t, r.records, "a no-op reload emits no events")
	require.NoError(t, pg.ShutdownAll(t.Context(), host.Reporter))
	assert.Zero(t, r.removedCount(), "full shutdown does not remove instances from the graph")
}

func TestUpdateRemovedAfterShutdown(t *testing.T) {
	for _, state := range []componentstatus.Status{
		// A component may report Stopped itself before the graph does.
		componentstatus.StatusStopped,
		componentstatus.StatusRecoverableError, componentstatus.StatusPermanentError, componentstatus.StatusFatalError,
	} {
		for _, shutdownFails := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shutdownFails=%t", state, shutdownFails), func(t *testing.T) {
				env := newExporterEnv(false)
				cfg := pipelines.Config{tracesID: pipelineOf(testReceiverID, nil, expA)}
				pg, host, set := env.build(t, cfg, nil)
				r := recordDeliveredStatuses(pg, host)
				oldID := pg.instanceIDs[newExporterNode(tracesID.Signal(), expA).ID()]
				exp := exporterInstance(t, pg, tracesID, expA)
				exp.onShutdown = func() {
					(&HostWrapper{Host: host, InstanceID: oldID}).Report(componentstatus.NewEvent(state))
				}
				if shutdownFails {
					exp.shutdownErr = assert.AnError
				}
				applied, err := env.update(t, pg, host, set, cfg, expA)
				assert.True(t, applied)
				if shutdownFails {
					require.Error(t, err)
					assert.Zero(t, r.removedCount())
					assert.Same(t, oldID, pg.instanceIDs[newExporterNode(tracesID.Signal(), expA).ID()])
					return
				}
				require.NoError(t, err)
				assert.Equal(t, []string{componentstatus.StatusStopping.String(), state.String(), removedEvent}, r.history(oldID))
				assert.Equal(t, 2, r.removedCount(), "receiver and exporter")
			})
		}
	}
}
