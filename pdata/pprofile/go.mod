module go.opentelemetry.io/collector/pdata/pprofile

go 1.26.0

require (
	github.com/open-telemetry/sig-profiling/profcheck v0.0.0-20261012114705-2b1781f8d2d6
	github.com/stretchr/testify v1.12.1
	go.opentelemetry.io/collector/featuregate v1.73.0
	go.opentelemetry.io/collector/internal/testutil v0.167.0
	go.opentelemetry.io/collector/pdata v1.73.0
	go.opentelemetry.io/otel v1.48.0
	go.opentelemetry.io/proto/otlp/profiles/v1development v0.5.0
	go.opentelemetry.io/proto/slim/otlp/collector/profiles/v1development v0.5.0
	go.opentelemetry.io/proto/slim/otlp/profiles/v1development v0.5.0
	go.uber.org/goleak v1.3.0
	google.golang.org/grpc v1.86.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/hashicorp/go-version v1.9.0 // indirect
	github.com/json-iterator/go v1.1.12 // indirect
	github.com/modern-go/concurrent v0.0.0-20180306012644-bacd9c7ef1dd // indirect
	github.com/modern-go/reflect2 v1.0.3-0.20250322232337-35a7c28c31ee // indirect
	go.opentelemetry.io/proto/otlp v1.12.0 // indirect
	go.opentelemetry.io/proto/slim/otlp v1.12.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261208174415-ec42e8b014cb // indirect
)

replace go.opentelemetry.io/collector/pdata => ../

replace go.opentelemetry.io/collector/featuregate => ../../featuregate

replace go.opentelemetry.io/collector/internal/testutil => ../../internal/testutil
