// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package graph // import "go.opentelemetry.io/collector/service/internal/graph"

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.uber.org/zap"
	"gonum.org/v1/gonum/graph"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/service/internal/builders"
	"go.opentelemetry.io/collector/service/internal/status"
)

// UpdateRequest holds the receiver and processor changes to apply.
type UpdateRequest struct {
	// ChangedReceivers lists receivers whose config changed. Additions,
	// removals, and membership changes are derived from the pipeline configs.
	ChangedReceivers   map[component.ID]bool
	NewReceiverCfgs    map[component.ID]component.Config
	ReceiverFactories  map[component.Type]receiver.Factory
	ChangedProcessors  map[component.ID]bool
	NewProcessorCfgs   map[component.ID]component.Config
	ProcessorFactories map[component.Type]processor.Factory
	ChangedExporters   map[component.ID]bool
	NewExporterCfgs    map[component.ID]component.Config
	ExporterFactories  map[component.Type]exporter.Factory
}

// processorReload is the processor work for one pipeline.
type processorReload struct {
	pipelineID pipeline.ID
	pipe       *pipelineNodes

	// oldProcessors are shut down and removed.
	oldProcessors []*processorNode
	// newProcessors replace them, in pipeline order.
	newProcessors []*processorNode
	// keptProcessors are the unchanged trailing processors; they keep running.
	keptProcessors []graph.Node
}

