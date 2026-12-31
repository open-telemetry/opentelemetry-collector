// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package migration // import "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"

import (
	"errors"
	"fmt"
	"time"

	config "go.opentelemetry.io/contrib/otelconf/v0.3.0"
	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
	"go.uber.org/zap/zapcore"

	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/confmap"
)

func headersV03ToV120(in []config.NameStringValuePair) []xotelconf.NameStringValuePair {
	headers := make([]xotelconf.NameStringValuePair, 0, len(in))
	for _, pair := range in {
		headers = append(headers, xotelconf.NameStringValuePair{
			Name:  pair.Name,
			Value: pair.Value,
		})
	}
	return headers
}

// tlsGrpcV03ToV120 returns nil when no TLS option is set, since otelconf rejects
// an empty TLS block on exporters that would otherwise be configured as insecure.
func tlsGrpcV03ToV120(ca, cert, key *string, insecure *bool) *xotelconf.GrpcTls {
	if ca == nil && cert == nil && key == nil && insecure == nil {
		return nil
	}
	return &xotelconf.GrpcTls{CaFile: ca, CertFile: cert, KeyFile: key, Insecure: insecure}
}

// tlsHTTPV03ToV120 returns nil when no TLS option is set, since otelconf rejects
// a TLS block on plain http:// endpoints.
func tlsHTTPV03ToV120(ca, cert, key *string) *xotelconf.HttpTls {
	if ca == nil && cert == nil && key == nil {
		return nil
	}
	return &xotelconf.HttpTls{CaFile: ca, CertFile: cert, KeyFile: key}
}

func otlpGRPCV03ToV120(in *config.OTLP) *xotelconf.OTLPGrpcExporter {
	if in == nil {
		return nil
	}
	return &xotelconf.OTLPGrpcExporter{
		Compression: in.Compression,
		Endpoint:    in.Endpoint,
		Headers:     headersV03ToV120(in.Headers),
		Timeout:     in.Timeout,
		Tls:         tlsGrpcV03ToV120(in.Certificate, in.ClientCertificate, in.ClientKey, in.Insecure),
	}
}

func otlpHTTPV03ToV120(in *config.OTLP) *xotelconf.OTLPHttpExporter {
	if in == nil {
		return nil
	}
	return &xotelconf.OTLPHttpExporter{
		Compression: in.Compression,
		Endpoint:    in.Endpoint,
		Headers:     headersV03ToV120(in.Headers),
		Timeout:     in.Timeout,
		Tls:         tlsHTTPV03ToV120(in.Certificate, in.ClientCertificate, in.ClientKey),
	}
}

func otlpMetricGRPCV03ToV120(in *config.OTLPMetric) *xotelconf.OTLPGrpcMetricExporter {
	if in == nil {
		return nil
	}
	return &xotelconf.OTLPGrpcMetricExporter{
		Compression: in.Compression,
		Endpoint:    in.Endpoint,
		Headers:     headersV03ToV120(in.Headers),
		Timeout:     in.Timeout,
		Tls:         tlsGrpcV03ToV120(in.Certificate, in.ClientCertificate, in.ClientKey, in.Insecure),
	}
}

func otlpMetricHTTPV03ToV120(in *config.OTLPMetric) *xotelconf.OTLPHttpMetricExporter {
	if in == nil {
		return nil
	}
	return &xotelconf.OTLPHttpMetricExporter{
		Compression: in.Compression,
		Endpoint:    in.Endpoint,
		Headers:     headersV03ToV120(in.Headers),
		Timeout:     in.Timeout,
		Tls:         tlsHTTPV03ToV120(in.Certificate, in.ClientCertificate, in.ClientKey),
	}
}

type TracesConfigV030 struct {
	// Level configures whether spans are emitted or not, the possible values are:
	//  - "none" indicates that no tracing data should be collected;
	//  - "basic" is the recommended and covers the basics of the service telemetry.
	Level configtelemetry.Level `mapstructure:"level"`
	// Propagators is a list of TextMapPropagators from the supported propagators list. Currently,
	// tracecontext and  b3 are supported. By default, the value is set to empty list and
	// context propagation is disabled.
	Propagators []string `mapstructure:"propagators"`

	config.TracerProvider `mapstructure:",squash"`

	// MigratedFromV02 is set when the config was transparently migrated from the v0.2.0
	// format. It is not part of the config schema and is used to emit a deprecation warning.
	MigratedFromV02 bool `mapstructure:"-"`
}

