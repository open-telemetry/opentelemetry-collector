// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/service/internal/status"
)

type shutdownStatusProbe struct {
	host  component.Host
	event *componentstatus.Event
	err   error
}

func (p *shutdownStatusProbe) Start(_ context.Context, host component.Host) error {
	p.host = host
	return nil
}

func (p *shutdownStatusProbe) Shutdown(context.Context) error {
	if p.event != nil {
		componentstatus.ReportStatus(p.host, p.event)
	}
	return p.err
}

// TestRemovedShutdownProbe exercises the real graph shutdown helper, HostWrapper,
// and status reporter with a controlled component. It records current main's
// behavior; it is not evidence that a production component takes this path.
func TestRemovedShutdownProbe(t *testing.T) {
	t.Parallel()
	for _, state := range []componentstatus.Status{
		componentstatus.StatusNone,
		componentstatus.StatusRecoverableError,
		componentstatus.StatusPermanentError,
	} {
		t.Run(state.String(), func(t *testing.T) {
			t.Parallel()
			id := componentstatus.NewInstanceID(component.MustNewID("probe"), component.KindProcessor, pipeline.NewID(pipeline.SignalTraces))
			var events []componentstatus.Status
			var invalid []error
			reporter := status.NewReporter(func(_ *componentstatus.InstanceID, ev *componentstatus.Event) {
				events = append(events, ev.Status())
			}, func(err error) { invalid = append(invalid, err) })
			comp := &shutdownStatusProbe{}
			if state != componentstatus.StatusNone {
				comp.event = componentstatus.NewEvent(state, componentstatus.WithError(errors.New("in-flight operation during shutdown")))
			}
			pn := newProcessorNode(pipeline.NewID(pipeline.SignalTraces), id.ComponentID())
			pn.Component = comp
			g := &Graph{instanceIDs: map[int64]*componentstatus.InstanceID{pn.ID(): id}}
			host := &Host{Reporter: reporter}
			reporter.ReportStatus(id, componentstatus.NewEvent(componentstatus.StatusStarting))
			require.NoError(t, comp.Start(t.Context(), &HostWrapper{Host: host, InstanceID: id}))
			reporter.ReportOKIfStarting(id)
			require.NoError(t, g.shutdownProcessorNode(t.Context(), pn, host))
			if state == componentstatus.StatusNone {
				require.Empty(t, invalid)
				require.Equal(t, componentstatus.StatusStopped, events[len(events)-1])
			} else {
				require.Len(t, invalid, 1)
				require.ErrorContains(t, invalid[0], "to StatusStopped: invalid state transition")
				require.Equal(t, state, events[len(events)-1])
			}
			t.Logf("Shutdown=nil; delivered=%v; rejected=%v", events, invalid)
		})
	}
}
