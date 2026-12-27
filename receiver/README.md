# General Information

A receiver is how data gets into the OpenTelemetry Collector. Generally, a
receiver accepts data in a specified format, translates it into the internal
format and passes it to [processors](../processor/README.md) and [exporters](../exporter/README.md) defined
in the applicable pipelines.

This repository hosts the following receiver available in traces, metrics
and logs pipelines:

- [OTLP Receiver](otlpreceiver/README.md)

The [contrib repository](https://github.com/open-telemetry/opentelemetry-collector-contrib)
has more receivers available in its builds.

## Configuring Receivers

Receivers are configured via YAML under the top-level `receivers` tag. There
must be at least one enabled receiver for a configuration to be considered
valid.

The following is a sample configuration for the `examplereceiver`.

```yaml
receivers:
  # Receiver 1.
  # <receiver type>:
  examplereceiver:
    # <setting one>: <value one>
    endpoint: 1.2.3.4:8080
    # ...
  # Receiver 2.
  # <receiver type>/<name>:
  examplereceiver/settings:
    # <setting two>: <value two>
    endpoint: 0.0.0.0:9211
```

A receiver instance is referenced by its full name in other parts of the config,
such as in pipelines. A full name consists of the receiver type, '/' and the
name appended to the receiver type in the configuration. All receiver full names
must be unique.

For the example above:

- Receiver 1 has full name `examplereceiver`.
- Receiver 2 has full name `examplereceiver/settings`.

Receivers are enabled upon being added to a pipeline. For example:

```yaml
service:
  pipelines:
    # Valid pipelines are: traces, metrics or logs
    # Trace pipeline 1.
    traces:
      receivers: [examplereceiver, examplereceiver/settings]
      processors: []
      exporters: [exampleexporter]
    # Trace pipeline 2.
    traces/another:
      receivers: [examplereceiver, examplereceiver/settings]
      processors: []
      exporters: [exampleexporter]
```

> At least one receiver must be enabled per pipeline to be a valid configuration.

## Validating extension references

Receiver authors can register a validator with
[`xreceiver.WithValidateWithExtensions`](xreceiver/receiver.go) when a check
needs another component's settings. The Collector calls it before startup,
during reloads, from `otelcol validate` and `print-config` with validation
enabled, and from `otelcoltest.LoadConfigAndValidate`, only for receivers used
in at least one pipeline. It passes a lookup function keyed by full extension
ID that resolves only extensions that are both configured in `extensions` and
enabled in `service::extensions`, matching what is available when the receiver
starts.

The Collector finds the validator through the `xreceiver.ExtensionsValidator`
interface, which factories created with `xreceiver.NewFactory` implement. A
wrapper that embeds a factory, including one that embeds `xreceiver.Factory`,
hides it unless it also forwards `ExtensionsValidator`, so the Collector cannot
tell it apart from a receiver without a validator and skips the check.

For HTTP middleware, delegate to
[`xconfighttp.ValidateServerMiddlewares`](../config/confighttp/xconfighttp/validate.go)
and prefix any error with the receiver's HTTP configuration keys, as the
[OTLP receiver](otlpreceiver/factory.go) does. This checks declared protocol
requirements without constructing the extensions.