// Update reloads receivers, processors and exporters in one pass, restarting
// each affected component once.
//
// Restarted: receivers and exporters that were added, removed, or whose config
// or pipeline membership changed, along with the nodes of other signals that
// share their component ID; in each pipeline whose processors changed, the
// changed processors, those upstream of them, and the pipeline's receivers,
// along with the processors of other pipelines that share their component ID;
// and every pipeline that uses a restarted exporter, from the exporters up to
// the receivers, including all of its processors. Unchanged trailing
// processors, unchanged exporters, connectors, and other pipelines keep
// running.
//
// It returns false without modifying the graph if a full reload is required:
// the set of pipelines changed, the connectors used as exporters changed, a
// pipeline to reload is fed by a connector, or an exporter would be replaced
// after a component was handed the exporters by GetExporters. If it returns
// true with an error, the graph may be partially modified and must be
// discarded.
func (g *Graph) Update(ctx context.Context, set Settings, req UpdateRequest, host *Host) (bool, error) {
	if host == nil {
		return false, errors.New("host cannot be nil")
	}

	if len(set.PipelineConfigs) != len(g.pipelines) {
		return false, nil
	}
	for pipelineID := range set.PipelineConfigs {
		if _, ok := g.pipelines[pipelineID]; !ok {
			return false, nil
		}
	}

	currentExporters := make(map[int64]*exporterNode)
	currentExporterPipelines := make(map[int64]map[pipeline.ID]bool)
	for pipelineID, pipe := range g.pipelines {
		for nodeID, node := range pipe.exporters {
			if en, ok := node.(*exporterNode); ok {
				currentExporters[nodeID] = en
				if currentExporterPipelines[nodeID] == nil {
					currentExporterPipelines[nodeID] = make(map[pipeline.ID]bool)
				}
				currentExporterPipelines[nodeID][pipelineID] = true
			}
		}
	}

	desiredExporterPipelines := make(map[int64]map[pipeline.ID]bool)
	desiredExporterIDs := make(map[int64]component.ID)
	desiredExporters := make(map[pipeline.ID]map[int64]bool)
	for pipelineID, pipelineCfg := range set.PipelineConfigs {
		desiredExporters[pipelineID] = make(map[int64]bool)
		connectors := make(map[component.ID]bool)
		for _, exprID := range pipelineCfg.Exporters {
			if set.ConnectorBuilder.IsConfigured(exprID) {
				connectors[exprID] = true
				continue
			}
			nodeID := newExporterNode(pipelineID.Signal(), exprID).ID()
			desiredExporterIDs[nodeID] = exprID
			desiredExporters[pipelineID][nodeID] = true
			if desiredExporterPipelines[nodeID] == nil {
				desiredExporterPipelines[nodeID] = make(map[pipeline.ID]bool)
			}
			desiredExporterPipelines[nodeID][pipelineID] = true
		}
		// The connectors used as exporters cannot change.
		if !sameConnectorExporters(g.pipelines[pipelineID], connectors) {
			return false, nil
		}
	}

	toRemoveExporters := make(map[int64]*exporterNode)  // present now, absent in desired
	toRebuildExporters := make(map[int64]*exporterNode) // present in both, but changed
	toAddExporters := make(map[int64]component.ID)      // absent now, present in desired
	for nodeID, en := range currentExporters {
		switch {
		case desiredExporterPipelines[nodeID] == nil:
			toRemoveExporters[nodeID] = en
		case !maps.Equal(currentExporterPipelines[nodeID], desiredExporterPipelines[nodeID]) ||
			req.ChangedExporters[en.componentID]:
			toRebuildExporters[nodeID] = en
		}
	}
	for nodeID, exprID := range desiredExporterIDs {
		if _, exists := currentExporters[nodeID]; !exists {
			toAddExporters[nodeID] = exprID
		}
	}

	// Nodes of other signals that may share an instance with a restarted
	// exporter are restarted too, whatever the reason for the restart.
	addSharedExporterNodes(currentExporters, toRemoveExporters, toRebuildExporters, toAddExporters)

	// A component that was handed the exporters keeps using those instances,
	// and the graph does not know which component that is, so replacing an
	// exporter cannot be done without leaving it with a stopped one.
	if host.exportersExposed.Load() && (len(toRemoveExporters) > 0 || len(toRebuildExporters) > 0) {
		return false, nil
	}

	// The fan-out node holds the consumers of the exporters, and the processors
	// hold the one of the fan-out node, so a pipeline whose exporters change is
	// rebuilt from the exporters up to the receivers.
	exporterPipelines := make(map[pipeline.ID]bool)
	for pipelineID, pipe := range g.pipelines {
		currentNodes := make(map[int64]bool)
		for nodeID, node := range pipe.exporters {
			if _, ok := node.(*exporterNode); ok {
				currentNodes[nodeID] = true
			}
		}
		if !maps.Equal(currentNodes, desiredExporters[pipelineID]) {
			exporterPipelines[pipelineID] = true
			continue
		}
		for nodeID := range currentNodes {
			if toRebuildExporters[nodeID] != nil {
				exporterPipelines[pipelineID] = true
				break
			}
		}
	}

	reloads, affectedPipelines, ok := g.identifyReloads(set, req.ChangedProcessors, exporterPipelines)
	if !ok {
		return false, nil
	}

	currentReceivers := make(map[int64]*receiverNode)
	currentPipelines := make(map[int64]map[pipeline.ID]bool)
	for pipelineID, pipe := range g.pipelines {
		for nodeID, node := range pipe.receivers {
			if rn, ok := node.(*receiverNode); ok {
				currentReceivers[nodeID] = rn
				if currentPipelines[nodeID] == nil {
					currentPipelines[nodeID] = make(map[pipeline.ID]bool)
				}
				currentPipelines[nodeID][pipelineID] = true
			}
		}
	}

	desiredPipelines := make(map[int64]map[pipeline.ID]bool)
	desiredIDs := make(map[int64]component.ID)
	for pipelineID, pipelineCfg := range set.PipelineConfigs {
		for _, recvID := range pipelineCfg.Receivers {
			if set.ConnectorBuilder.IsConfigured(recvID) {
				continue
			}
			nodeID := newReceiverNode(pipelineID.Signal(), recvID).ID()
			desiredIDs[nodeID] = recvID
			if desiredPipelines[nodeID] == nil {
				desiredPipelines[nodeID] = make(map[pipeline.ID]bool)
			}
			desiredPipelines[nodeID][pipelineID] = true
		}
	}

	toRemove := make(map[int64]*receiverNode)  // present now, absent in desired
	toRebuild := make(map[int64]*receiverNode) // present in both, but changed or feeding a replaced processor
	toAdd := make(map[int64]component.ID)      // absent now, present in desired
	for nodeID, rn := range currentReceivers {
		switch {
		case desiredPipelines[nodeID] == nil:
			toRemove[nodeID] = rn
		case !maps.Equal(currentPipelines[nodeID], desiredPipelines[nodeID]) ||
			req.ChangedReceivers[rn.componentID] ||
			feedsAffectedPipeline(currentPipelines[nodeID], affectedPipelines):
			toRebuild[nodeID] = rn
		}
	}
	for nodeID, recvID := range desiredIDs {
		if _, exists := currentReceivers[nodeID]; !exists {
			toAdd[nodeID] = recvID
		}
	}

	// Nodes of other signals that may share an instance with a restarted
	// receiver are restarted too, whatever the reason for the restart.
	addSharedReceiverNodes(currentReceivers, toRemove, toRebuild, toAdd)

	hasExporterChanges := len(toRemoveExporters) > 0 || len(toRebuildExporters) > 0 || len(toAddExporters) > 0
	if len(toRemove) == 0 && len(toRebuild) == 0 && len(toAdd) == 0 && len(reloads) == 0 && !hasExporterChanges {
		g.telemetry.Logger.Info("Partial reload: no receiver, processor or exporter changes detected")
		return true, nil
	}

	// Builders are immutable, so install new ones for the new configs.
	set.ReceiverBuilder = builders.NewReceiver(req.NewReceiverCfgs, req.ReceiverFactories)
	host.Receivers = set.ReceiverBuilder
	if len(reloads) > 0 {
		set.ProcessorBuilder = builders.NewProcessor(req.NewProcessorCfgs, req.ProcessorFactories)
		host.Processors = set.ProcessorBuilder
	}
	if hasExporterChanges {
		set.ExporterBuilder = builders.NewExporter(req.NewExporterCfgs, req.ExporterFactories)
		host.Exporters = set.ExporterBuilder
	}

	// Stop receivers first so nothing is sending, then the replaced processors.
	if err := g.shutdownReceiverNodes(ctx, toRemove, host); err != nil {
		return true, err
	}
	if err := g.shutdownReceiverNodes(ctx, toRebuild, host); err != nil {
		return true, err
	}
	for _, reload := range reloads {
		for _, pn := range reload.oldProcessors {
			if err := g.shutdownProcessorNode(ctx, pn, host); err != nil {
				return true, err
			}
		}
	}
	if err := g.shutdownExporterNodes(ctx, toRemoveExporters, host); err != nil {
		return true, err
	}
	if err := g.shutdownExporterNodes(ctx, toRebuildExporters, host); err != nil {
		return true, err
	}

	g.removeReceiverNodes(toRemove, host.Reporter)
	g.removeReceiverNodes(toRebuild, host.Reporter)
	g.removeExporterNodes(toRemoveExporters, host.Reporter)
	g.removeExporterNodes(toRebuildExporters, host.Reporter)
	for _, reload := range reloads {
		g.replaceProcessorNodes(reload, host.Reporter)
	}

	// Build downstream first so each component gets its next consumer.
	wantedExporters := make(map[int64]bool, len(toAddExporters)+len(toRebuildExporters))
	for nodeID := range toAddExporters {
		wantedExporters[nodeID] = true
	}
	for nodeID := range toRebuildExporters {
		wantedExporters[nodeID] = true
	}
	builtExporters, exporterErr := g.addExporterNodes(ctx, set, wantedExporters)
	if exporterErr != nil {
		return true, exporterErr
	}
	for _, reload := range reloads {
		if exporterPipelines[reload.pipelineID] {
			g.buildFanOutNode(reload.pipe.fanOutNode)
		}
		for _, pn := range slices.Backward(reload.newProcessors) {
			next := g.nextConsumers(pn.ID())[0]
			if err := pn.buildComponent(ctx, set.Telemetry, set.BuildInfo, set.ProcessorBuilder, next); err != nil {
				return true, err
			}
		}
		g.buildCapabilitiesNode(reload.pipe.capabilitiesNode)
	}
	wanted := make(map[int64]bool, len(toAdd)+len(toRebuild))
	for nodeID := range toAdd {
		wanted[nodeID] = true
	}
	for nodeID := range toRebuild {
		wanted[nodeID] = true
	}
	built, err := g.addReceiverNodes(ctx, set, wanted)
	if err != nil {
		return true, err
	}

	// Start exporters first and receivers last, so data flows only once
	// everything is up.
	for _, nodeID := range sortedNodeIDs(builtExporters) {
		if err := g.startReloadedNode(ctx, nodeID, builtExporters[nodeID], host); err != nil {
			return true, err
		}
	}
	for _, reload := range reloads {
		for _, pn := range slices.Backward(reload.newProcessors) {
			if err := g.startReloadedNode(ctx, pn.ID(), pn, host); err != nil {
				return true, err
			}
		}
	}
	if err := g.startReceiverNodes(ctx, built, host); err != nil {
		return true, err
	}

	g.telemetry.Logger.Info("Partial reload completed successfully")
	return true, nil
}

