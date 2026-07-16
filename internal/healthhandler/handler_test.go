package healthhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

type metricCall struct {
	name  string
	value float64
	tags  []string
}

type metricRecorder struct {
	calls      []metricCall
	beforeEmit func()
}

func (r *metricRecorder) emit(name string, value float64, tags ...string) {
	if r.beforeEmit != nil {
		r.beforeEmit()
	}
	r.calls = append(r.calls, metricCall{
		name:  name,
		value: value,
		tags:  append([]string(nil), tags...),
	})
}

func TestHandleClosedEventEmitsAuthoritativeLogThenMetric(t *testing.T) {
	raw := loadFixture(t)
	var output bytes.Buffer
	recorder := &metricRecorder{
		beforeEmit: func() {
			if output.Len() == 0 {
				t.Fatal("metric was emitted before the success log")
			}
		},
	}
	handler := New(&output, recorder.emit)

	if err := handler.Handle(context.Background(), raw); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if got := bytes.Count(output.Bytes(), []byte{'\n'}); got != 1 {
		t.Fatalf("structured log physical newline count = %d, want 1; output=%q", got, output.String())
	}

	var record successLog
	decodeLog(t, output.Bytes(), &record)
	if record.RecordType != successRecordType {
		t.Errorf("record_type = %q, want %q", record.RecordType, successRecordType)
	}
	if record.EventBridge.ReceivingAccount != "123456789012" {
		t.Errorf("receiving_account = %q", record.EventBridge.ReceivingAccount)
	}
	if record.EventBridge.DeliveryRegion != "us-west-2" {
		t.Errorf("delivery_region = %q, want us-west-2", record.EventBridge.DeliveryRegion)
	}
	if record.AWSHealth.EventRegion != "us-east-1" {
		t.Errorf("event_region = %q, want impacted region us-east-1", record.AWSHealth.EventRegion)
	}
	if record.AWSHealth.AffectedAccount != "123456789012" {
		t.Errorf("affected_account = %q", record.AWSHealth.AffectedAccount)
	}
	if record.AWSHealth.DurationSeconds == nil || *record.AWSHealth.DurationSeconds != 10_800 {
		t.Errorf("duration_seconds = %v, want 10800", record.AWSHealth.DurationSeconds)
	}
	if record.AWSHealth.DurationCalculationStatus != "calculated" {
		t.Errorf("duration_calculation_status = %q", record.AWSHealth.DurationCalculationStatus)
	}
	if record.AWSHealth.LatestDescription != "The service has recovered.\nNo further impact is expected." {
		t.Errorf("latest_description = %q", record.AWSHealth.LatestDescription)
	}
	if record.AWSHealth.AffectedEntities == nil || len(*record.AWSHealth.AffectedEntities) != 0 {
		t.Errorf("affected_entities = %#v, want present empty array", record.AWSHealth.AffectedEntities)
	}
	if record.AWSHealth.BackupEvent == nil || *record.AWSHealth.BackupEvent != "false" {
		t.Errorf("backup_event = %v, want string false", record.AWSHealth.BackupEvent)
	}

	if len(recorder.calls) != 1 {
		t.Fatalf("metric calls = %d, want 1", len(recorder.calls))
	}
	wantTags := []string{
		"aws_service:EC2",
		"event_type_category:issue",
		"event_scope_code:PUBLIC",
		"health_status:closed",
		"event_region:us-east-1",
	}
	if recorder.calls[0].name != notificationActivityMetric || recorder.calls[0].value != 1 {
		t.Errorf("metric = %#v", recorder.calls[0])
	}
	if !reflect.DeepEqual(recorder.calls[0].tags, wantTags) {
		t.Errorf("metric tags = %#v, want %#v", recorder.calls[0].tags, wantTags)
	}
	for _, tag := range recorder.calls[0].tags {
		if strings.Contains(tag, record.AWSHealth.EventARN) || strings.Contains(tag, record.AWSHealth.CommunicationID) {
			t.Errorf("metric contains unique identifier tag %q", tag)
		}
	}
}

