# AWS Health Event Lambda

Stateless Go Lambda that converts EventBridge-delivered AWS Health events into:

- One structured JSON log per successfully validated event. Logs are the authoritative outage-history source.
- One best-effort Datadog distribution sample named `aws.health.issue.received`. Its `count` aggregation measures notification traffic, not unique outages.

The Lambda does not filter, persist, or deduplicate events. The EventBridge rule is responsible for limiting input to the intended public `issue` events, safe-landed services, regions, and non-FIS event types.

## Project layout

- `cmd/aws-health-event-lambda`: production Lambda entry point and Datadog wrapper
- `internal/healthhandler`: parsing, validation, duration calculation, logging, and metric submission
- `internal/healthhandler/testdata`: representative AWS Health payloads
- `requirements.md`: implementation requirements

## Test

The current Datadog Lambda Go dependency requires Go 1.25 or newer.

```sh
go test ./...
```

## Build

The default build produces an ARM64 `provided.al2023` bootstrap:

```sh
make build
```

Use `GOARCH=amd64 make build` for an x86-64 Lambda. Package `build/bootstrap` at the root of the deployment ZIP.

## Runtime configuration

Attach and configure the Datadog Lambda extension so it can collect stdout logs and transport custom metrics. The handler submits metrics through the current Datadog Go Lambda library and does not synchronously verify delivery.

EventBridge invokes the Lambda asynchronously. Configure a Lambda asynchronous on-failure destination or Lambda DLQ for handler errors. An EventBridge target DLQ only covers delivery failures before Lambda accepts the invocation.

## Datadog query model

- Correlate lifecycle records into one outage using `@aws_health.event_arn`.
- Suppress exact retry/backup duplicates with `@aws_health.event_arn` plus `@aws_health.communication_id`.
- Read AWS-declared duration from `@aws_health.duration_seconds` only where `@aws_health.duration_calculation_status:calculated`.
- Use the custom metric only for notification-activity trends.