// identifyReloads finds the pipelines with processor changes and what to
// replace in each. The graph cannot tell whether processors with the same
// component ID share an instance across pipelines. Shutting down one stops it
// for all of them, and a processor built on its own would not find the running
// instance. So a processor that is replaced or added is also replaced in every
// other pipeline that uses its ID, with the processors upstream of it, until
// nothing more is added. It returns false if a pipeline to reload is fed by a
// connector, which keeps a reference to the pipeline's capabilities node that
// cannot be swapped while the connector runs.
func (g *Graph) identifyReloads(set Settings, changedProcessors map[component.ID]bool, replaceAll map[pipeline.ID]bool) ([]*processorReload, map[pipeline.ID]bool, bool) {
	changed := maps.Clone(changedProcessors)
	if changed == nil {
		changed = make(map[component.ID]bool)
	}
	for {
		var reloads []*processorReload
		affected := make(map[pipeline.ID]bool)
		for pipelineID, pipelineCfg := range set.PipelineConfigs {
			pipe := g.pipelines[pipelineID]
			reload := g.identifyProcessorChanges(pipelineID, pipe, pipelineCfg.Processors, changed, replaceAll[pipelineID])
			if reload == nil {
				continue
			}
			for _, node := range pipe.receivers {
				if _, isConnector := node.(*connectorNode); isConnector {
					return nil, nil, false
				}
			}
			reloads = append(reloads, reload)
			affected[pipelineID] = true
		}

		grew := false
		for _, reload := range reloads {
			for _, pn := range reload.oldProcessors {
				if !changed[pn.componentID] {
					changed[pn.componentID] = true
					grew = true
				}
			}
			for _, pn := range reload.newProcessors {
				if !changed[pn.componentID] {
					changed[pn.componentID] = true
					grew = true
				}
			}
		}
		if !grew {
			return reloads, affected, true
		}
	}
}

