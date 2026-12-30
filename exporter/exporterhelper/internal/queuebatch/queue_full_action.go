// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"

import "fmt"

// QueueFullAction defines what happens to a request that does not fit in the queue.
type QueueFullAction string

const (
	// QueueFullActionReject returns an error to the caller.
	QueueFullActionReject QueueFullAction = "reject"
	// QueueFullActionBlock blocks the caller until there is space in the queue.
	QueueFullActionBlock QueueFullAction = "block"
	// QueueFullActionDrop drops the request and returns no error to the caller.
	QueueFullActionDrop QueueFullAction = "drop"
)

// Validate checks that the action is known. An empty action is valid and means it is not set.
func (a QueueFullAction) Validate() error {
	switch a {
	case "", QueueFullActionReject, QueueFullActionBlock, QueueFullActionDrop:
		return nil
	default:
		return fmt.Errorf("invalid value %q, must be one of `reject`, `block` or `drop`", string(a))
	}
}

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
