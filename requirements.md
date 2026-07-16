# Requirements Document

## Introduction

This feature is a Go (Golang) AWS Lambda function that receives AWS Health events delivered from Amazon EventBridge and emits observability telemetry. The telemetry consists of two outputs: single-line structured JSON logs written to stdout (the authoritative source of truth for outage history, counts, and AWS-declared duration) and a single lightweight notification-activity metric sample submitted through the Datadog Lambda Go library and transported by the Datadog Lambda extension. A downstream Datadog dashboard consumes this telemetry to provide organization-wide awareness of public AWS service outage candidates involving the organization's safe-landed services and regions, and to flag when the team should investigate organizational impact. Cloudability may be used afterward to identify resource inventory and cost exposure; application and error telemetry remains necessary to substantiate actual unavailability for an SLA credit request.

The Lambda's sole responsibility is to process every AWS Health event it receives and emit telemetry from it. It performs no filtering, no state persistence, and no deduplication. All event filtering (region, safe-landed services, FIS events) is performed by the EventBridge rule before the event reaches the Lambda. Downstream consumers correlate and consolidate an outage's lifecycle records on `eventArn`. If exact retry or backup-delivery deduplication is needed, they use `eventArn` together with `communicationId` so that distinct updates for the same outage are not discarded.

## Scope

### In Scope (Lambda code responsibilities)

- Parsing the incoming EventBridge envelope and the embedded AWS Health event detail
- Extracting and capturing the specified fields from both the envelope and the detail
- Validating that a minimum set of required fields is present, has the expected JSON type, and contains a non-empty value; required timestamps must also be parseable
- Computing `duration_seconds` only for `closed` events when valid start and end timestamps are present
- Emitting a single-line structured JSON log to stdout for every successfully validated event
- Invoking one lightweight notification-activity metric helper call per successfully validated event after successful log emission
- Returning a non-nil error on unparseable or invalid events so the invocation fails and is captured by the Lambda asynchronous failure destination / Lambda DLQ

### Out of Scope (context only, not Lambda functional requirements)

- EventBridge rule filtering of region, safe-landed services, or FIS events (performed before the Lambda is invoked)
- State persistence, deduplication, or any datastore (no DynamoDB or equivalent)
- The DLQ resources themselves and their configuration: both the Lambda asynchronous on-failure destination / Lambda DLQ (for handler failures) and the EventBridge rule target DLQ (for delivery failures)
- Lambda asynchronous invocation retry/tuning configuration (e.g. maximum retry attempts) applied at the infrastructure layer
- Datadog dashboard, widgets, queries, downstream lifecycle consolidation by `eventArn`, and exact-delivery deduplication by `eventArn` plus `communicationId`
- Datadog authentication and telemetry transport internals (handled by the compiled Datadog Lambda library and attached Datadog Lambda extension)

## Glossary

