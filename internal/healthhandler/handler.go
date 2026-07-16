package healthhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// MetricEmitter matches ddlambda.Metric while keeping the handler independently
// testable and free of transport concerns.
type MetricEmitter func(name string, value float64, tags ...string)

// Handler processes one EventBridge-delivered AWS Health event per invocation.
type Handler struct {
	output     io.Writer
	emitMetric MetricEmitter
}

// New constructs a Handler. Both dependencies are required because dropping
// either the authoritative log or the notification metric is a configuration bug.
func New(output io.Writer, emitMetric MetricEmitter) *Handler {
	if output == nil {
		panic("healthhandler: output writer is required")
	}
	if emitMetric == nil {
		panic("healthhandler: metric emitter is required")
	}

	return &Handler{
		output:     output,
		emitMetric: emitMetric,
	}
}

// Handle parses, validates, and emits telemetry for exactly one AWS Health event.
func (h *Handler) Handle(_ context.Context, raw json.RawMessage) error {
	var envelope eventBridgeEnvelope
	if !isJSONObject(raw) {
		return h.fail(
			"envelope_parse",
			"Failed to parse EventBridge envelope",
			nil,
			nil,
			errors.New("EventBridge envelope must be a JSON object"),
		)
	}

	if err := json.Unmarshal(raw, &envelope); err != nil {
		return h.fail(
			"envelope_parse",
			"Failed to parse EventBridge envelope",
			&envelope,
			nil,
			fmt.Errorf("deserialize EventBridge envelope: %w", err),
		)
	}

	if !isJSONObject(envelope.Detail) {
		return h.fail(
			"detail_parse",
			"Failed to parse AWS Health event detail",
			&envelope,
			nil,
			errors.New("AWS Health event detail must be a JSON object"),
		)
	}

	var detail healthEventDetail
	if err := json.Unmarshal(envelope.Detail, &detail); err != nil {
		return h.fail(
			"detail_parse",
			"Failed to parse AWS Health event detail",
			&envelope,
			nil,
			fmt.Errorf("deserialize AWS Health event detail: %w", err),
		)
	}
	if err := validateCompositeFields(detail); err != nil {
		return h.fail(
			"detail_parse",
			"Failed to parse AWS Health event detail",
			&envelope,
			nil,
			err,
		)
	}

	invalidFields := validateRequiredFields(detail)
	if len(invalidFields) > 0 {
		return h.fail(
			"validation",
			"AWS Health event failed validation",
			&envelope,
			invalidFields,
			fmt.Errorf("missing or invalid required fields: %s", strings.Join(invalidFields, ", ")),
		)
	}

	record := buildSuccessLog(envelope, detail)
	if err := writeJSONLine(h.output, record); err != nil {
		return fmt.Errorf("write AWS Health success log: %w", err)
	}

	h.emitMetric(
		notificationActivityMetric,
		1,
		"aws_service:"+detail.Service,
		"event_type_category:"+detail.EventTypeCategory,
		"event_scope_code:"+detail.EventScopeCode,
		"health_status:"+detail.StatusCode,
		"event_region:"+detail.EventRegion,
	)

	return nil
}

func (h *Handler) fail(
	stage string,
	message string,
	envelope *eventBridgeEnvelope,
	invalidFields []string,
	cause error,
) error {
	record := failureLog{
		RecordType:             failureRecordType,
		FailureStage:           stage,
		Message:                message,
		MissingOrInvalidFields: invalidFields,
		EventBridge:            optionalEventBridgeLog(envelope),
	}

	if err := writeJSONLine(h.output, record); err != nil {
		return errors.Join(cause, fmt.Errorf("write AWS Health failure log: %w", err))
	}

	return cause
}

func buildSuccessLog(envelope eventBridgeEnvelope, detail healthEventDetail) successLog {
	durationSeconds, durationStatus := calculateDuration(detail)

	health := awsHealthLog{
		EventARN:                  detail.EventARN,
		CommunicationID:           detail.CommunicationID,
		Service:                   detail.Service,
		EventTypeCode:             detail.EventTypeCode,
		EventTypeCategory:         detail.EventTypeCategory,
		EventScopeCode:            detail.EventScopeCode,
		StatusCode:                detail.StatusCode,
		StartTime:                 detail.StartTime,
		EndTime:                   detail.EndTime,
		LastUpdatedTime:           detail.LastUpdatedTime,
		EventRegion:               detail.EventRegion,
		LatestDescription:         latestDescription(detail.EventDescription),
		AffectedEntities:          mapAffectedEntities(detail.AffectedEntities),
		BackupEvent:               detail.BackupEvent,
		Page:                      detail.Page,
		TotalPages:                detail.TotalPages,
		DurationSeconds:           durationSeconds,
		DurationCalculationStatus: durationStatus,
	}

	if detail.AffectedAccount != nil && validAWSAccountID(*detail.AffectedAccount) {
		health.AffectedAccount = *detail.AffectedAccount
	}

	return successLog{
		RecordType:  successRecordType,
		Message:     "Processed AWS Health event",
		EventBridge: eventBridgeMetadata(envelope),
		AWSHealth:   health,
	}
}

