// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package memorylimiterextension // import "go.opentelemetry.io/collector/extension/memorylimiterextension"

import (
	"fmt"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension/memorylimiterextension/internal/metadata"
)

// MemoryLimiter is the interface exposed by the memory limiter extension to other components.
// Receivers, including pull-based ones that do not use gRPC or HTTP, can use it to check
// whether global memory pressure requires them to back off.
type MemoryLimiter interface {
	// MustRefuse returns true if the caller should deny new work because memory has reached
	// its configured limits.
	MustRefuse() bool
}

var _ MemoryLimiter = (*memoryLimiterExtension)(nil)

// defaultID is the component ID of the memory limiter extension with no name suffix.
var defaultID = component.NewID(metadata.Type)

// GetMemoryLimiter looks up the memory limiter extension (with the default ID "memory_limiter")
// from host. It returns an error if no such extension is loaded or if it does not implement
// MemoryLimiter.
func GetMemoryLimiter(host component.Host) (MemoryLimiter, error) {
	ext, ok := host.GetExtensions()[defaultID]
	if !ok {
		return nil, fmt.Errorf("extension %q not found", defaultID)
	}
	ml, ok := ext.(MemoryLimiter)
	if !ok {
		return nil, fmt.Errorf("extension %q does not implement MemoryLimiter", defaultID)
	}
	return ml, nil
}