// feedsAffectedPipeline reports whether any pipeline in pipelines is affected.
func feedsAffectedPipeline(pipelines, affected map[pipeline.ID]bool) bool {
	for pipelineID := range pipelines {
		if affected[pipelineID] {
			return true
		}
	}
	return false
}

// identifyProcessorChanges returns the processor work for a pipeline, or nil if
// it is unaffected. Unchanged trailing processors are kept, since they only
// reference the fan-out node, unless replaceAll is set because the fan-out node
// is rebuilt.
func (g *Graph) identifyProcessorChanges(pipelineID pipeline.ID, pipe *pipelineNodes,
	newProcIDs []component.ID, changedProcessors map[component.ID]bool, replaceAll bool,
) *processorReload {
	old := make([]*processorNode, len(pipe.processors))
	for i, node := range pipe.processors {
		old[i] = node.(*processorNode)
	}

	kept := 0
	for !replaceAll && kept < len(old) && kept < len(newProcIDs) {
		oldNode := old[len(old)-1-kept]
		newID := newProcIDs[len(newProcIDs)-1-kept]
		if oldNode.componentID != newID || changedProcessors[newID] {
			break
		}
		kept++
	}
	if !replaceAll && kept == len(old) && kept == len(newProcIDs) {
		return nil
	}

	reload := &processorReload{
		pipelineID:     pipelineID,
		pipe:           pipe,
		oldProcessors:  old[:len(old)-kept],
		keptProcessors: slices.Clone(pipe.processors[len(old)-kept:]),
	}
	for _, procID := range newProcIDs[:len(newProcIDs)-kept] {
		reload.newProcessors = append(reload.newProcessors, newProcessorNode(pipelineID, procID))
	}
	return reload
}

