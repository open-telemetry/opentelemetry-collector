// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"

const (
	// QueueFullActionReject returns an error to the caller.
	QueueFullActionReject QueueFullAction = "reject"
	// QueueFullActionBlock blocks the caller until there is space in the queue.
	QueueFullActionBlock QueueFullAction = "block"
	// QueueFullActionDrop drops the request and returns no error to the caller.
	QueueFullActionDrop QueueFullAction = "drop"
)

// queueFullAction resolves OnQueueFull, falling back to BlockOnOverflow if it is not set.
func (cfg *Config) queueFullAction() QueueFullAction {
	switch {
	case cfg.OnQueueFull != "":
		return cfg.OnQueueFull
	case cfg.BlockOnOverflow:
		return QueueFullActionBlock
	default:
		return QueueFullActionReject
	}
}
