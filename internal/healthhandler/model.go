package healthhandler

import "encoding/json"

const (
	healthEventTimeFormat      = "Mon, 2 Jan 2006 15:04:05 MST"
	notificationActivityMetric = "aws.health.issue.received"
	successRecordType          = "aws_health_public_issue"
	failureRecordType          = "aws_health_processing_failure"
)

type eventBridgeEnvelope struct {
	ID         string          `json:"id"`
	Source     string          `json:"source"`
	DetailType string          `json:"detail-type"`
	Account    string          `json:"account"`
	Time       string          `json:"time"`
	Region     string          `json:"region"`
	Detail     json.RawMessage `json:"detail"`
}

type healthEventDetail struct {
	EventARN          string               `json:"eventArn"`
	CommunicationID   string               `json:"communicationId"`
	Service           string               `json:"service"`
	EventTypeCode     string               `json:"eventTypeCode"`
	EventTypeCategory string               `json:"eventTypeCategory"`
	EventScopeCode    string               `json:"eventScopeCode"`
	StatusCode        string               `json:"statusCode"`
	StartTime         string               `json:"startTime"`
	EndTime           *string              `json:"endTime"`
	LastUpdatedTime   string               `json:"lastUpdatedTime"`
	EventRegion       string               `json:"eventRegion"`
	EventDescription  *[]*eventDescription `json:"eventDescription"`
	AffectedEntities  *[]*affectedEntity   `json:"affectedEntities"`
	BackupEvent       *string              `json:"backupEvent"`
	Page              *string              `json:"page"`
	TotalPages        *string              `json:"totalPages"`
	AffectedAccount   *string              `json:"affectedAccount"`
}

type eventDescription struct {
	Language          string `json:"language"`
	LatestDescription string `json:"latestDescription"`
}

type affectedEntity struct {
	EntityValue     string `json:"entityValue"`
	LastUpdatedTime string `json:"lastUpdatedTime"`
	Status          string `json:"status"`
}

type successLog struct {
	RecordType  string         `json:"record_type"`
	Message     string         `json:"message"`
	EventBridge eventBridgeLog `json:"eventbridge"`
	AWSHealth   awsHealthLog   `json:"aws_health"`
}

type eventBridgeLog struct {
	ID               string `json:"id,omitempty"`
	Source           string `json:"source,omitempty"`
	DetailType       string `json:"detail_type,omitempty"`
	ReceivingAccount string `json:"receiving_account,omitempty"`
	DeliveryRegion   string `json:"delivery_region,omitempty"`
	NotificationTime string `json:"notification_time,omitempty"`
}

type awsHealthLog struct {
	EventARN                  string               `json:"event_arn"`
	CommunicationID           string               `json:"communication_id"`
	Service                   string               `json:"service"`
	EventTypeCode             string               `json:"event_type_code"`
	EventTypeCategory         string               `json:"event_type_category"`
	EventScopeCode            string               `json:"event_scope_code"`
	StatusCode                string               `json:"status_code"`
	StartTime                 string               `json:"start_time"`
	EndTime                   *string              `json:"end_time,omitempty"`
	LastUpdatedTime           string               `json:"last_updated_time"`
	EventRegion               string               `json:"event_region"`
	LatestDescription         string               `json:"latest_description,omitempty"`
	AffectedEntities          *[]affectedEntityLog `json:"affected_entities,omitempty"`
	BackupEvent               *string              `json:"backup_event,omitempty"`
	Page                      *string              `json:"page,omitempty"`
	TotalPages                *string              `json:"total_pages,omitempty"`
	AffectedAccount           string               `json:"affected_account,omitempty"`
	DurationSeconds           *int64               `json:"duration_seconds,omitempty"`
	DurationCalculationStatus string               `json:"duration_calculation_status"`
}

type affectedEntityLog struct {
	EntityValue     string `json:"entity_value,omitempty"`
	LastUpdatedTime string `json:"last_updated_time,omitempty"`
	Status          string `json:"status,omitempty"`
}

type failureLog struct {
	RecordType             string          `json:"record_type"`
	FailureStage           string          `json:"failure_stage"`
	Message                string          `json:"message"`
	MissingOrInvalidFields []string        `json:"missing_or_invalid_fields,omitempty"`
	EventBridge            *eventBridgeLog `json:"eventbridge,omitempty"`
}
