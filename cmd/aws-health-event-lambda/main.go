package main

import (
	"context"
	"encoding/json"
	"os"

	ddlambda "github.com/DataDog/dd-trace-go/contrib/aws/datadog-lambda-go/v2"
	"github.com/aws/aws-lambda-go/lambda"

	"github.com/codengsht/codex-health-lambda/internal/healthhandler"
)

type rawLambdaHandler struct {
	handle func(context.Context, json.RawMessage) error
}

var _ lambda.Handler = rawLambdaHandler{}

// Invoke implements lambda.Handler and deliberately passes the untouched
// invocation payload into the application handler. This keeps envelope parse
// failures observable instead of letting aws-lambda-go reject malformed JSON
// before the application can emit its structured failure log.
func (h rawLambdaHandler) Invoke(ctx context.Context, payload []byte) ([]byte, error) {
	if err := h.handle(ctx, json.RawMessage(payload)); err != nil {
		return nil, err
	}
	return []byte("null"), nil
}

func main() {
	handler := healthhandler.New(os.Stdout, ddlambda.Metric)
	rawHandler := rawLambdaHandler{handle: handler.Handle}
	lambda.Start(ddlambda.WrapLambdaHandlerInterface(rawHandler, nil))
}
