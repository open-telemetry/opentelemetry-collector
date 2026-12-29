// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package receiverextensions // import "go.opentelemetry.io/collector/otelcol/internal/receiverextensions"

import (
	"fmt"
	"slices"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/xreceiver"
	"go.opentelemetry.io/collector/service/pipelines"
)

// Validate runs the validators registered with
// xreceiver.WithValidateWithExtensions for receivers used in pipelines, in a
// deterministic order. Only extensions enabled in service::extensions are
// resolvable, matching what is available when the receivers start.
//
// Factories that do not implement xreceiver.ExtensionsValidator, including
// wrappers that do not forward it, are skipped because no validator is
// reachable.
func Validate(
	receivers map[component.ID]component.Config,
	extensions map[component.ID]component.Config,
	enabledExtensions []component.ID,
	pipelineCfgs pipelines.Config,
	factories map[component.Type]receiver.Factory,
) error {
	enabled := make(map[component.ID]struct{}, len(enabledExtensions))
	for _, id := range enabledExtensions {
		enabled[id] = struct{}{}
	}
	resolve := func(id component.ID) (component.Config, bool) {
		if _, ok := enabled[id]; !ok {
			return nil, false
		}
		ext, ok := extensions[id]
		return ext, ok
	}

	var ids []component.ID
	for _, pipeline := range pipelineCfgs {
		for _, id := range pipeline.Receivers {
			if _, ok := receivers[id]; ok {
				ids = append(ids, id)
			}
		}
	}
	slices.SortFunc(ids, func(a, b component.ID) int {
		return strings.Compare(a.String(), b.String())
	})
	ids = slices.Compact(ids)

	for _, id := range ids {
		validator, ok := factories[id.Type()].(xreceiver.ExtensionsValidator)
		if !ok {
			continue
		}
		if err := validator.ValidateWithExtensions(receivers[id], resolve); err != nil {
			return fmt.Errorf("receivers::%s: %w", id, err)
		}
	}
	return nil
}