- **Lambda**: The Go AWS Lambda function defined by this specification that receives AWS Health events and emits telemetry.
- **EventBridge_Envelope**: The top-level EventBridge event structure delivered to the Lambda, containing fields such as `account`, `region`, `time`, and `detail`.
- **Health_Event_Detail**: The `detail` object embedded in the EventBridge_Envelope, containing AWS Health event fields.
- **Structured_Log**: A JSON object that occupies one physical stdout line and serves as the authoritative source of truth for outage data. Embedded CR/LF characters are JSON-escaped, and one trailing line terminator is permitted.
- **Notification_Activity_Metric**: A best-effort Datadog custom distribution metric (`aws.health.issue.received`) for which the Lambda submits one sample with value `1` per successfully processed invocation. Its `count` aggregation represents notification activity; it is explicitly NOT an outage count or proof of pipeline liveness.
- **Datadog_Lambda_Library**: The Go library imported by the function that provides `ddlambda.Metric(...)`. The helper buffers/submits the sample but does not report final transport success to the handler.
- **Datadog_Extension**: The Datadog Lambda extension attached to the function that handles authentication, transports metrics, and collects stdout logs. It is distinct from the Datadog_Lambda_Library compiled into the function binary.
- **Lambda_Failure_Destination**: The Lambda asynchronous on-failure destination (or Lambda dead-letter queue) to which the Lambda service routes an invocation after it exhausts asynchronous retries following a handler error. This is where malformed/invalid events are captured. The resource itself is out of scope; the handler behavior (returning a non-nil error) that triggers routing to it is in scope.
- **EventBridge_Target_DLQ**: The dead-letter queue attached to the EventBridge rule target, which captures delivery failures (e.g. permissions, throttling, unavailable target) that occur before the Lambda accepts the invocation. It does NOT capture handler errors. Out of scope.
- **Required_Field**: A field that must be present as the expected JSON type and contain a non-empty value for an event to be considered valid: `eventArn`, `communicationId`, `service`, `eventTypeCode`, `eventTypeCategory`, `eventScopeCode`, `statusCode`, `startTime`, `lastUpdatedTime`, and Event_Region (`detail.eventRegion`). In addition, `startTime` and `lastUpdatedTime` must be parseable using Health_Event_Time_Format.
- **Health_Event_Time_Format**: The AWS Health RFC2822-style timestamp layout `Mon, 2 Jan 2006 15:04:05 MST`.
- **eventArn**: The logical outage/event identity from the Health_Event_Detail, used downstream to correlate and consolidate all lifecycle communications for one outage.
- **communicationId**: The identity of an individual AWS Health communication or page. Downstream consumers pair it with `eventArn` when suppressing exact retry or backup-delivery duplicates; a different `communicationId` for the same `eventArn` can represent a legitimate update and must not be discarded as an exact duplicate.
- **duration_seconds**: A computed field equal to `endTime - startTime` in whole seconds, included on the Structured_Log only for `closed` events when both timestamps are present, parseable, and `endTime >= startTime`.
- **Receiving_Account**: The AWS account that received the event, read from the top-level EventBridge_Envelope `account` field.
- **Affected_Account**: The AWS account affected by the health event, read from `detail.affectedAccount` when present.
- **Event_Region**: The impacted region, read from `detail.eventRegion`; distinct from the top-level EventBridge delivery region.
- **Delivery_Region**: The region in which EventBridge delivered the notification, read from the top-level EventBridge_Envelope `region` field. It is diagnostic metadata and never substitutes for Event_Region.

## Requirements

### Requirement 1: Receive and Parse EventBridge Health Events

**User Story:** As an observability engineer, I want the Lambda to parse incoming AWS Health events from EventBridge, so that event data can be extracted and emitted as telemetry.

#### Acceptance Criteria

1. WHEN the Lambda is invoked with an EventBridge_Envelope whose top-level structure is parseable as valid JSON and whose `detail` object is present and parseable as a Health_Event_Detail, THE Lambda SHALL parse the EventBridge_Envelope and the embedded Health_Event_Detail and make all captured fields available for telemetry emission.
2. WHEN the Lambda is invoked, THE Lambda SHALL process exactly one Health_Event_Detail per invocation.
3. THE Lambda SHALL process every event it receives without filtering by region, service, or event type, such that no received parseable event is discarded before telemetry emission.
4. THE Lambda SHALL process every event it receives without performing deduplication, emitting telemetry for each invocation including invocations carrying a previously seen `eventArn`, `communicationId`, or both.
5. THE Lambda entry point SHALL implement the aws-lambda-go `lambda.Handler` interface (`Invoke(context.Context, []byte)`) and pass the untouched payload to the application handler as `json.RawMessage`, rather than registering a reflectively decoded EventBridge payload, so that deserialization of the EventBridge_Envelope occurs inside the application handler.
6. THE Lambda SHALL wrap the raw `lambda.Handler` with Datadog's `ddlambda.WrapLambdaHandlerInterface(...)` and SHALL deserialize the EventBridge_Envelope from the untouched raw payload inside the application handler, so that an envelope deserialization failure is observable to the application handler and can be logged.

### Requirement 2: Capture Receiving Account from the Envelope

**User Story:** As an observability engineer, I want the receiving account captured from the EventBridge envelope, so that downstream queries attribute the event to the correct account rather than reading it from the wrong location.

#### Acceptance Criteria