func (c *TracesConfigV030) Unmarshal(conf *confmap.Conf) error {
	unmarshaled := *c
	if err := conf.Unmarshal(c); err != nil {
		v2TracesConfig := tracesConfigV020{
			Level:       unmarshaled.Level,
			Propagators: unmarshaled.Propagators,
		}
		// try unmarshaling using v0.2.0 struct
		if e := conf.Unmarshal(&v2TracesConfig); e != nil {
			// error could not be resolved through backwards
			// compatibility attempts
			return err
		}
		c.MigratedFromV02 = true
		return tracesConfigV02ToV03(v2TracesConfig, c)
	}
	// ensure endpoint normalization occurs
	for _, r := range c.Processors {
		if r.Batch != nil {
			if r.Batch.Exporter.OTLP != nil {
				r.Batch.Exporter.OTLP.Endpoint = normalizeEndpoint(*r.Batch.Exporter.OTLP.Endpoint, r.Batch.Exporter.OTLP.Insecure)
			}
		}
		if r.Simple != nil {
			if r.Simple.Exporter.OTLP != nil && r.Simple.Exporter.OTLP.Endpoint != nil {
				r.Simple.Exporter.OTLP.Endpoint = normalizeEndpoint(*r.Simple.Exporter.OTLP.Endpoint, r.Simple.Exporter.OTLP.Insecure)
			}
		}
	}
	return nil
}

var _ confmap.Marshaler = TracesConfigV030{}

func (c TracesConfigV030) Marshal(conf *confmap.Conf) error {
	if err := conf.Marshal(c); err != nil {
		return fmt.Errorf("otelconftelemetry: failed to marshal traces configuration: %w", err)
	}

	// Redact header values the way configopaque would
	sm := conf.ToStringMap()
	redactHeaders(sm, "processors.*.simple|batch.exporter.otlp.headers.*.value")
	redactHeaders(sm, "processors.*.simple|batch.exporter.otlp.headers_list")
	return conf.Marshal(sm)
}

type MetricsConfigV030 struct {
	// Level is the level of telemetry metrics, the possible values are:
	//  - "none" indicates that no telemetry data should be collected;
	//  - "basic" is the recommended and covers the basics of the service telemetry.
	//  - "normal" adds some other indicators on top of basic.
	//  - "detailed" adds dimensions and views to the previous levels.
	Level configtelemetry.Level `mapstructure:"level"`

	config.MeterProvider `mapstructure:",squash"`

	// MigratedFromV02 is set when the config was transparently migrated from the v0.2.0
	// format. It is not part of the config schema and is used to emit a deprecation warning.
	MigratedFromV02 bool `mapstructure:"-"`
}

func (c *MetricsConfigV030) Unmarshal(conf *confmap.Conf) error {
	unmarshaled := *c
	if err := conf.Unmarshal(c); err != nil {
		v02 := metricsConfigV020{
			Level: unmarshaled.Level,
		}
		// try unmarshaling using v0.2.0 struct
		if e := conf.Unmarshal(&v02); e != nil {
			// error could not be resolved through backwards
			// compatibility attempts
			return err
		}
		c.MigratedFromV02 = true
		return metricsConfigV02ToV03(v02, c)
	}
	for _, r := range c.Readers {
		// ensure endpoint normalization occurs
		if r.Periodic != nil {
			if r.Periodic.Exporter.OTLP != nil && r.Periodic.Exporter.OTLP.Endpoint != nil {
				r.Periodic.Exporter.OTLP.Endpoint = normalizeEndpoint(*r.Periodic.Exporter.OTLP.Endpoint, r.Periodic.Exporter.OTLP.Insecure)
			}
		}
		// Apply Prometheus exporter defaults for fields not explicitly set.
		// When users explicitly configure the telemetry section (e.g. to
		// change the host), unset *bool fields default to nil which the
		// Prometheus exporter treats as false. This ensures the defaults
		// match the implicit/default configuration where these are true.
		//
		// This is necessary because specifying any metric readers in the
		// SDK config completely overwrites the list of readers, so the
		// Prometheus exporter is treated as a new config without any of
		// the defaults set in the createDefaultConfig function in
		// otelconftelemetry. We must re-apply those defaults here.
		if r.Pull != nil && r.Pull.Exporter.Prometheus != nil {
			applyPrometheusDefaults(r.Pull.Exporter.Prometheus)
		}
	}
	return nil
}

