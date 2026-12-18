// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package xexporter // import "go.opentelemetry.io/collector/exporter/xexporter"

import "go.opentelemetry.io/collector/exporter/xexporter/internal/metadata"

// QueueBatchEnabledFeatureGate is the pkg.exporterhelper.queueBatchEnabled feature gate.
// When enabled, the default sending queue configuration of exporters has batching enabled.
// See https://github.com/open-telemetry/opentelemetry-collector/blob/main/docs/rfcs/batching-migration.md.
var QueueBatchEnabledFeatureGate = metadata.PkgExporterhelperQueueBatchEnabledFeatureGate