1. THE Lambda SHALL read Receiving_Account exclusively from the top-level EventBridge_Envelope `account` field and SHALL NOT read Receiving_Account from the Health_Event_Detail.
2. WHERE Receiving_Account is present and non-empty, THE Lambda SHALL include it in the Structured_Log as a field distinct from Affected_Account.
3. WHERE `detail.affectedAccount` is present as a valid, non-empty AWS account identifier in the Health_Event_Detail, THE Lambda SHALL read Affected_Account from `detail.affectedAccount` and include Affected_Account in the Structured_Log as a field distinct from Receiving_Account.
4. IF `detail.affectedAccount` is absent or empty, THEN THE Lambda SHALL omit Affected_Account from the Structured_Log.
5. IF `detail.affectedAccount` is present as a JSON string but does not match the expected AWS account identifier format, THEN THE Lambda SHALL continue processing and SHALL emit the Structured_Log without Affected_Account.
6. IF the top-level EventBridge_Envelope `account` field is absent or empty, THEN THE Lambda SHALL omit Receiving_Account from the Structured_Log and SHALL continue processing.
7. IF `detail.affectedAccount` is present with a JSON type other than string, THEN detail deserialization SHALL fail and the Lambda SHALL handle the invocation as a detail parse failure per Requirement 8.

### Requirement 3: Use Impacted Region from Event Detail

**User Story:** As an observability engineer, I want the impacted region read from the event detail, so that reporting reflects the region affected by the outage rather than the EventBridge delivery region.

#### Acceptance Criteria

1. THE Lambda SHALL read Event_Region exclusively from the `detail.eventRegion` field of the Health_Event_Detail.
2. THE Lambda SHALL include Event_Region in the Structured_Log.
3. THE Lambda SHALL read Delivery_Region from the top-level EventBridge_Envelope `region` field and, where present and non-empty, include it in the Structured_Log as `eventbridge.delivery_region`, distinct from Event_Region.
4. THE Lambda SHALL NOT use Delivery_Region as Event_Region or otherwise represent Delivery_Region as the impacted region.
5. THE Lambda SHALL treat Event_Region (`detail.eventRegion`) as a Required_Field, such that its absence, empty value, or failure to extract is handled as a validation failure per Requirement 5.

### Requirement 4: Capture Health Event Fields in the Structured Log

**User Story:** As an observability engineer, I want all relevant AWS Health event fields captured in the structured log, so that the log serves as the authoritative source of truth for outage history, counts, and duration.

#### Acceptance Criteria

1. THE Lambda SHALL emit the Structured_Log as a JSON object occupying one physical stdout line. Embedded carriage-return or newline characters SHALL be JSON-escaped, and exactly one trailing line terminator MAY be written after the JSON object.
2. For a successfully validated event, THE Lambda SHALL emit a success Structured_Log with top-level `record_type` equal to `aws_health_public_issue`, a human-readable `message`, an `eventbridge` object for envelope metadata, and an `aws_health` object for Health_Event_Detail attributes.
3. THE Lambda SHALL place Health event attributes under `aws_health` rather than using Datadog-reserved top-level attributes such as `service`, `status`, or `timestamp`.
4. WHEN validation succeeds per Requirement 5, THE Lambda SHALL include the following Required_Fields under `aws_health`: `event_arn`, `communication_id`, `service`, `event_type_code`, `event_type_category`, `event_scope_code`, `status_code`, `start_time`, `last_updated_time`, and `event_region`.
5. WHERE available, THE Lambda SHALL include the following EventBridge_Envelope metadata under `eventbridge`: `id`, `source`, `detail_type`, `receiving_account`, `delivery_region`, and `notification_time`.
6. WHERE `endTime` is present as a JSON string in the Health_Event_Detail, THE Lambda SHALL include it as `aws_health.end_time`; `endTime` is optional and its absence or null value SHALL NOT cause a validation failure.
7. WHERE `eventDescription` is present as an array, THE Lambda SHALL select the entry whose `language` equals `en_US` and whose `latestDescription` is non-empty when available; otherwise, it SHALL select the first entry containing a non-empty `latestDescription`. Where a matching entry exists, THE Lambda SHALL include its value as `aws_health.latest_description`, capturing only that latest update text and not a cumulative history.
8. WHERE `affectedEntities` is present as an array in the Health_Event_Detail, THE Lambda SHALL include it as `aws_health.affected_entities`; `affectedEntities` is optional.
9. WHERE `backupEvent`, `page`, or `totalPages` is present as a JSON string, THE Lambda SHALL include it as `aws_health.backup_event`, `aws_health.page`, or `aws_health.total_pages`, respectively, preserving the AWS EventBridge representation without boolean or numeric coercion. AWS represents `backupEvent` as the string `"true"` or `"false"` and page values as decimal strings. These fields are optional and support diagnosis of backup-region duplicate delivery and pagination.
10. WHERE Affected_Account is valid and present, THE Lambda SHALL include it as `aws_health.affected_account`.
11. IF an optional field is absent or null, THEN THE Lambda SHALL omit that field while still emitting the Structured_Log with the fields that are present.
12. IF any captured field is present with a non-null JSON type incompatible with the Health_Event_Detail schema, or a composite array contains an element of an incompatible type, THEN deserialization of the detail SHALL fail and the Lambda SHALL handle the invocation as a detail parse failure per Requirement 8. A JSON `null` value for a Required_Field SHALL be classified as missing/invalid under Requirement 5; a JSON `null` value for an optional field SHALL be omitted under criterion 11. The Lambda is not required to implement independent tolerant decoding for other schema-invalid optional fields.
13. IF JSON serialization or writing the success Structured_Log to stdout fails, THEN THE Lambda SHALL return a non-nil error and SHALL NOT invoke the Notification_Activity_Metric helper for that invocation.