var _ confmap.Marshaler = MetricsConfigV030{}

func (c MetricsConfigV030) Marshal(conf *confmap.Conf) error {
	if err := conf.Marshal(c); err != nil {
		return fmt.Errorf("otelconftelemetry: failed to marshal metrics configuration: %w", err)
	}

	// Redact header values the way configopaque would
	sm := conf.ToStringMap()
	redactHeaders(sm, "readers.*.periodic.exporter.otlp.headers.*.value")
	redactHeaders(sm, "readers.*.periodic.exporter.otlp.headers_list")
	return conf.Marshal(sm)
}

// applyPrometheusDefaults sets default values for Prometheus exporter
// fields that were not explicitly provided in the configuration.
func applyPrometheusDefaults(p *config.Prometheus) {
	if p.WithoutScopeInfo == nil {
		p.WithoutScopeInfo = new(true)
	}
	if p.WithoutUnits == nil {
		p.WithoutUnits = new(true)
	}
	if p.WithoutTypeSuffix == nil {
		p.WithoutTypeSuffix = new(true)
	}
}

type LogsConfigV030 struct {
	// Level is the minimum enabled logging level.
	// (default = "INFO")
	Level zapcore.Level `mapstructure:"level"`

	// Development puts the logger in development mode, which changes the
	// behavior of DPanicLevel and takes stacktraces more liberally.
	// (default = false)
	Development bool `mapstructure:"development,omitempty"`

	// Encoding sets the logger's encoding.
	// Example values are "json", "console".
	Encoding string `mapstructure:"encoding"`

	// DisableCaller stops annotating logs with the calling function's file
	// name and line number. By default, all logs are annotated.
	// (default = false)
	DisableCaller bool `mapstructure:"disable_caller,omitempty"`

	// DisableStacktrace completely disables automatic stacktrace capturing. By
	// default, stacktraces are captured for WarnLevel and above logs in
	// development and ErrorLevel and above in production.
	// (default = false)
	DisableStacktrace bool `mapstructure:"disable_stacktrace,omitempty"`

	// Sampling sets a sampling policy.
	// Default:
	// 		sampling:
	//	   		enabled: true
	//	   		tick: 10s
	//	   		initial: 10
	//	   		thereafter: 100
	// Sampling can be disabled by setting 'enabled' to false
	Sampling *LogsSamplingConfig `mapstructure:"sampling"`

	// OutputPaths is a list of URLs or file paths to write logging output to.
	// The URLs could only be with "file" schema or without schema.
	// The URLs with "file" schema must be an absolute path.
	// The URLs without schema are treated as local file paths.
	// "stdout" and "stderr" are interpreted as os.Stdout and os.Stderr.
	// see details at Open in zap/writer.go.
	// (default = ["stderr"])
	OutputPaths []string `mapstructure:"output_paths"`

	// ErrorOutputPaths is a list of URLs or file paths to write zap internal logger errors to.
	// The URLs could only be with "file" schema or without schema.
	// The URLs with "file" schema must use absolute paths.
	// The URLs without schema are treated as local file paths.
	// "stdout" and "stderr" are interpreted as os.Stdout and os.Stderr.
	// see details at Open in zap/writer.go.
	//
	// Note that this setting only affects zap's own internal errors (e.g., failures
	// to write to the configured output). It does NOT route application error-level
	// log messages. To control where application logs go, use output_paths instead.
	// (default = ["stderr"])
	ErrorOutputPaths []string `mapstructure:"error_output_paths"`

	// InitialFields is a collection of fields to add to the root logger.
	// Example:
	//
	// 		initial_fields:
	//	   		foo: "bar"
	//
	// By default, there is no initial field.
	InitialFields map[string]any `mapstructure:"initial_fields,omitempty"`

	// Processors allow configuration of log record processors to emit logs to
	// any number of supported backends.
	Processors []config.LogRecordProcessor `mapstructure:"processors,omitempty"`

	// DisableZapResource disables adding resource attributes to logs exported through Zap. This does not affect logs exported through OTLP.
	DisableZapResource bool `mapstructure:"disable_zap_resource,omitempty"`

	// MigratedFromV02 is set when the config was transparently migrated from the v0.2.0
	// format. It is not part of the config schema and is used to emit a deprecation warning.
	MigratedFromV02 bool `mapstructure:"-"`
}

