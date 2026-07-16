package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestRawLambdaHandlerPassesPayloadWithoutDeserializing(t *testing.T) {
	payload := []byte(`{"malformed":`)
	called := false
	handler := rawLambdaHandler{
		handle: func(_ context.Context, raw json.RawMessage) error {
			called = true
			if !bytes.Equal(raw, payload) {
				t.Errorf("raw payload = %q, want %q", raw, payload)
			}
			return nil
		},
	}

	response, err := handler.Invoke(context.Background(), payload)
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if !called {
		t.Fatal("application handler was not called")
	}
	if string(response) != "null" {
		t.Errorf("response = %q, want null", response)
	}
}

func TestRawLambdaHandlerReturnsApplicationError(t *testing.T) {
	sentinel := errors.New("handler failed")
	handler := rawLambdaHandler{
		handle: func(context.Context, json.RawMessage) error {
			return sentinel
		},
	}

	response, err := handler.Invoke(context.Background(), []byte(`{}`))
	if !errors.Is(err, sentinel) {
		t.Fatalf("Invoke() error = %v, want application error", err)
	}
	if response != nil {
		t.Errorf("response = %q, want nil on error", response)
	}
}