### Requirement 5: Validate Required Fields

**User Story:** As an observability engineer, I want events missing required fields to be rejected, so that downstream consumers never receive unusable outage records that cannot be deduplicated or correlated.

#### Acceptance Criteria

1. AFTER the Health_Event_Detail is deserialized, THE Lambda SHALL validate that every Required_Field is present as the expected JSON type and contains a non-empty value: `eventArn`, `communicationId`, `service`, `eventTypeCode`, `eventTypeCategory`, `eventScopeCode`, `statusCode`, `startTime`, `lastUpdatedTime`, and Event_Region (`detail.eventRegion`).
2. THE Lambda SHALL validate that `startTime` and `lastUpdatedTime` conform to Health_Event_Time_Format. A required timestamp that is present but not parseable SHALL be treated as an invalid Required_Field.
3. IF one or more Required_Fields are missing, empty, or invalid, THEN THE Lambda SHALL emit a validation-failure Structured_Log with top-level `record_type` equal to `aws_health_processing_failure`, `failure_stage` equal to `validation`, a human-readable `message`, and a `missing_or_invalid_fields` array identifying every failed Required_Field.
4. WHEN a validation failure occurs, THE Lambda SHALL return a non-nil error from the handler so the invocation fails.
5. WHEN a validation failure occurs, THE Lambda SHALL NOT invoke the Notification_Activity_Metric helper for that invocation.
6. THE Lambda SHALL NOT treat `endTime`, Receiving_Account, Affected_Account, Delivery_Region, `affectedEntities`, `eventDescription`, `backupEvent`, `page`, or `totalPages` as Required_Fields, and their absence or null value SHALL NOT cause a validation failure.

### Requirement 6: Compute Event Duration

**User Story:** As an observability engineer, I want the event duration computed only for resolved outages, so that outage durations can be derived downstream without conflating still-open events.

#### Acceptance Criteria

1. WHEN `statusCode` equals `closed`, AND both `startTime` and `endTime` are present and conform to Health_Event_Time_Format, AND `endTime` is greater than or equal to `startTime`, THE Lambda SHALL compute `aws_health.duration_seconds` as `endTime` minus `startTime` expressed as a whole number of seconds and SHALL set `aws_health.duration_calculation_status` to `calculated`.
2. WHEN `statusCode` equals `open` or `upcoming`, THE Lambda SHALL preserve `startTime` and, where present, `endTime` in the Structured_Log, SHALL omit `aws_health.duration_seconds`, and SHALL set `aws_health.duration_calculation_status` to `not_final`.
3. IF `statusCode` equals `closed` but `endTime` is missing or null, THEN THE Lambda SHALL omit `aws_health.duration_seconds`, SHALL emit the Structured_Log with the remaining fields, and SHALL set `aws_health.duration_calculation_status` to `missing_end_time`.
4. IF `statusCode` equals `closed` and `endTime` is present as a string but does not conform to Health_Event_Time_Format, THEN THE Lambda SHALL omit `aws_health.duration_seconds`, SHALL emit the Structured_Log with the remaining fields, and SHALL set `aws_health.duration_calculation_status` to `invalid_end_time`.
5. IF `statusCode` equals `closed` and both timestamps are parseable but `endTime` is earlier than `startTime`, THEN THE Lambda SHALL omit `aws_health.duration_seconds`, SHALL emit the Structured_Log with the remaining fields, and SHALL set `aws_health.duration_calculation_status` to `negative_duration`.
6. IF `statusCode` contains any other non-empty value, THEN THE Lambda SHALL preserve `startTime` and, where present, `endTime` in the Structured_Log, SHALL omit `aws_health.duration_seconds`, and SHALL set `aws_health.duration_calculation_status` to `unsupported_status` so that a future AWS status value does not cause the event to be discarded.