// LogsSamplingConfig sets a sampling strategy for the logger. Sampling caps the
// global CPU and I/O load that logging puts on your process while attempting
// to preserve a representative subset of your logs.
type LogsSamplingConfig struct {
	// Enabled enable sampling logging
	Enabled bool `mapstructure:"enabled"`
	// Tick represents the interval in seconds that the logger apply each sampling.
	Tick time.Duration `mapstructure:"tick"`
	// Initial represents the first M messages logged each Tick.
	Initial int `mapstructure:"initial"`
	// Thereafter represents the sampling rate, every Nth message will be sampled after Initial messages are logged during each Tick.
	// If Thereafter is zero, the logger will drop all the messages after the Initial each Tick.
	Thereafter int `mapstructure:"thereafter"`
}

// ResourceConfigV030 represents the v0.3.0 resource configuration, with
// backward-compatible support for the legacy map format.
type ResourceConfigV030 struct {
	config.Resource `mapstructure:",squash"`

	DetectionDevelopment *xotelconf.ExperimentalResourceDetection `mapstructure:"detection/development,omitempty"`
	LegacyAttributes     map[string]any                           `mapstructure:",remain"`
}

var _ confmap.Validator = (*ResourceConfigV030)(nil)

func (cfg *ResourceConfigV030) Validate() error {
	// resource::attributes_list isn't currently supported by otelconf, so we have to put the default values under resource::attributes.
	// However, resource::attributes_list theoretically has lower priority than resource::attributes,
	// so if otelconf started supporting it, its values would be overridden by the defaults.
	// To avoid this surprising behavior, we explicitly disallow the use of resource::attributes_list for now.
	if cfg.AttributesList != nil {
		return errors.New("resource::attributes_list is not currently supported, please use resource::attributes")
	}

	// mapstructure only supports map[string]any for ",remain" fields, but we need it to be equivalent to map[string]*string
	for key, val := range cfg.LegacyAttributes {
		switch val.(type) {
		case nil, string:
		default:
			return fmt.Errorf("legacy resource attribute %q must be string or null", key)
		}
	}

	if len(cfg.Attributes) > 0 && len(cfg.LegacyAttributes) > 0 {
		return errors.New("resource::attributes cannot be used together with legacy inline resource attributes")
	}

	return nil
}

func (c *LogsConfigV030) Unmarshal(conf *confmap.Conf) error {
	unmarshaled := *c
	if err := conf.Unmarshal(c); err != nil {
		v02 := logsConfigV020{
			Level:             unmarshaled.Level,
			Development:       unmarshaled.Development,
			Encoding:          unmarshaled.Encoding,
			DisableCaller:     unmarshaled.DisableCaller,
			DisableStacktrace: unmarshaled.DisableStacktrace,
			Sampling:          unmarshaled.Sampling,
			OutputPaths:       unmarshaled.OutputPaths,
			ErrorOutputPaths:  unmarshaled.ErrorOutputPaths,
			InitialFields:     unmarshaled.InitialFields,
		}
		// try unmarshaling using v0.2.0 struct
		if e := conf.Unmarshal(&v02); e != nil {
			// error could not be resolved through backwards
			// compatibility attempts
			return err
		}
		c.MigratedFromV02 = true
		return logsConfigV02ToV03(v02, c)
	}
	// ensure endpoint normalization occurs
	for _, r := range c.Processors {
		if r.Batch != nil {
			if r.Batch.Exporter.OTLP != nil {
				r.Batch.Exporter.OTLP.Endpoint = normalizeEndpoint(*r.Batch.Exporter.OTLP.Endpoint, r.Batch.Exporter.OTLP.Insecure)
			}
		}
		if r.Simple != nil {
			if r.Simple.Exporter.OTLP != nil && r.Simple.Exporter.OTLP.Endpoint != nil {
				r.Simple.Exporter.OTLP.Endpoint = normalizeEndpoint(*r.Simple.Exporter.OTLP.Endpoint, r.Simple.Exporter.OTLP.Insecure)
			}
		}
	}
	return nil
}

