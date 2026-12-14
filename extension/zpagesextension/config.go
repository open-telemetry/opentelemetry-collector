// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package zpagesextension // import "go.opentelemetry.io/collector/extension/zpagesextension"

import (
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/collector/component"
)

// PProfConfig has the configuration for the pprof gatherer.
type PProfConfig struct {
	// prevent unkeyed literal initialization
	_ struct{}
}

func newDefaultPProfConfig() PProfConfig {
	return PProfConfig{}
}

// FeatureGatesConfig has the configuration for the feature_gates gatherer.
type FeatureGatesConfig struct {
	// prevent unkeyed literal initialization
	_ struct{}
}

func newDefaultFeatureGatesConfig() FeatureGatesConfig {
	return FeatureGatesConfig{}
}

// BuildInfoConfig has the configuration for the build_info gatherer.
type BuildInfoConfig struct {
	// prevent unkeyed literal initialization
	_ struct{}
}

func newDefaultBuildInfoConfig() BuildInfoConfig {
	return BuildInfoConfig{}
}

var _ component.Config = (*Config)(nil)

// validateConfig checks if the extension configuration is valid.
func validateConfig(cfg *Config) error {
	if cfg.ServerConfig.NetAddr.Endpoint == "" {
		return errors.New("\"endpoint\" is required when using the \"zpages\" extension")
	}
	return nil
}

// validateArchiveName checks if the support bundle archive name is valid.
func validateArchiveName(archiveName string) error {
	if archiveName != "" && !validFileName(archiveName) {
		return fmt.Errorf("\"archive_name\" must contain only letters, digits, \".\", \"_\" and \"-\", got %q", archiveName)
	}
	return nil
}

// validFileName reports whether name is safe as the one top directory of the
// archive and in the download file name. The small character set keeps the
// name the same on all operating systems and in HTTP headers.
func validFileName(name string) bool {
	return name != "" && name != "." && name != ".." && strings.Trim(name, fileNameChars) == ""
}

const fileNameChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
