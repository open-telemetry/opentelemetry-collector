// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatchprocessor // import "go.opentelemetry.io/collector/processor/queuebatchprocessor"

import (
	"go.opentelemetry.io/collector/component"
)

var _ component.Config = (*Config)(nil)