var _ confmap.Marshaler = LogsConfigV030{}

func (c LogsConfigV030) Marshal(conf *confmap.Conf) error {
	if err := conf.Marshal(c); err != nil {
		return fmt.Errorf("otelconftelemetry: failed to marshal logs configuration: %w", err)
	}

	// Redact header values the way configopaque would
	sm := conf.ToStringMap()
	redactHeaders(sm, "processors.*.simple|batch.exporter.otlp.headers.*.value")
	redactHeaders(sm, "processors.*.simple|batch.exporter.otlp.headers_list")
	return conf.Marshal(sm)
}

func metricsConfigV03ToV120(v3 MetricsConfigV030, v120 *MetricsConfigV120) error {
	var readers []xotelconf.MetricReader
	if v3.Readers != nil {
		readers = make([]xotelconf.MetricReader, len(v3.Readers))
	}
	for idx, p := range v3.Readers {
		readers[idx] = xotelconf.MetricReader{}
		if p.Periodic != nil {
			var protocol string
			if p.Periodic.Exporter.OTLP != nil && p.Periodic.Exporter.OTLP.Protocol != nil {
				protocol = *p.Periodic.Exporter.OTLP.Protocol
			}
			props, err := additionalPropertiesFromAny(p.Periodic.Exporter.AdditionalProperties)
			if err != nil {
				return err
			}
			readers[idx].Periodic = &xotelconf.PeriodicMetricReader{
				Interval: p.Periodic.Interval,
				Timeout:  p.Periodic.Timeout,
				Exporter: xotelconf.PushMetricExporter{
					// OTLP:                 otlpMetricV02ToV03(p.Periodic.Exporter.OTLP),
					AdditionalProperties: props,
				},
			}
			if p.Periodic.Exporter.Console != nil {
				readers[idx].Periodic.Exporter.Console = &xotelconf.ConsoleMetricExporter{}
			}
			switch protocol {
			case "grpc":
				readers[idx].Periodic.Exporter.OTLPGrpc = otlpMetricGRPCV03ToV120(p.Periodic.Exporter.OTLP)
			case "http/protobuf":
				readers[idx].Periodic.Exporter.OTLPHttp = otlpMetricHTTPV03ToV120(p.Periodic.Exporter.OTLP)
			}
		}
		if p.Pull != nil {
			prom, err := prometheusV03ToV120(p.Pull.Exporter.Prometheus)
			if err != nil {
				return err
			}
			props, err := additionalPropertiesFromAny(p.Pull.Exporter.AdditionalProperties)
			if err != nil {
				return err
			}
			readers[idx].Pull = &xotelconf.PullMetricReader{
				Exporter: xotelconf.PullMetricExporter{
					PrometheusDevelopment: prom,
					AdditionalProperties:  props,
				},
			}
		}
	}
	views, err := ViewsV030ToV120(v3.Views)
	if err != nil {
		return err
	}
	v120.Level = v3.Level
	v120.Readers = readers
	v120.Views = views
	return nil
}