// replaceProcessorNodes removes the old processor nodes and their instances
// (see removeInstance), swaps in the new nodes and rewires the pipeline.
func (g *Graph) replaceProcessorNodes(reload *processorReload, reporter status.Reporter) {
	for _, pn := range reload.oldProcessors {
		g.componentGraph.RemoveNode(pn.ID())
		g.removeInstance(pn.ID(), reporter)
	}

	pipe := reload.pipe
	pipe.processors = pipe.processors[:0]
	for _, pn := range reload.newProcessors {
		g.componentGraph.AddNode(pn)
		g.instanceIDs[pn.ID()] = componentstatus.NewInstanceID(pn.componentID, component.KindProcessor, reload.pipelineID)
		pipe.processors = append(pipe.processors, pn)
	}
	pipe.processors = append(pipe.processors, reload.keptProcessors...)

	for _, next := range graph.NodesOf(g.componentGraph.From(pipe.capabilitiesNode.ID())) {
		g.componentGraph.RemoveEdge(pipe.capabilitiesNode.ID(), next.ID())
	}

	var from graph.Node = pipe.capabilitiesNode
	for _, node := range pipe.processors {
		g.componentGraph.SetEdge(g.componentGraph.NewEdge(from, node))
		from = node
	}
	g.componentGraph.SetEdge(g.componentGraph.NewEdge(from, pipe.fanOutNode))
}

func (g *Graph) shutdownProcessorNode(ctx context.Context, pn *processorNode, host *Host) error {
	instanceID := g.instanceIDs[pn.ID()]
	host.Reporter.ReportStatus(instanceID, componentstatus.NewEvent(componentstatus.StatusStopping))
	if err := pn.Shutdown(ctx); err != nil {
		host.Reporter.ReportStatus(instanceID, componentstatus.NewPermanentErrorEvent(err))
		return fmt.Errorf("failed to shutdown processor %q: %w", pn.componentID, err)
	}
	host.Reporter.ReportStatus(instanceID, componentstatus.NewEvent(componentstatus.StatusStopped))
	return nil
}

// startReloadedNode starts a rebuilt component and reports its status.
func (g *Graph) startReloadedNode(ctx context.Context, nodeID int64, comp component.Component, host *Host) error {
	instanceID := g.instanceIDs[nodeID]
	host.Reporter.ReportStatus(instanceID, componentstatus.NewEvent(componentstatus.StatusStarting))
	if err := comp.Start(ctx, &HostWrapper{Host: host, InstanceID: instanceID}); err != nil {
		host.Reporter.ReportStatus(instanceID, componentstatus.NewPermanentErrorEvent(err))
		g.telemetry.Logger.WithOptions(zap.AddStacktrace(zap.DPanicLevel)).
			Error("Failed to start component during partial reload",
				zap.Error(err),
				zap.String("type", instanceID.Kind().String()),
				zap.String("id", instanceID.ComponentID().String()),
			)
		return fmt.Errorf("failed to start %s %q: %w", strings.ToLower(instanceID.Kind().String()), instanceID.ComponentID(), err)
	}
	host.Reporter.ReportOKIfStarting(instanceID)
	return nil
}