func TestDurationCalculationStates(t *testing.T) {
	tests := []struct {
		name       string
		status     string
		endTime    any
		wantStatus string
		wantValue  *int64
	}{
		{name: "open with end time", status: "open", endTime: "Fri, 27 Jan 2023 09:01:22 GMT", wantStatus: "not_final"},
		{name: "upcoming without end time", status: "upcoming", endTime: nil, wantStatus: "not_final"},
		{name: "closed missing end time", status: "closed", endTime: nil, wantStatus: "missing_end_time"},
		{name: "closed invalid end time", status: "closed", endTime: "not-a-time", wantStatus: "invalid_end_time"},
		{name: "closed negative duration", status: "closed", endTime: "Fri, 27 Jan 2023 05:01:22 GMT", wantStatus: "negative_duration"},
		{name: "future status", status: "monitoring", endTime: "Fri, 27 Jan 2023 09:01:22 GMT", wantStatus: "unsupported_status"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := mutateFixture(t, func(_ map[string]any, detail map[string]any) {
				detail["statusCode"] = test.status
				if test.endTime == nil {
					delete(detail, "endTime")
				} else {
					detail["endTime"] = test.endTime
				}
			})

			var output bytes.Buffer
			recorder := &metricRecorder{}
			handler := New(&output, recorder.emit)
			if err := handler.Handle(context.Background(), raw); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}

			var record successLog
			decodeLog(t, output.Bytes(), &record)
			if record.AWSHealth.DurationCalculationStatus != test.wantStatus {
				t.Errorf("duration_calculation_status = %q, want %q", record.AWSHealth.DurationCalculationStatus, test.wantStatus)
			}
			if test.wantValue == nil && record.AWSHealth.DurationSeconds != nil {
				t.Errorf("duration_seconds = %v, want omitted", *record.AWSHealth.DurationSeconds)
			}
			if len(recorder.calls) != 1 {
				t.Errorf("metric calls = %d, want 1", len(recorder.calls))
			}
		})
	}
}

func TestValidationFailureListsAllFieldsAndSkipsMetric(t *testing.T) {
	raw := mutateFixture(t, func(_ map[string]any, detail map[string]any) {
		detail["eventArn"] = " "
		delete(detail, "service")
		detail["startTime"] = "invalid-start"
		detail["lastUpdatedTime"] = "invalid-update"
	})

	var output bytes.Buffer
	recorder := &metricRecorder{}
	handler := New(&output, recorder.emit)
	err := handler.Handle(context.Background(), raw)
	if err == nil {
		t.Fatal("Handle() error = nil, want validation error")
	}

	var record failureLog
	decodeLog(t, output.Bytes(), &record)
	if record.RecordType != failureRecordType || record.FailureStage != "validation" {
		t.Errorf("failure record = %#v", record)
	}
	wantFields := []string{"eventArn", "service", "startTime", "lastUpdatedTime"}
	if !reflect.DeepEqual(record.MissingOrInvalidFields, wantFields) {
		t.Errorf("missing_or_invalid_fields = %#v, want %#v", record.MissingOrInvalidFields, wantFields)
	}
	if record.EventBridge == nil || record.EventBridge.ID == "" {
		t.Errorf("validation failure omitted available envelope metadata: %#v", record.EventBridge)
	}
	if len(recorder.calls) != 0 {
		t.Errorf("metric calls = %d, want 0", len(recorder.calls))
	}
}

func TestParseFailuresReturnErrorsAndSkipMetric(t *testing.T) {
	tests := []struct {
		name      string
		raw       json.RawMessage
		wantStage string
	}{
		{name: "malformed envelope", raw: json.RawMessage(`{"detail":`), wantStage: "envelope_parse"},
		{name: "null envelope", raw: json.RawMessage(`null`), wantStage: "envelope_parse"},
		{name: "missing detail", raw: envelopeWithoutDetail(t), wantStage: "detail_parse"},
		{name: "null detail", raw: replaceDetail(t, nil), wantStage: "detail_parse"},
		{name: "array detail", raw: replaceDetail(t, []any{}), wantStage: "detail_parse"},
		{name: "wrong optional backup type", raw: mutateFixture(t, func(_ map[string]any, detail map[string]any) {
			detail["backupEvent"] = false
		}), wantStage: "detail_parse"},
		{name: "wrong affected account type", raw: mutateFixture(t, func(_ map[string]any, detail map[string]any) {
			detail["affectedAccount"] = 123456789012
		}), wantStage: "detail_parse"},
		{name: "wrong affected entity member type", raw: mutateFixture(t, func(_ map[string]any, detail map[string]any) {
			detail["affectedEntities"] = []any{map[string]any{"entityValue": 123}}
		}), wantStage: "detail_parse"},
		{name: "null event description member", raw: mutateFixture(t, func(_ map[string]any, detail map[string]any) {
			detail["eventDescription"] = []any{nil}
		}), wantStage: "detail_parse"},
		{name: "null affected entity member", raw: mutateFixture(t, func(_ map[string]any, detail map[string]any) {
			detail["affectedEntities"] = []any{nil}
		}), wantStage: "detail_parse"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			recorder := &metricRecorder{}
			handler := New(&output, recorder.emit)
			if err := handler.Handle(context.Background(), test.raw); err == nil {
				t.Fatal("Handle() error = nil, want parse error")
			}

			var record failureLog
			decodeLog(t, output.Bytes(), &record)
			if record.FailureStage != test.wantStage {
				t.Errorf("failure_stage = %q, want %q", record.FailureStage, test.wantStage)
			}
			if len(recorder.calls) != 0 {
				t.Errorf("metric calls = %d, want 0", len(recorder.calls))
			}
		})
	}
}