### Requirement 7: Emit Notification Activity Metric

**User Story:** As an observability engineer, I want a lightweight notification-activity metric sample emitted per successfully processed event, so that notification traffic can be trended separately from unique outage counts.

#### Acceptance Criteria

1. AFTER validation succeeds and the success Structured_Log is written successfully, THE Lambda SHALL invoke `ddlambda.Metric(...)` exactly once for the Notification_Activity_Metric `aws.health.issue.received` with a sample value of exactly `1`.
2. THE Lambda SHALL attach only bounded-cardinality tags derived from the received event, using the tag keys `aws_service`, `event_type_category`, `event_scope_code`, `health_status`, and `event_region`.
3. THE Lambda SHALL exclude `eventArn`, `communicationId`, EventBridge envelope `id`, and every other per-event unique or unbounded identifier from the metric tags.
4. THE Lambda SHALL treat the custom metric as a Datadog distribution sample. Downstream consumers SHALL use its `count` aggregation for notification activity and SHALL NOT treat its sample value or aggregation as a unique outage count, cumulative total, or proof of pipeline liveness.
5. Because `ddlambda.Metric(...)` does not return final metric transport status, metric transport SHALL be treated as best-effort and SHALL NOT affect the handler result. The Lambda SHALL NOT attempt to infer or synchronously verify Datadog delivery.
6. THE Lambda SHALL NOT invoke the metric helper when an envelope or detail parse failure (Requirement 8), validation failure (Requirement 5), or success-log serialization/write failure occurs.

### Requirement 8: Fail Invalid Invocations for Asynchronous Failure Capture

**User Story:** As an observability engineer, I want unparseable or invalid events to fail the invocation so the Lambda service captures them in its asynchronous failure destination, rather than being silently dropped.

#### Acceptance Criteria

1. IF the raw JSON payload cannot be deserialized into an EventBridge_Envelope, THEN THE Lambda SHALL emit a failure Structured_Log with top-level `record_type` equal to `aws_health_processing_failure`, `failure_stage` equal to `envelope_parse`, and a human-readable `message`, and SHALL then return a non-nil error from the handler.
2. IF the EventBridge_Envelope is deserialized but `detail` is absent, null, not a JSON object, or cannot be deserialized into a Health_Event_Detail, including because any captured field has an incompatible JSON type, THEN THE Lambda SHALL emit a failure Structured_Log with top-level `record_type` equal to `aws_health_processing_failure`, `failure_stage` equal to `detail_parse`, and a human-readable `message`, and SHALL then return a non-nil error from the handler.
3. THE Lambda SHALL NOT treat the absence of an individual optional field within an otherwise parseable Health_Event_Detail as a parse failure.
4. Where envelope metadata has already been parsed, a failure Structured_Log SHALL include any available non-sensitive EventBridge diagnostic attributes under `eventbridge`, including `id`, `source`, `detail_type`, `receiving_account`, `delivery_region`, and `notification_time`. The Lambda SHALL NOT include the complete raw event payload in a failure log.
5. WHEN the Lambda returns an error due to a parse failure, validation failure, or success-log serialization/write failure, THE Lambda SHALL NOT invoke the Notification_Activity_Metric helper for that invocation.
6. THE Lambda SHALL signal failure only by returning a non-nil error from the handler, relying on the Lambda service's asynchronous retry behavior and the Lambda_Failure_Destination to capture the failed invocation.
7. THE Lambda SHALL NOT itself write to, create, or manage any dead-letter queue, and SHALL NOT rely on the EventBridge_Target_DLQ (which captures pre-invocation delivery failures) to capture handler errors.