// sameConnectorExporters reports whether the connectors that the pipeline
// exports to are the ones in connectors.
func sameConnectorExporters(pipe *pipelineNodes, connectors map[component.ID]bool) bool {
	current := make(map[component.ID]bool)
	for _, node := range pipe.exporters {
		if cn, ok := node.(*connectorNode); ok {
			current[cn.componentID] = true
		}
	}
	return maps.Equal(current, connectors)
}

// addSharedExporterNodes adds to toRebuild every node in current that is not in
// toRemove and has the component ID of a node in toRemove, toRebuild or toAdd.
func addSharedExporterNodes(current, toRemove, toRebuild map[int64]*exporterNode, toAdd map[int64]component.ID) {
	affected := make(map[component.ID]bool)
	for _, en := range toRemove {
		affected[en.componentID] = true
	}
	for _, en := range toRebuild {
		affected[en.componentID] = true
	}
	for _, exprID := range toAdd {
		affected[exprID] = true
	}
	for nodeID, en := range current {
		if _, removed := toRemove[nodeID]; !removed && affected[en.componentID] {
			toRebuild[nodeID] = en
		}
	}
}

// shutdownExporterNodes stops the given exporter nodes, reporting the status
// of each. The nodes stay in the graph, see removeExporterNodes.
func (g *Graph) shutdownExporterNodes(ctx context.Context, nodes map[int64]*exporterNode, host *Host) error {
	for nodeID, en := range nodes {
		instanceID := g.instanceIDs[nodeID]
		host.Reporter.ReportStatus(instanceID, componentstatus.NewEvent(componentstatus.StatusStopping))
		if err := en.Shutdown(ctx); err != nil {
			host.Reporter.ReportStatus(instanceID, componentstatus.NewPermanentErrorEvent(err))
			return fmt.Errorf("failed to shutdown exporter %q: %w", en.componentID, err)
		}
		host.Reporter.ReportStatus(instanceID, componentstatus.NewEvent(componentstatus.StatusStopped))
	}
	return nil
}

// removeExporterNodes removes the given exporter nodes, their edges and their
// instance IDs from the graph and from every pipeline that lists them.
func (g *Graph) removeExporterNodes(nodes map[int64]*exporterNode, reporter status.Reporter) {
	for nodeID := range nodes {
		g.componentGraph.RemoveNode(nodeID)
		g.removeInstance(nodeID, reporter)
		for _, pipe := range g.pipelines {
			delete(pipe.exporters, nodeID)
		}
	}
}

// addExporterNodes creates a node for every exporter of set.PipelineConfigs
// whose node ID is in wanted, connects it to the fan-out node of each pipeline
// that lists it, and builds its component. Returns the nodes that were built.
func (g *Graph) addExporterNodes(ctx context.Context, set Settings, wanted map[int64]bool) (map[int64]*exporterNode, error) {
	built := make(map[int64]*exporterNode, len(wanted))
	for pipelineID, pipelineCfg := range set.PipelineConfigs {
		pipe := g.pipelines[pipelineID]
		for _, exprID := range pipelineCfg.Exporters {
			if set.ConnectorBuilder.IsConfigured(exprID) || !wanted[newExporterNode(pipelineID.Signal(), exprID).ID()] {
				continue
			}
			en := g.createExporter(pipelineID, exprID)
			pipe.exporters[en.ID()] = en
			g.componentGraph.SetEdge(g.componentGraph.NewEdge(pipe.fanOutNode, en))
			built[en.ID()] = en
		}
	}
	for _, nodeID := range sortedNodeIDs(built) {
		en := built[nodeID]
		if err := en.buildComponent(ctx, set.Telemetry, set.BuildInfo, set.ExporterBuilder); err != nil {
			return nil, fmt.Errorf("failed to build exporter %q: %w", en.componentID, err)
		}
	}
	return built, nil
}

// sortedNodeIDs returns the keys of m in ascending order.
func sortedNodeIDs[V any](m map[int64]V) []int64 {
	ids := make([]int64, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