func TestInvalidAffectedAccountIsOmitted(t *testing.T) {
	raw := mutateFixture(t, func(_ map[string]any, detail map[string]any) {
		detail["affectedAccount"] = "not-an-account"
	})

	var output bytes.Buffer
	handler := New(&output, (&metricRecorder{}).emit)
	if err := handler.Handle(context.Background(), raw); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	var record map[string]any
	decodeLog(t, output.Bytes(), &record)
	health := record["aws_health"].(map[string]any)
	if _, exists := health["affected_account"]; exists {
		t.Errorf("affected_account should be omitted: %#v", health["affected_account"])
	}
	eventbridge := record["eventbridge"].(map[string]any)
	if eventbridge["receiving_account"] != "123456789012" {
		t.Errorf("receiving_account = %#v", eventbridge["receiving_account"])
	}
}

func TestDescriptionSelectionPrefersNonEmptyEnglishThenFallsBack(t *testing.T) {
	tests := []struct {
		name         string
		descriptions []any
		want         string
	}{
		{
			name: "English preferred",
			descriptions: []any{
				map[string]any{"language": "fr_FR", "latestDescription": "francais"},
				map[string]any{"language": "en_US", "latestDescription": "english"},
			},
			want: "english",
		},
		{
			name: "blank English falls back",
			descriptions: []any{
				map[string]any{"language": "en_US", "latestDescription": "  "},
				map[string]any{"language": "fr_FR", "latestDescription": "francais"},
			},
			want: "francais",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := mutateFixture(t, func(_ map[string]any, detail map[string]any) {
				detail["eventDescription"] = test.descriptions
			})
			var output bytes.Buffer
			handler := New(&output, (&metricRecorder{}).emit)
			if err := handler.Handle(context.Background(), raw); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			var record successLog
			decodeLog(t, output.Bytes(), &record)
			if record.AWSHealth.LatestDescription != test.want {
				t.Errorf("latest_description = %q, want %q", record.AWSHealth.LatestDescription, test.want)
			}
		})
	}
}

func TestDuplicateInvocationEmitsTelemetryForEachDelivery(t *testing.T) {
	var output bytes.Buffer
	recorder := &metricRecorder{}
	handler := New(&output, recorder.emit)
	raw := loadFixture(t)

	for invocation := 0; invocation < 2; invocation++ {
		if err := handler.Handle(context.Background(), raw); err != nil {
			t.Fatalf("Handle() invocation %d error = %v", invocation, err)
		}
	}

	if got := bytes.Count(output.Bytes(), []byte{'\n'}); got != 2 {
		t.Errorf("structured log count = %d, want 2", got)
	}
	if len(recorder.calls) != 2 {
		t.Errorf("metric calls = %d, want 2", len(recorder.calls))
	}
}

func TestSuccessLogWriteFailureReturnsErrorAndSkipsMetric(t *testing.T) {
	sentinel := errors.New("writer unavailable")
	recorder := &metricRecorder{}
	handler := New(errorWriter{err: sentinel}, recorder.emit)

	err := handler.Handle(context.Background(), loadFixture(t))
	if !errors.Is(err, sentinel) {
		t.Fatalf("Handle() error = %v, want writer error", err)
	}
	if len(recorder.calls) != 0 {
		t.Errorf("metric calls = %d, want 0", len(recorder.calls))
	}
}

func TestFailureLogWriteFailureStillReturnsError(t *testing.T) {
	sentinel := errors.New("writer unavailable")
	recorder := &metricRecorder{}
	handler := New(errorWriter{err: sentinel}, recorder.emit)

	err := handler.Handle(context.Background(), json.RawMessage(`null`))
	if !errors.Is(err, sentinel) {
		t.Fatalf("Handle() error = %v, want joined writer error", err)
	}
	if len(recorder.calls) != 0 {
		t.Errorf("metric calls = %d, want 0", len(recorder.calls))
	}
}

type errorWriter struct {
	err error
}

func (w errorWriter) Write(_ []byte) (int, error) {
	return 0, w.err
}

func loadFixture(t *testing.T) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("testdata/public-health-event.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return raw
}

func mutateFixture(t *testing.T, mutate func(envelope map[string]any, detail map[string]any)) json.RawMessage {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(loadFixture(t), &envelope); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	detail, ok := envelope["detail"].(map[string]any)
	if !ok {
		t.Fatal("fixture detail is not an object")
	}
	mutate(envelope, detail)
	return marshalEvent(t, envelope)
}

func envelopeWithoutDetail(t *testing.T) json.RawMessage {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(loadFixture(t), &envelope); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	delete(envelope, "detail")
	return marshalEvent(t, envelope)
}

func replaceDetail(t *testing.T, detail any) json.RawMessage {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal(loadFixture(t), &envelope); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	envelope["detail"] = detail
	return marshalEvent(t, envelope)
}

func marshalEvent(t *testing.T, envelope map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("encode event: %v", err)
	}
	return raw
}

func decodeLog(t *testing.T, raw []byte, destination any) {
	t.Helper()
	if err := json.Unmarshal(raw, destination); err != nil {
		t.Fatalf("decode structured log: %v; output=%q", err, raw)
	}
}