func validateRequiredFields(detail healthEventDetail) []string {
	invalid := make([]string, 0, 10)

	required := []struct {
		name  string
		value string
	}{
		{name: "eventArn", value: detail.EventARN},
		{name: "communicationId", value: detail.CommunicationID},
		{name: "service", value: detail.Service},
		{name: "eventTypeCode", value: detail.EventTypeCode},
		{name: "eventTypeCategory", value: detail.EventTypeCategory},
		{name: "eventScopeCode", value: detail.EventScopeCode},
		{name: "statusCode", value: detail.StatusCode},
		{name: "startTime", value: detail.StartTime},
		{name: "lastUpdatedTime", value: detail.LastUpdatedTime},
		{name: "eventRegion", value: detail.EventRegion},
	}

	present := make(map[string]bool, len(required))
	for _, field := range required {
		present[field.name] = strings.TrimSpace(field.value) != ""
		if !present[field.name] {
			invalid = append(invalid, field.name)
		}
	}

	if present["startTime"] {
		if _, err := parseHealthEventTime(detail.StartTime); err != nil {
			invalid = append(invalid, "startTime")
		}
	}
	if present["lastUpdatedTime"] {
		if _, err := parseHealthEventTime(detail.LastUpdatedTime); err != nil {
			invalid = append(invalid, "lastUpdatedTime")
		}
	}

	return invalid
}

func validateCompositeFields(detail healthEventDetail) error {
	if detail.EventDescription != nil {
		for index, description := range *detail.EventDescription {
			if description == nil {
				return fmt.Errorf("eventDescription[%d] must be a JSON object", index)
			}
		}
	}
	if detail.AffectedEntities != nil {
		for index, entity := range *detail.AffectedEntities {
			if entity == nil {
				return fmt.Errorf("affectedEntities[%d] must be a JSON object", index)
			}
		}
	}

	return nil
}

func calculateDuration(detail healthEventDetail) (*int64, string) {
	switch detail.StatusCode {
	case "open", "upcoming":
		return nil, "not_final"
	case "closed":
		if detail.EndTime == nil {
			return nil, "missing_end_time"
		}

		end, err := parseHealthEventTime(*detail.EndTime)
		if err != nil {
			return nil, "invalid_end_time"
		}

		start, err := parseHealthEventTime(detail.StartTime)
		if err != nil {
			// Required-field validation runs before duration calculation.
			return nil, "invalid_start_time"
		}
		if end.Before(start) {
			return nil, "negative_duration"
		}

		seconds := int64(end.Sub(start).Seconds())
		return &seconds, "calculated"
	default:
		return nil, "unsupported_status"
	}
}

func latestDescription(descriptions *[]*eventDescription) string {
	if descriptions == nil {
		return ""
	}

	for _, description := range *descriptions {
		if description.Language == "en_US" && strings.TrimSpace(description.LatestDescription) != "" {
			return description.LatestDescription
		}
	}
	for _, description := range *descriptions {
		if strings.TrimSpace(description.LatestDescription) != "" {
			return description.LatestDescription
		}
	}

	return ""
}

func mapAffectedEntities(entities *[]*affectedEntity) *[]affectedEntityLog {
	if entities == nil {
		return nil
	}

	mapped := make([]affectedEntityLog, 0, len(*entities))
	for _, entity := range *entities {
		mapped = append(mapped, affectedEntityLog{
			EntityValue:     entity.EntityValue,
			LastUpdatedTime: entity.LastUpdatedTime,
			Status:          entity.Status,
		})
	}

	return &mapped
}

func eventBridgeMetadata(envelope eventBridgeEnvelope) eventBridgeLog {
	return eventBridgeLog{
		ID:               nonBlank(envelope.ID),
		Source:           nonBlank(envelope.Source),
		DetailType:       nonBlank(envelope.DetailType),
		ReceivingAccount: nonBlank(envelope.Account),
		DeliveryRegion:   nonBlank(envelope.Region),
		NotificationTime: nonBlank(envelope.Time),
	}
}

func optionalEventBridgeLog(envelope *eventBridgeEnvelope) *eventBridgeLog {
	if envelope == nil {
		return nil
	}

	metadata := eventBridgeMetadata(*envelope)
	if metadata == (eventBridgeLog{}) {
		return nil
	}

	return &metadata
}

func nonBlank(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return value
}

func validAWSAccountID(value string) bool {
	if len(value) != 12 {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func parseHealthEventTime(value string) (time.Time, error) {
	return time.Parse(healthEventTimeFormat, value)
}

func isJSONObject(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}'
}

func writeJSONLine(output io.Writer, value any) error {
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