// prometheusV03ToV120 converts the v0.3.0 Prometheus exporter to the v1.2.0
// experimental one. The without_units and without_type_suffix flags are
// replaced by a single translation strategy, so they can only be mapped
// exactly when both are set (underscore_escaping_without_suffixes) or both
// are unset (underscore_escaping_with_suffixes). A mixed setting is mapped
// to with_suffixes.
func prometheusV03ToV120(in *config.Prometheus) (*xotelconf.ExperimentalPrometheusMetricExporter, error) {
	if in == nil {
		return nil, nil
	}
	out := &xotelconf.ExperimentalPrometheusMetricExporter{
		Host:             xotelconf.ExperimentalPrometheusMetricExporterHost(in.Host),
		Port:             xotelconf.ExperimentalPrometheusMetricExporterPort(in.Port),
		WithoutScopeInfo: xotelconf.ExperimentalPrometheusMetricExporterWithoutScopeInfo(in.WithoutScopeInfo),
	}
	if in.WithResourceConstantLabels != nil {
		labels, err := convertViaJSON[*xotelconf.IncludeExclude](in.WithResourceConstantLabels)
		if err != nil {
			return nil, fmt.Errorf("converting with_resource_constant_labels: %w", err)
		}
		out.WithResourceConstantLabels = labels
	}
	strategy := xotelconf.ExperimentalPrometheusTranslationStrategyUnderscoreEscapingWithSuffixes
	if in.WithoutUnits != nil && *in.WithoutUnits && in.WithoutTypeSuffix != nil && *in.WithoutTypeSuffix {
		strategy = xotelconf.ExperimentalPrometheusTranslationStrategyUnderscoreEscapingWithoutSuffixes
	}
	out.TranslationStrategy = &strategy
	return out, nil
}

func logsConfigV03ToV120(v3 LogsConfigV030, v120 *LogsConfigV120) error {
	var processors []xotelconf.LogRecordProcessor
	if v3.Processors != nil {
		processors = make([]xotelconf.LogRecordProcessor, len(v3.Processors))
	}
	for idx, p := range v3.Processors {
		processors[idx] = xotelconf.LogRecordProcessor{}
		if p.Batch != nil {
			var protocol string
			if p.Batch.Exporter.OTLP != nil && p.Batch.Exporter.OTLP.Protocol != nil {
				protocol = *p.Batch.Exporter.OTLP.Protocol
			}
			props, err := additionalPropertiesFromAny(p.Batch.Exporter.AdditionalProperties)
			if err != nil {
				return err
			}
			processors[idx].Batch = &xotelconf.BatchLogRecordProcessor{
				ExportTimeout:      p.Batch.ExportTimeout,
				MaxExportBatchSize: p.Batch.MaxExportBatchSize,
				MaxQueueSize:       p.Batch.MaxQueueSize,
				ScheduleDelay:      p.Batch.ScheduleDelay,
				Exporter: xotelconf.LogRecordExporter{
					AdditionalProperties: props,
				},
			}
			if p.Batch.Exporter.Console != nil {
				processors[idx].Batch.Exporter.Console = xotelconf.ConsoleExporter(p.Batch.Exporter.Console)
			}
			switch protocol {
			case "grpc":
				processors[idx].Batch.Exporter.OTLPGrpc = otlpGRPCV03ToV120(p.Batch.Exporter.OTLP)
			case "http/protobuf":
				processors[idx].Batch.Exporter.OTLPHttp = otlpHTTPV03ToV120(p.Batch.Exporter.OTLP)
			}
		}
		if p.Simple != nil {
			var protocol string
			if p.Simple.Exporter.OTLP != nil && p.Simple.Exporter.OTLP.Protocol != nil {
				protocol = *p.Simple.Exporter.OTLP.Protocol
			}
			props, err := additionalPropertiesFromAny(p.Simple.Exporter.AdditionalProperties)
			if err != nil {
				return err
			}
			processors[idx].Simple = &xotelconf.SimpleLogRecordProcessor{
				Exporter: xotelconf.LogRecordExporter{
					AdditionalProperties: props,
				},
			}
			if p.Simple.Exporter.Console != nil {
				processors[idx].Simple.Exporter.Console = xotelconf.ConsoleExporter(p.Simple.Exporter.Console)
			}
			switch protocol {
			case "grpc":
				processors[idx].Simple.Exporter.OTLPGrpc = otlpGRPCV03ToV120(p.Simple.Exporter.OTLP)
			case "http/protobuf":
				processors[idx].Simple.Exporter.OTLPHttp = otlpHTTPV03ToV120(p.Simple.Exporter.OTLP)
			}
		}
		props, err := additionalPropertiesFromAny(p.AdditionalProperties)
		if err != nil {
			return err
		}
		processors[idx].AdditionalProperties = props
	}
	v120.Level = v3.Level
	v120.Development = v3.Development
	v120.Encoding = v3.Encoding
	v120.DisableCaller = v3.DisableCaller
	v120.DisableStacktrace = v3.DisableStacktrace
	v120.Sampling = v3.Sampling
	v120.OutputPaths = v3.OutputPaths
	v120.ErrorOutputPaths = v3.ErrorOutputPaths
	v120.InitialFields = v3.InitialFields
	v120.Processors = processors
	return nil
}

