# Threat model

See
[Security Policy](https://github.com/open-telemetry/.github/blob/main/SECURITY.md)
for OpenTelemetry projects.

Additional context specific to this project can be found in the sections below.

## What this project does and where untrusted input enters
This is the core repository of the OpenTelemetry Collector: a Go framework and a set of core components that receive telemetry, process it, and export it. It contains multiple Go modules in one repository with no `go.work`. This repository does not build any official binary. `cmd/otelcorecol` is a small local binary for testing, and the real distributions are assembled elsewhere from these modules. The components here are the foundation that those distributions, and a large ecosystem of third-party components, build on. The OpenTelemetry Collector provides recommendations for deployment [configuration](https://opentelemetry.io/docs/security/config-best-practices/) and [hosting](https://opentelemetry.io/docs/security/hosting-best-practices/) best practices.

The trust boundary is authentication. The collector is meant to be deployed so that clients must authenticate before it accepts their telemetry. An endpoint that should be configured with authentication and is intentionally left open by the operator is outside this model.

Untrusted input:
- Anything a network peer can send up to and including the authentication decision, which is everything an unauthenticated peer can reach: the connection and TLS handshake (`config/configtls`), HTTP and gRPC framing, headers and the credentials presented to the authentication extensions (`config/configauth`, `config/configmiddleware`), and whatever the shared server code in `config/confighttp`, `config/configgrpc` and `config/configcompression` (request handling, decompression, size limits, CORS) does with a request before authentication has accepted it. Extensions that serve HTTP, such as zPages, are in the same position.

Partially trusted input:
- Responses from the backends an exporter talks to (`exporter/otlpexporter`, `exporter/otlphttpexporter`, the client side of `confighttp` and `configgrpc`), and from any other endpoint the collector is configured to call. The operator chooses the endpoint and has already decided to send it all of its telemetry, and usually the credentials for it, so the collector cannot defend its availability against that destination: a response that crashes the collector, stalls it, or makes it consume excessive memory or CPU is a bug, not a vulnerability. Report it as a public issue or pull request. Making the connection secure (TLS, certificate verification, a trusted network path) is the operator's responsibility, and `insecure: true` and `insecure_skip_verify` are out of scope below.

  Confidentiality and integrity still hold for such input. A response from a configured backend is in scope when it:
  - exposes or alters data, credentials or headers beyond that backend, for example by redirecting authenticated requests to another host;
  - lets the backend run code or corrupt memory in the collector;
  - or breaks isolation between clients, tenants or pipelines in a way that affects confidentiality or integrity.

  Something that someone who does not control the configured backend can trigger (for example an unauthenticated peer, or an attacker who can only influence the telemetry that is forwarded) is not covered by this category. Assess it as untrusted input.

Trusted input:
- Telemetry from an authenticated client. This is what `receiver/otlpreceiver` accepts over gRPC and HTTP (protobuf and JSON) and decodes in `pdata/`, which holds the in-memory data model and the proto and JSON decoders for all signals, including `pdata/pprofile`, and what then flows through the pipeline. An authenticated client is not an attacker here. Separate clients are still separate principals: one client's data, credentials and auth context must not reach another.
- Operator-controlled input. The collector configuration and everything it can reference: YAML files, `--set` flags, environment variables, and the `file:`, `env:`, `yaml:`, `http:` and `https:` config providers in `confmap/`. An attacker who can change the configuration already controls the collector.
- The set of components compiled into a binary. A component the operator compiled in is trusted code.

Build-time input, trusted for what it declares:
- The builder manifest (`cmd/builder`) and `metadata.yaml` files (`cmd/mdatagen`) are written by the operator or the component author, and the tools are meant to act on them: the builder fetches, generates and compiles the modules a manifest names, and mdatagen emits Go code, tests and documentation from a metadata file. Treat these files as a statement of intent, not as a way to make the tool do anything else. They are often processed in CI on contributed changes, so a value that makes the tool do more than its documented meaning is in scope: writing outside the output directory, shell or `go` command injection, or code injected into generated Go, `go.mod` or YAML through a field that is only meant to hold a name, a version or a path. That the builder compiles and runs the modules a manifest names is its purpose, not a finding.

## Components that matter most / least
Most:
- `config/confighttp`, `config/configgrpc`, `config/configcompression`, `config/configtls`, `config/configauth`, `config/configmiddleware`: everything that runs before and during authentication (request parsing, decompression, TLS handshake and client-certificate checks, how credentials are validated and when authentication is applied), and the handling of credentials and headers on outbound requests.
- `receiver/otlpreceiver`: how it hands requests to the server code above, and that authentication and per-client context are applied to every request on every protocol. The payload decoders it calls in `pdata/` (`pdata/internal`, `pdata/plog`, `pdata/pmetric`, `pdata/ptrace`, `pdata/pprofile` and their `*otlp` packages) only see authenticated input, so a flaw in them matters less unless it can be reached without authenticating or crosses between clients. Decoding in gRPC must be covered as well as it happens before authentication.
- `config/configopaque` and `confmap/`: secrets that are supposed to be masked when the configuration is printed or logged, and the semantics of `${...}` expansion.
- `otelcol/` and `service/`: configuration validation, startup, the collector's own telemetry endpoints.
- `cmd/builder` and `cmd/mdatagen`: how values from a manifest or `metadata.yaml` reach generated files, Go templates, file paths and the `go` commands the builder runs.
- `extension/zpagesextension` and the other extensions: anything that serves internal state over HTTP.
- `exporter/exporterhelper` and the queue and batch code under `exporter/exporterhelper/internal` and `processor/`: where data is buffered and, when a storage extension is configured, persisted.

Least, still in scope but unlikely to matter: `receiver/nopreceiver`, `exporter/nopexporter`, `exporter/debugexporter` (it prints telemetry on purpose), `connector/forwardconnector`, and the `*helper` packages other than their security-relevant paths above.

Generated code is in scope like any other code. Files named `generated_*` (most of `pdata/`, the `generated_config.go` files) are overwritten by `make genpdata`, `make gogenerate` and `cmd/mdatagen`, so a fix made only in the file is lost the next time they run. When you find a flaw in one, say which generator or template produces it and patch that as well.

Out of scope: `cmd/schemagen`, `cmd/githubgen` and `internal/cmd` (developer tools driven only by trusted input), `internal/schemagen`, `internal/e2e`, every `*test` package (`componenttest`, `receivertest`, etc.), `examples/`, `docs/`, and `.github/`.

## How to exercise it
- The core collector is built at `/usr/local/bin/otelcorecol`. `otelcorecol --config /src/examples/local/otel-config.yaml` starts an OTLP receiver on `localhost:4317` (gRPC) and `localhost:4318` (HTTP) that logs what it receives through the debug exporter, plus zPages on `localhost:55679`. `otelcorecol validate --config <file>` and `otelcorecol components` also work.
- With the collector running, send it OTLP over HTTP with `curl`, for example `curl -X POST localhost:4318/v1/traces -H 'Content-Type: application/json' -d '{...}'`, or craft protobuf bodies with a small Go program.
- There is no network here and `GOPROXY=off`. Every module and the Go build and test cache were fetched during the image build.
- `cmd/builder`: `cd /src/cmd/builder && go run ./ --config ../otelcorecol/builder-config.yaml --output-path ../oss-scanner-out` generates and compiles a collector. Keep the output directory two levels below `/src`, as that one is, because the manifest's `replaces` paths are relative to it. The modules that manifest needs were fetched by running it once during the image build, so it works offline; a manifest that names other modules will fail to fetch them.
- `cmd/mdatagen`: `cd /src/cmd/mdatagen && go run . <path to a metadata.yaml>` writes the generated files next to the metadata file. Copy a component such as `receiver/nopreceiver` out of `/src` first if you want to keep the checkout clean.
- This is a multi-module repository: run tests from inside a module, for example `cd /src/pdata && go test ./...` or `cd /src/receiver/otlpreceiver && go test ./...`. `go test ./...` from `/src` matches no packages, because the root module has none.
- Fuzz targets exist for the decoders and the receiver: `pdata/plog/fuzz_test.go`, `pdata/pmetric/fuzz_test.go`, `pdata/ptrace/fuzz_test.go`, `pdata/pprofile/fuzz_test.go`, `pdata/xpdata/fuzz_test.go`, the `*otlp` packages beside them, and `receiver/otlpreceiver/fuzz_test.go`. Run one with, for example, `cd /src/pdata && go test ./plog -run '^$' -fuzz FuzzUnmarshalJSONLogs -fuzztime 60s`.
- The unit tests were run during the image build, module by module, and their output is in `/opt/oss-scanner-go-test.log`. A built image does not prove they passed, so check that log before relying on a baseline. Some `cmd/builder` tests fail because they run `go mod tidy` against the network, and some `cmd/mdatagen` tests fail because they expect a permission error that root never gets. Tests that bind to loopback work; tests that need the Internet do not.
- Certificates and keys under `testdata/` directories are throwaway fixtures for the tests.

## How you rate severity
Assess severity using the project guidelines (https://github.com/open-telemetry/sig-security/blob/main/security-response.md#severity) and use the project's published security model (https://github.com/open-telemetry/.github/blob/main/SECURITY.md).

## What threats are out of scope
- Anything that needs a valid client credential. Telemetry from an authenticated client is trusted, so a payload that crashes, stalls or exhausts memory in a decoder, a processor or an exporter, or one that makes the collector mishandle its own data, is a bug and should be reported as one. The exception is a flaw that breaks isolation between clients.
- Anything that needs control over the configuration, environment variables or the compiled-in components. A builder manifest or `metadata.yaml` that only makes the tool do what the file says is not a finding either; see the build-time input above for what is.
- Behaviour the operator opted into explicitly, such as `insecure: true`, `insecure_skip_verify`, or running an endpoint with no authentication configured.
- Availability impact caused by a backend the operator configured. See partially trusted input above: it is a bug, not a vulnerability, unless it falls under one of the cases listed there.
- Excessive collector logging, log spam, or log amplification while the collector keeps serving normally. Traffic or inputs that generate high volume in the collector's own logs or exhaust internal log sampling budgets are bugs, not vulnerabilities; report them as public issues or pull requests. Subject to the trust boundaries above, logging issues remain in scope when they expose secrets, credentials, or another client's data, allow forging log entries, or (from untrusted input) cause the collector itself to crash, stall, or exhaust memory.
- `debugexporter` printing telemetry, and zPages exposing internal state on its default `localhost` endpoint. Both are by design.
- Weaknesses in a dependency that cannot be reached from this code. If one can, show the call path.
