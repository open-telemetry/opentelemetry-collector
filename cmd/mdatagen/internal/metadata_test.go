// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/cmd/mdatagen/internal/cfggen"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/internal/schemagen"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		wantErr string
	}{
		{
			name:    "testdata/no_type.yaml",
			wantErr: "missing type",
		},
		{
			name:    "testdata/no_status.yaml",
			wantErr: "missing status",
		},
		{
			name:    "testdata/invalid_generated_package_name_traversal.yaml",
			wantErr: `invalid generated_package_name "../../outside": must be a valid Go identifier`,
		},
		{
			name:    "testdata/invalid_generated_package_name_comment.yaml",
			wantErr: "invalid generated_package_name",
		},
		{
			name:    "testdata/invalid_generated_package_name_newline.yaml",
			wantErr: "invalid generated_package_name",
		},
		{
			name:    "testdata/invalid_generated_package_name_keyword.yaml",
			wantErr: `invalid generated_package_name "func"`,
		},
		{
			name:    "testdata/no_class.yaml",
			wantErr: "missing class",
		},
		{
			name:    "testdata/invalid_class.yaml",
			wantErr: "invalid class: incorrectclass",
		},
		{
			name:    "testdata/no_stability.yaml",
			wantErr: "missing stability",
		},
		{
			name:    "testdata/no_deprecation_info.yaml",
			wantErr: "deprecated component missing deprecation date and migration guide for traces",
		},
		{
			name:    "testdata/no_deprecation_date_info.yaml",
			wantErr: "deprecated component missing date in YYYY-MM-DD format: traces",
		},
		{
			name:    "testdata/both_platform_fields.yaml",
			wantErr: "supported_platforms and unsupported_platforms cannot both be specified",
		},
		{
			name:    "testdata/no_deprecation_migration_info.yaml",
			wantErr: "deprecated component missing migration guide: traces",
		},
		{
			name:    "testdata/deprecation_info_invalid_date.yaml",
			wantErr: "deprecated component missing valid date in YYYY-MM-DD format: traces",
		},
		{
			name:    "testdata/invalid_stability.yaml",
			wantErr: "decoding failed due to the following error(s):\n\n'status.stability' unsupported stability level: \"incorrectstability\"",
		},
		{
			name:    "testdata/no_stability_component.yaml",
			wantErr: "missing component for stability: Beta",
		},
		{
			name:    "testdata/invalid_stability_component.yaml",
			wantErr: "invalid component: incorrectcomponent",
		},
		{
			name:    "testdata/no_description_rattr.yaml",
			wantErr: "empty description for resource attribute: string.resource.attr",
		},
		{
			name:    "testdata/no_type_rattr.yaml",
			wantErr: "empty type for resource attribute: string.resource.attr",
		},
		{
			name:    "testdata/rattr_stability_valid.yaml",
			wantErr: "",
		},
		{
			name:    "testdata/invalid_rattr_stability.yaml",
			wantErr: `unsupported stability level: "test42"`,
		},
		{
			name:    "testdata/no_metric_description.yaml",
			wantErr: "metric \"default.metric\": missing metric description",
		},
		{
			name:    "testdata/events/no_description.yaml",
			wantErr: "event \"default.event\": missing event description",
		},
		{
			name:    "testdata/no_metric_unit.yaml",
			wantErr: "metric \"default.metric\": missing metric unit",
		},
		{
			name: "testdata/no_metric_type.yaml",
			wantErr: "metric \"system.cpu.time\": missing metric type key, " +
				"one of the following has to be specified: sum, gauge, histogram",
		},
		{
			name: "testdata/two_metric_types.yaml",
			wantErr: "metric \"system.cpu.time\": more than one metric type keys, " +
				"only one of the following has to be specified: sum, gauge, histogram",
		},
		{
			name:    "testdata/invalid_input_type.yaml",
			wantErr: "metric \"system.cpu.time\": invalid `input_type` value \"double\", must be \"\" or \"string\"",
		},
		{
			name:    "testdata/unknown_metric_attribute.yaml",
			wantErr: "metric \"system.cpu.time\" refers to undefined attributes: [missing]",
		},
		{
			name:    "testdata/events/unknown_attribute.yaml",
			wantErr: "event \"system.event\" refers to undefined attributes: [missing]",
		},
		{
			name:    "testdata/unused_attribute.yaml",
			wantErr: "unused attributes: [unused_attr]",
		},
		{
			name:    "testdata/no_description_attr.yaml",
			wantErr: "missing attribute description for: string_attr",
		},
		{
			name:    "testdata/no_type_attr.yaml",
			wantErr: "empty type for attribute: used_attr",
		},
		{
			name:    "testdata/entity_undefined_id_attribute.yaml",
			wantErr: `entity "host": identity refers to undefined resource attribute: host.missing`,
		},
		{
			name:    "testdata/entity_undefined_description_attribute.yaml",
			wantErr: `entity "host": description refers to undefined resource attribute: host.missing`,
		},
		{
			name:    "testdata/entity_empty_id_attributes.yaml",
			wantErr: `entity "host": identity is required`,
		},
		{
			name:    "testdata/entity_duplicate_attributes.yaml",
			wantErr: `attribute host.name is already used by entity`,
		},
		{
			name:    "testdata/entity_duplicate_types.yaml",
			wantErr: `duplicate entity type: host`,
		},
		{
			name:    "testdata/invalid_entity_stability.yaml",
			wantErr: `unsupported stability level: "stable42"`,
		},
		{
			name:    "testdata/entity_relationships_bidirectional.yaml",
			wantErr: `duplicate relationship to target "k8s.replicaset" (only one relationship allowed between two entities)`,
		},
		{
			name:    "testdata/entity_relationships_empty_type.yaml",
			wantErr: `entity "k8s.pod": relationship type cannot be empty`,
		},
		{
			name:    "testdata/entity_relationships_empty_target.yaml",
			wantErr: `entity "k8s.pod": relationship target cannot be empty`,
		},
		{
			name:    "testdata/entity_relationships_undefined_target.yaml",
			wantErr: `entity "k8s.pod": relationship target "k8s.replicaset" does not exist`,
		},
		{
			name:    "testdata/entity_metric_missing_association.yaml",
			wantErr: `metric "host.cpu.time": entity is required when entities are defined`,
		},
		{
			name:    "testdata/entity_event_missing_association.yaml",
			wantErr: `event "host.restart": entity is required when entities are defined`,
		},
		{
			name:    "testdata/entity_undefined_reference.yaml",
			wantErr: `metric "host.cpu.time": entity refers to undefined entity type: undefined_entity`,
		},
		{
			name:    "testdata/entity_single_metric_missing_association.yaml",
			wantErr: `metric "host.cpu.time": entity is required when entities are defined`,
		},
		{
			name:    "testdata/entity_metrics_events_valid.yaml",
			wantErr: "",
		},
		{
			name:    "testdata/no_stability_noncomponent.yaml",
			wantErr: "",
		},
		{
			name:    "testdata/internal_class_no_stability.yaml",
			wantErr: "",
		},
		{
			name:    "testdata/versioned_metric.yaml",
			wantErr: "",
		},
		{
			name:    "testdata/validate_migrations_error.yaml",
			wantErr: "metric \"system.cpu.time\": migration.to refers to undefined metric \"system.cpu.time@v1\"\nfeature gate \"versioned.metrics.DontEmitV0SystemConventions\": ID must be prefixed with \"receiver.test_versioned.\"\nfeature gate \"versioned.metrics.EmitV1SystemConventions\": ID must be prefixed with \"receiver.test_versioned.\"",
		},
		{
			name:    "testdata/validate_migrations_independent_value_same_name.yaml",
			wantErr: `metric "system.memory.utilization": migration.independent_value requires the target metric "system.memory.utilization@v1" to have a different emitted name`,
		},
		{
			name:    "testdata/validate_migrations_emitted_name_config_key_not_unique.yaml",
			wantErr: `metric "system.memory.limit_utilization": migration.emitted_name_config_key requires the emitted name of "system.memory.limit.utilization@v1" to be unique, but it is shared with "system.memory.limit.utilization"`,
		},
		{
			name:    "testdata/feature_gates.yaml",
			wantErr: "",
		},
		{
			name:    "testdata/feature_gates_not_sorted.yaml",
			wantErr: "feature gates must be sorted by ID",
		},
		{
			name:    "testdata/context_propagation_not_processor.yaml",
			wantErr: "tests::skip_context_propagation is only supported for processors",
		},
		{
			name:    "testdata/context_propagation_with_consumer_error.yaml",
			wantErr: "tests::expect_consumer_error requires tests::skip_context_propagation:true for processors",
		},
		{
			name:    "testdata/with_tests_processor.yaml",
			wantErr: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadMetadata(tt.name)
			if tt.wantErr != "" {
				require.Error(t, err)
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestLoadMetadataContextPropagation(t *testing.T) {
	md, err := LoadMetadata("testdata/with_tests_processor.yaml")
	require.NoError(t, err)
	require.False(t, md.Tests.SkipContextPropagation)

	md, err = LoadMetadata("testdata/skip_context_propagation.yaml")
	require.NoError(t, err)
	require.True(t, md.Tests.SkipContextPropagation)
}

func TestDeprecatedValidate(t *testing.T) {
	tests := []struct {
		name    string
		d       Deprecated
		wantErr string
	}{
		{
			name:    "empty since",
			d:       Deprecated{Since: ""},
			wantErr: "deprecated.since must be set",
		},
		{
			name:    "whitespace since",
			d:       Deprecated{Since: "   "},
			wantErr: "deprecated.since must be set",
		},
		{
			name:    "whitespace-only note",
			d:       Deprecated{Since: "1.0.0", Note: "   "},
			wantErr: "deprecated.note must not be empty",
		},
		{
			name: "valid, no note",
			d:    Deprecated{Since: "1.0.0"},
		},
		{
			name: "valid with note",
			d:    Deprecated{Since: "1.0.0", Note: "use X instead"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.d.validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestSupportsSignal(t *testing.T) {
	md := Metadata{}
	assert.False(t, md.supportsSignal("logs"))
}

func TestCodeCovID(t *testing.T) {
	tests := []struct {
		md   Metadata
		want string
	}{
		{
			md: Metadata{
				Type: "aes",
				Status: &Status{
					Class:              "provider",
					CodeCovComponentID: "my_custom_id",
				},
			},
			want: "my_custom_id",
		},
		{
			md: Metadata{
				Type: "count",
				Status: &Status{
					Class: "connector",
				},
			},
			want: "connector_count",
		},
		{
			md: Metadata{
				Type: "file",
				Status: &Status{
					Class: "exporter",
				},
			},
			want: "exporter_file",
		},
		{
			md: Metadata{
				Type: "file_log_thing",
				Status: &Status{
					Class: "exporter",
				},
			},
			want: "exporter_filelogthing",
		},
		{
			md: Metadata{
				Type: "nil_status",
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.md.Type, func(t *testing.T) {
			got := tt.md.GetCodeCovComponentID()
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestGetCodeownersURL(t *testing.T) {
	tests := []struct {
		name string
		md   Metadata
		want string
	}{
		{
			name: "custom url overrides github project",
			md: Metadata{
				GithubProject: "open-telemetry/opentelemetry-lambda",
				Status: &Status{
					Codeowners: &Codeowners{
						URL: "https://github.com/open-telemetry/opentelemetry-lambda/blob/main/CONTRIBUTING.md",
					},
				},
			},
			want: "https://github.com/open-telemetry/opentelemetry-lambda/blob/main/CONTRIBUTING.md",
		},
		{
			name: "empty github project uses default url",
			md:   Metadata{},
			want: defaultCodeownersURL,
		},
		{
			name: "collector github project uses default url",
			md: Metadata{
				GithubProject: "open-telemetry/opentelemetry-collector",
			},
			want: defaultCodeownersURL,
		},
		{
			name: "collector-contrib github project uses default url",
			md: Metadata{
				GithubProject: "open-telemetry/opentelemetry-collector-contrib",
			},
			want: defaultCodeownersURL,
		},
		{
			name: "external github project without custom url returns empty",
			md: Metadata{
				GithubProject: "open-telemetry/opentelemetry-lambda",
				Status: &Status{
					Codeowners: &Codeowners{
						Active: []string{"foo"},
					},
				},
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.md.GetCodeownersURL())
		})
	}
}

func TestAttributeRequirementLevel(t *testing.T) {
	tests := []struct {
		name             string
		requirementLevel AttributeRequirementLevel
		wantConditional  bool
	}{
		{
			name:             "required",
			requirementLevel: AttributeRequirementLevelRequired,
			wantConditional:  false,
		},
		{
			name:             "conditionally_required",
			requirementLevel: AttributeRequirementLevelConditionallyRequired,
			wantConditional:  true,
		},
		{
			name:             "recommended",
			requirementLevel: AttributeRequirementLevelRecommended,
			wantConditional:  false,
		},
		{
			name:             "opt_in",
			requirementLevel: AttributeRequirementLevelOptIn,
			wantConditional:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attr := Attribute{RequirementLevel: tt.requirementLevel}
			assert.Equal(t, tt.wantConditional, attr.IsConditional())
		})
	}
}

func TestAttributeRequirementLevelUnmarshalText(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    AttributeRequirementLevel
		wantErr bool
	}{
		{
			name:  "required",
			input: "required",
			want:  AttributeRequirementLevelRequired,
		},
		{
			name:  "conditionally_required",
			input: "conditionally_required",
			want:  AttributeRequirementLevelConditionallyRequired,
		},
		{
			name:  "recommended",
			input: "recommended",
			want:  AttributeRequirementLevelRecommended,
		},
		{
			name:  "opt_in",
			input: "opt_in",
			want:  AttributeRequirementLevelOptIn,
		},
		{
			name:  "empty defaults to recommended",
			input: "",
			want:  AttributeRequirementLevelRecommended,
		},
		{
			name:    "invalid value",
			input:   "invalid",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rl AttributeRequirementLevel
			err := rl.UnmarshalText([]byte(tt.input))
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, rl)
		})
	}
}

func TestValidateMigrations(t *testing.T) {
	tests := []struct {
		name         string
		featureGates []FeatureGate
		metrics      map[MetricName]Metric
		wantErr      string
	}{
		{
			name: "valid metric no migration returns no error",
			featureGates: []FeatureGate{
				{
					ID:           "test.migration",
					Description:  "Test migration gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
			},
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
				},
			},
		},
		{
			name: "valid metric and migration returns no error",
			featureGates: []FeatureGate{
				{
					ID:           "DontEmitV0SystemConventions",
					Description:  "Test disable gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
				{
					ID:           "EmitV1SystemConventions",
					Description:  "Test emit gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
			},
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
					Migration: &MetricMigration{
						To: MetricName("test.migration"),
						ThroughGates: MigrationGates{
							DisableOld: FeatureGateID("DontEmitV0SystemConventions"),
							EnableNew:  FeatureGateID("EmitV1SystemConventions"),
						},
					},
				},
				"test.migration": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
				},
			},
		},
		{
			name: "migration to undefined metric returns error",
			featureGates: []FeatureGate{
				{
					ID:           "DontEmitV0SystemConventions",
					Description:  "Test disable gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
				{
					ID:           "EmitV1SystemConventions",
					Description:  "Test emit gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
			},
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
					Migration: &MetricMigration{
						To: MetricName("invalid.metric"),
						ThroughGates: MigrationGates{
							DisableOld: FeatureGateID("DontEmitV0SystemConventions"),
							EnableNew:  FeatureGateID("EmitV1SystemConventions"),
						},
					},
				},
			},
			wantErr: "metric \"test.metric\": migration.to refers to undefined metric \"invalid.metric\"",
		},
		{
			name: "migration with undefined feature gates returns error",
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
					Migration: &MetricMigration{
						To: MetricName("test.migration"),
						ThroughGates: MigrationGates{
							DisableOld: FeatureGateID("DontEmitV0SystemConventions"),
							EnableNew:  FeatureGateID("EmitV1SystemConventions"),
						},
					},
				},
				"test.migration": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
				},
			},
			wantErr: "metric \"test.metric\": migration.through_gates.disable_old must reference an existing feature gate\nmetric \"test.metric\": migration.through_gates.enable_new must reference an existing feature gate",
		},
		{
			name: "migration with only enable_new gate undefined returns error",
			featureGates: []FeatureGate{
				{
					ID:           "DontEmitV0SystemConventions",
					Description:  "Test disable gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
			},
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
					Migration: &MetricMigration{
						To: MetricName("test.migration"),
						ThroughGates: MigrationGates{
							DisableOld: FeatureGateID("DontEmitV0SystemConventions"),
							EnableNew:  FeatureGateID("EmitV1SystemConventions"),
						},
					},
				},
				"test.migration": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
				},
			},
			wantErr: "metric \"test.metric\": migration.through_gates.enable_new must reference an existing feature gate",
		},
		{
			name: "migration with only disable_old gate undefined returns error",
			featureGates: []FeatureGate{
				{
					ID:           "EmitV1SystemConventions",
					Description:  "Test emit gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
			},
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
					Migration: &MetricMigration{
						To: MetricName("test.migration"),
						ThroughGates: MigrationGates{
							DisableOld: FeatureGateID("DontEmitV0SystemConventions"),
							EnableNew:  FeatureGateID("EmitV1SystemConventions"),
						},
					},
				},
				"test.migration": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
				},
			},
			wantErr: "metric \"test.metric\": migration.through_gates.disable_old must reference an existing feature gate",
		},
		{
			name: "migration to self returns error",
			featureGates: []FeatureGate{
				{
					ID:           "DontEmitV0SystemConventions",
					Description:  "Test disable gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
				{
					ID:           "EmitV1SystemConventions",
					Description:  "Test emit gate",
					Stage:        FeatureGateStageAlpha,
					FromVersion:  "v0.100.0",
					ReferenceURL: "https://example.com",
				},
			},
			metrics: map[MetricName]Metric{
				"test.metric": {
					Signal: Signal{
						Enabled:               true,
						Description:           "Monotonic cumulative sum int metric enabled by default.",
						ExtendedDocumentation: "The metric will be become optional soon.",
						Stability:             component.StabilityLevelAlpha,
						Warnings: Warnings{
							IfEnabledNotSet: "This metric will be disabled by default soon.",
						},
						Attributes: []AttributeName{"string_attr", "overridden_int_attr"},
					},
					Unit: new("s"),
					Sum: &Sum{
						MetricValueType:        MetricValueType{pmetric.NumberDataPointValueTypeInt},
						AggregationTemporality: AggregationTemporality{Aggregation: pmetric.AggregationTemporalityCumulative},
						Mono:                   Mono{Monotonic: true},
					},
					Migration: &MetricMigration{
						To: MetricName("test.metric"),
						ThroughGates: MigrationGates{
							DisableOld: FeatureGateID("DontEmitV0SystemConventions"),
							EnableNew:  FeatureGateID("EmitV1SystemConventions"),
						},
					},
				},
			},
			wantErr: "metric \"test.metric\": migration.to must not reference itself \"test.metric\"",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &Metadata{
				FeatureGates: tt.featureGates,
				Metrics:      tt.metrics,
			}
			err := md.validateMigrations()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateFeatureGates(t *testing.T) {
	tests := []struct {
		name        string
		featureGate FeatureGate
		wantErr     string
	}{
		{
			name: "valid alpha gate",
			featureGate: FeatureGate{
				ID:           "component.feature",
				Description:  "Test feature gate",
				Stage:        FeatureGateStageAlpha,
				FromVersion:  "v0.100.0",
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
			},
		},
		{
			name: "valid gate with underscore",
			featureGate: FeatureGate{
				ID:           "component_underscore.alpha",
				Description:  "Feature gate with underscore",
				Stage:        FeatureGateStageAlpha,
				FromVersion:  "v0.90.0",
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
			},
		},
		{
			name: "valid stable gate with to_version",
			featureGate: FeatureGate{
				ID:           "component.stable",
				Description:  "Stable feature gate",
				Stage:        FeatureGateStageStable,
				FromVersion:  "v0.90.0",
				ToVersion:    "v0.95.0",
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
			},
		},
		{
			name: "empty description",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Stage:       FeatureGateStageAlpha,
				FromVersion: "v0.100.0",
			},
			wantErr: `description is required`,
		},
		{
			name: "invalid stage",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       "invalid",
				FromVersion: "v0.100.0",
			},
			wantErr: `invalid stage "invalid"`,
		},
		{
			name: "missing from_version",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageAlpha,
			},
			wantErr: `from_version is required`,
		},
		{
			name: "from_version without v prefix",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageAlpha,
				FromVersion: "0.100.0",
			},
			wantErr: `from_version "0.100.0" must start with 'v'`,
		},
		{
			name: "to_version without v prefix",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageStable,
				FromVersion: "v0.90.0",
				ToVersion:   "0.95.0",
			},
			wantErr: `to_version "0.95.0" must start with 'v'`,
		},
		{
			name: "stable gate missing to_version",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageStable,
				FromVersion: "v0.90.0",
			},
			wantErr: `to_version is required for stable stage gates`,
		},
		{
			name: "deprecated gate missing to_version",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageDeprecated,
				FromVersion: "v0.90.0",
			},
			wantErr: `to_version is required for deprecated stage gates`,
		},
		{
			name: "non-stable or deprecated gate with a to_version",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageBeta,
				FromVersion: "v0.90.0",
				ToVersion:   "v0.91.0",
			},
			wantErr: `to_version is not supported for the beta stage`,
		},
		{
			name: "missing reference_url",
			featureGate: FeatureGate{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageAlpha,
				FromVersion: "v0.100.0",
			},
			wantErr: `reference_url is required`,
		},
		{
			name: "non-issue reference_url ignored when strict validation is skipped",
			featureGate: FeatureGate{
				ID:                   "component.feature",
				Description:          "Test feature",
				Stage:                FeatureGateStageAlpha,
				FromVersion:          "v0.100.0",
				ReferenceURL:         "https://example.com",
				SkipStrictValidation: true,
			},
		},
		{
			name: "reference_url is not a GitHub issue",
			featureGate: FeatureGate{
				ID:           "component.feature",
				Description:  "Test feature",
				Stage:        FeatureGateStageAlpha,
				FromVersion:  "v0.100.0",
				ReferenceURL: "https://example.com",
			},
			wantErr: `must be a GitHub issue URL`,
		},
		{
			name: "reference_url is a GitHub pull request",
			featureGate: FeatureGate{
				ID:           "component.feature",
				Description:  "Test feature",
				Stage:        FeatureGateStageAlpha,
				FromVersion:  "v0.100.0",
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/pull/12345",
			},
			wantErr: `must be a GitHub issue URL`,
		},
		{
			name: "invalid characters in ID",
			featureGate: FeatureGate{
				ID:           "component.feature@invalid",
				Description:  "Test feature",
				Stage:        FeatureGateStageAlpha,
				FromVersion:  "v0.100.0",
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
			},
			wantErr: `ID contains invalid characters`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &Metadata{
				FeatureGates: []FeatureGate{tt.featureGate},
			}
			err := md.validateFeatureGates()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateFeatureGatesEmptyID(t *testing.T) {
	md := &Metadata{
		FeatureGates: []FeatureGate{
			{
				Description: "Test",
				Stage:       FeatureGateStageAlpha,
			},
		},
	}
	err := md.validateFeatureGates()
	require.Error(t, err)
	assert.ErrorContains(t, err, "ID cannot be empty")
}

func TestValidateFeatureGatesDuplicateID(t *testing.T) {
	md := &Metadata{
		FeatureGates: []FeatureGate{
			{
				ID:          "component.feature",
				Description: "Test feature",
				Stage:       FeatureGateStageAlpha,
			},
			{
				ID:          "component.feature",
				Description: "Duplicate feature",
				Stage:       FeatureGateStageAlpha,
			},
		},
	}
	err := md.validateFeatureGates()
	require.Error(t, err)
	assert.ErrorContains(t, err, "duplicate ID")
}

func TestValidateFeatureGatesIDPrefix(t *testing.T) {
	tests := []struct {
		name       string
		gateID     FeatureGateID
		skipStrict bool
		wantErr    string
	}{
		{
			name:   "valid prefix",
			gateID: "receiver.otlp.example",
		},
		{
			name:    "missing prefix",
			gateID:  "example",
			wantErr: `ID must be prefixed with "receiver.otlp."`,
		},
		{
			name:    "wrong class",
			gateID:  "exporter.otlp.example",
			wantErr: `ID must be prefixed with "receiver.otlp."`,
		},
		{
			name:    "prefix without trailing segment",
			gateID:  "receiver.otlp",
			wantErr: `ID must be prefixed with "receiver.otlp."`,
		},
		{
			name:       "prefix not enforced when gate skips strict validation",
			gateID:     "example",
			skipStrict: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &Metadata{
				Type:   "otlp",
				Status: &Status{Class: "receiver"},
				FeatureGates: []FeatureGate{
					{
						ID:                   tt.gateID,
						Description:          "Test feature",
						Stage:                FeatureGateStageAlpha,
						FromVersion:          "v0.100.0",
						ReferenceURL:         "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
						SkipStrictValidation: tt.skipStrict,
					},
				},
			}
			err := md.validateFeatureGates()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateFeatureGatesNotSorted(t *testing.T) {
	md := &Metadata{
		FeatureGates: []FeatureGate{
			{
				ID:           "component.zebra",
				Description:  "Test feature",
				Stage:        FeatureGateStageAlpha,
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
			},
			{
				ID:           "component.alpha",
				Description:  "Another feature",
				Stage:        FeatureGateStageAlpha,
				ReferenceURL: "https://github.com/open-telemetry/opentelemetry-collector/issues/12345",
			},
		},
	}
	err := md.validateFeatureGates()
	require.Error(t, err)
	assert.ErrorContains(t, err, "feature gates must be sorted by ID")
}

func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  *cfggen.ConfigMetadata
		wantErr bool
	}{
		{
			name: "valid config",
			config: &cfggen.ConfigMetadata{
				Type: "object",
				Properties: map[string]*schemagen.ConfigMetadata{
					"embedded": {
						Ref: "component.config",
					},
				},
			},
			wantErr: false,
		},
		{
			name:    "no config defined",
			config:  nil,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &Metadata{
				Type:         "test",
				SendingQueue: &SendingQueue{Support: SendingQueueSupportDefault},
				Status: &Status{
					Class: "exporter",
					Stability: StabilityMap{
						6: {"traces"},
					},
				},
				ConfigsMetadata: &cfggen.ConfigsMetadata{
					Config: tt.config,
				},
			}
			err := md.Validate()
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateSendingQueueDefaultsForExporters(t *testing.T) {
	md := Metadata{Status: &Status{Class: "exporter"}}

	require.NoError(t, md.validateSendingQueue())
	require.True(t, md.SendingQueue.IsOmitted())
	require.True(t, md.SendingQueue.IsImplicit())
}

func TestValidateSendingQueueOptOutForExporters(t *testing.T) {
	t.Setenv(sendingQueueOptOutEnvVar, "true")

	md := Metadata{Status: &Status{Class: "exporter"}}

	require.NoError(t, md.validateSendingQueue())
	require.Equal(t, &SendingQueue{Support: SendingQueueSupportDefault}, md.SendingQueue)
	require.False(t, md.SendingQueue.IsImplicit())
}

func TestValidateSendingQueueRejectsNonExporter(t *testing.T) {
	md := Metadata{
		Status:       &Status{Class: "receiver"},
		SendingQueue: &SendingQueue{},
	}

	require.EqualError(t, md.validateSendingQueue(), "sending_queue is only valid for exporters")
}

func TestValidateIncludesSendingQueueErrors(t *testing.T) {
	md := Metadata{
		Type: "test",
		Status: &Status{
			Class:     "receiver",
			Stability: StabilityMap{component.StabilityLevelBeta: {"metrics"}},
		},
		SendingQueue: &SendingQueue{},
	}

	require.ErrorContains(t, md.Validate(), "sending_queue is only valid for exporters")
}

func TestAttributeTestValueEnum(t *testing.T) {
	tests := []struct {
		name         string
		enum         []string
		wantTestVal  string
		wantTestVal2 string
	}{
		{
			name:         "nil enum",
			enum:         nil,
			wantTestVal:  `"mode-val"`,
			wantTestVal2: `"mode-val-2"`,
		},
		{
			name:         "empty enum",
			enum:         []string{},
			wantTestVal:  `"mode-val"`,
			wantTestVal2: `"mode-val-2"`,
		},
		{
			name:         "single element enum",
			enum:         []string{"default"},
			wantTestVal:  `"default"`,
			wantTestVal2: `"default"`,
		},
		{
			name:         "multi element enum",
			enum:         []string{"first", "second", "third"},
			wantTestVal:  `"first"`,
			wantTestVal2: `"second"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attr := Attribute{FullName: "mode", Enum: tt.enum, Type: ValueType{ValueType: pcommon.ValueTypeStr}}
			assert.Equal(t, tt.wantTestVal, attr.TestValue())
			assert.Equal(t, tt.wantTestVal2, attr.TestValueTwo())
		})
	}
}

func TestMigrationTargetHelpers(t *testing.T) {
	md := &Metadata{
		Metrics: map[MetricName]Metric{
			"legacy.plain":         {Migration: &MetricMigration{To: "target.plain@v1"}},
			"target.plain@v1":      {},
			"legacy.opt_in":        {Migration: &MetricMigration{To: "target.opt_in@v1", IndependentValue: true, EmittedNameConfigKey: true}},
			"target.opt_in@v1":     {},
			"standalone.metric":    {},
			"standalone.metric@v2": {},
		},
	}

	tests := []struct {
		name                 MetricName
		wantConfigKey        string
		wantIndependentValue bool
	}{
		{name: "target.plain@v1", wantConfigKey: "target.plain@v1"},
		{name: "target.opt_in@v1", wantConfigKey: "target.opt_in", wantIndependentValue: true},
		{name: "legacy.opt_in", wantConfigKey: "legacy.opt_in"},
		{name: "standalone.metric@v2", wantConfigKey: "standalone.metric@v2"},
	}
	for _, tt := range tests {
		t.Run(string(tt.name), func(t *testing.T) {
			assert.Equal(t, tt.wantConfigKey, md.metricConfigKey(tt.name))
			assert.Equal(t, tt.wantIndependentValue, md.hasIndependentValue(tt.name))
		})
	}
}

func TestEntityID(t *testing.T) {
	tests := []struct {
		entityType string
		want       string
		wantErr    bool
	}{
		{entityType: "host", want: "Host"},
		{entityType: "k8s.pod", want: "K8sPod"},
		{entityType: "cloud.provider_account", want: "CloudProviderAccount"},
		{entityType: "", want: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.entityType, func(t *testing.T) {
			id, err := (&Entity{Type: tt.entityType}).ID()
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, id)
			}
		})
	}
}

func TestEntityEnabled(t *testing.T) {
	enabled, disabled := true, false
	tests := []struct {
		name string
		ptr  *bool
		want bool
	}{
		{name: "unset defaults to true", ptr: nil, want: true},
		{name: "explicitly enabled", ptr: &enabled, want: true},
		{name: "explicitly disabled", ptr: &disabled, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, (&Entity{EnabledPtr: tt.ptr}).Enabled())
		})
	}
}

func TestMetadataMetricEntities(t *testing.T) {
	md := &Metadata{
		Entities: []Entity{
			{Type: "entityA"},
			{Type: "entityB"},
		},
		Metrics: map[MetricName]Metric{
			"metricA": {
				Signal: Signal{
					Entity: "entityA",
				},
			},
		},
	}

	me := md.MetricEntities()
	require.Len(t, me, 1)
	assert.Equal(t, "entityA", me[0].Type)
}

func TestValidateNames(t *testing.T) {
	hostile := "x\n//go:generate touch /tmp/pwn\n//"
	for name, md := range map[string]Metadata{
		"metric":                {Metrics: map[MetricName]Metric{MetricName(hostile): {}}},
		"event":                 {Events: map[EventName]Event{EventName(hostile): {}}},
		"telemetry metric":      {Telemetry: Telemetry{Metrics: map[MetricName]Metric{MetricName(hostile): {}}}},
		"attribute":             {Attributes: map[AttributeName]Attribute{AttributeName(hostile): {}}},
		"attribute override":    {Attributes: map[AttributeName]Attribute{"a": {NameOverride: hostile}}},
		"attribute enum":        {Attributes: map[AttributeName]Attribute{"a": {Enum: []string{hostile}}}},
		"resource attribute":    {ResourceAttributes: map[AttributeName]Attribute{AttributeName(hostile): {}}},
		"entity type":           {Entities: []Entity{{Type: hostile}}},
		"relationship type":     {Entities: []Entity{{Type: "e", Relationships: []EntityRelationship{{Type: hostile}}}}},
		"relationship target":   {Entities: []Entity{{Type: "e", Relationships: []EntityRelationship{{Target: hostile}}}}},
		"backtick in attribute": {Attributes: map[AttributeName]Attribute{"a`b": {}}},
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorContains(t, md.validateNames(), "must not contain control characters or backticks")
		})
	}

	valid := Metadata{
		Attributes: map[AttributeName]Attribute{`a"b\c`: {NameOverride: "k8s.pod/name", Enum: []string{"x y"}}},
		Metrics:    map[MetricName]Metric{"system.cpu.time": {}},
	}
	require.NoError(t, valid.validateNames())
}