func tracesConfigV03ToV120(v3 TracesConfigV030, v120 *TracesConfigV120) error {
	var processors []xotelconf.SpanProcessor
	if v3.Processors != nil {
		processors = make([]xotelconf.SpanProcessor, len(v3.Processors))
	}
	for idx, p := range v3.Processors {
		processors[idx] = xotelconf.SpanProcessor{}
		if p.Batch != nil {
			var protocol string
			if p.Batch.Exporter.OTLP != nil && p.Batch.Exporter.OTLP.Protocol != nil {
				protocol = *p.Batch.Exporter.OTLP.Protocol
			}
			if p.Batch.Exporter.Zipkin != nil {
				return errors.New("zipkin exporter is no longer supported, please update your configuration")
			}
			props, err := additionalPropertiesFromAny(p.Batch.Exporter.AdditionalProperties)
			if err != nil {
				return err
			}
			processors[idx].Batch = &xotelconf.BatchSpanProcessor{
				ExportTimeout:      p.Batch.ExportTimeout,
				MaxExportBatchSize: p.Batch.MaxExportBatchSize,
				MaxQueueSize:       p.Batch.MaxQueueSize,
				ScheduleDelay:      p.Batch.ScheduleDelay,
				Exporter: xotelconf.SpanExporter{
					AdditionalProperties: props,
				},
			}
			if p.Batch.Exporter.Console != nil {
				processors[idx].Batch.Exporter.Console = xotelconf.ConsoleExporter(p.Batch.Exporter.Console)
			}
			switch protocol {
			case "grpc":
				processors[idx].Batch.Exporter.OTLPGrpc = otlpGRPCV03ToV120(p.Batch.Exporter.OTLP)
			case "http/protobuf":
				processors[idx].Batch.Exporter.OTLPHttp = otlpHTTPV03ToV120(p.Batch.Exporter.OTLP)
			}
		}
		if p.Simple != nil {
			if p.Simple.Exporter.Zipkin != nil {
				return errors.New("zipkin exporter is no longer supported, please update your configuration")
			}
			var protocol string
			if p.Simple.Exporter.OTLP != nil && p.Simple.Exporter.OTLP.Protocol != nil {
				protocol = *p.Simple.Exporter.OTLP.Protocol
			}
			props, err := additionalPropertiesFromAny(p.Simple.Exporter.AdditionalProperties)
			if err != nil {
				return err
			}
			processors[idx].Simple = &xotelconf.SimpleSpanProcessor{
				Exporter: xotelconf.SpanExporter{
					AdditionalProperties: props,
				},
			}
			if p.Simple.Exporter.Console != nil {
				processors[idx].Simple.Exporter.Console = xotelconf.ConsoleExporter(p.Simple.Exporter.Console)
			}
			switch protocol {
			case "grpc":
				processors[idx].Simple.Exporter.OTLPGrpc = otlpGRPCV03ToV120(p.Simple.Exporter.OTLP)
			case "http/protobuf":
				processors[idx].Simple.Exporter.OTLPHttp = otlpHTTPV03ToV120(p.Simple.Exporter.OTLP)
			}
		}
		props, err := additionalPropertiesFromAny(p.AdditionalProperties)
		if err != nil {
			return err
		}
		processors[idx].AdditionalProperties = props
	}
	v120.Level = v3.Level
	v120.Propagators = v3.Propagators
	v120.Processors = processors
	return nil
}
