// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package supportbundle // import "go.opentelemetry.io/collector/extension/zpagesextension/internal/supportbundle"

import (
	"context"
	"fmt"
	"runtime/debug"
)

// BuildInfoName is the name of the build_info gatherer.
const BuildInfoName = "build_info"

// BuildInfoGatherer collects the Go module versions and build settings of the
// binary.
type BuildInfoGatherer struct {
	// Read returns the build info. Tests replace it.
	Read func() (*debug.BuildInfo, bool)
}

func (BuildInfoGatherer) Name() string { return BuildInfoName }

func (g BuildInfoGatherer) Gather(context.Context) ([]File, error) {
	read := g.Read
	if read == nil {
		read = debug.ReadBuildInfo
	}
	bi, ok := read()
	if !ok {
		return nil, fmt.Errorf("the binary has no build info: %w", ErrUnavailable)
	}
	// Tools can read this text back into a BuildInfo with debug.ParseBuildInfo.
	// See https://pkg.go.dev/runtime/debug#ParseBuildInfo.
	return []File{{Path: "build_info.txt", Content: []byte(bi.String())}}, nil
}
