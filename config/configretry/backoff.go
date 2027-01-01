// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configretry // import "go.opentelemetry.io/collector/config/configretry"

//go:generate mdatagen metadata.yaml

import (
	"errors"
	"math"
)

func validateMaxElapsedTime(bs *BackOffConfig) error {
	if math.IsNaN(bs.Multiplier) || math.IsInf(bs.Multiplier, 0) {
		return errors.New("'multiplier' must be a finite number")
	}
	if math.IsNaN(bs.RandomizationFactor) || math.IsInf(bs.RandomizationFactor, 0) {
		return errors.New("'randomization_factor' must be a finite number")
	}
	if bs.MaxElapsedTime > 0 {
		if bs.MaxElapsedTime < bs.InitialInterval {
			return errors.New("'max_elapsed_time' must not be less than 'initial_interval'")
		}
		if bs.MaxElapsedTime < bs.MaxInterval {
			return errors.New("'max_elapsed_time' must not be less than 'max_interval'")
		}
	}
	return nil
}
