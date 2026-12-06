package maps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"ryde-service/internal/httpclient"
	"ryde-service/internal/model"
)

const (
	apiKeyHeader    = "X-Goog-Api-Key"
	fieldMaskHeader = "X-Goog-FieldMask"

	requestTimeout = 5 * time.Second

	// Every Google call asks for Indonesian results in Indonesia (plan T-12 D3).
	regionCode   = "ID"
	languageCode = "id"
)

// googleCall is one request to a Google Maps Platform REST API. The API key travels in a
// header, never in the URL, so it cannot show up in logs or errors.
type googleCall struct {
	api       string // name used in error messages, e.g. "routes api"
	method    string
	url       string
	fieldMask string // Google requires one; it also keeps the answer (and the bill) small
	body      any    // encoded as JSON; nil sends no body
}

// StatusError is a Google answer with a status other than 200. errors.Is(err,
// model.ErrMapsUnavailable) is true for it; callers that give a status its own meaning (404 for
// an unknown place) check Status with errors.As. Of the body only the machine-readable reason is
// kept (for example API_KEY_INVALID); the message can echo the request.
type StatusError struct {
	API    string
	Status int
	Reason string // google.rpc.ErrorInfo reason, "" when Google sent none
}

func (e *StatusError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("%s: %s answered %d (%s)", model.ErrMapsUnavailable, e.API, e.Status, e.Reason)
	}
	return fmt.Sprintf("%s: %s answered %d", model.ErrMapsUnavailable, e.API, e.Status)
}

func (e *StatusError) Unwrap() error { return model.ErrMapsUnavailable }

// doGoogle sends call with apiKey on client and decodes a 200 answer into out. Every failure
// wraps model.ErrMapsUnavailable: an unreachable Google, a non-200 answer (as *StatusError, also
// a 3xx, since redirects are never followed) or an answer that is not the expected JSON.
func doGoogle(ctx context.Context, client *http.Client, apiKey string, call googleCall, out any) error {
	var body io.Reader
	if call.body != nil {
		encoded, err := json.Marshal(call.body)
		if err != nil {
			return fmt.Errorf("maps: encode %s request: %w", call.api, err)
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, call.method, call.url, body)
	if err != nil {
		return fmt.Errorf("maps: build %s request: %w", call.api, err)
	}
	if call.body != nil {
		req.Header.Set("Content-Type", httpclient.ContentTypeJSON)
	}
	req.Header.Set(apiKeyHeader, apiKey)
	req.Header.Set(fieldMaskHeader, call.fieldMask)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", model.ErrMapsUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &StatusError{API: call.api, Status: resp.StatusCode, Reason: errorReason(resp.Body)}
	}
	if err := httpclient.DecodeJSON(resp.Body, out); err != nil {
		return fmt.Errorf("%w: decode %s answer: %w", model.ErrMapsUnavailable, call.api, err)
	}
	return nil
}

// googleErrorBody is the error answer of Google APIs (google.rpc.Status).
type googleErrorBody struct {
	Error struct {
		Details []struct {
			Reason string `json:"reason"`
		} `json:"details"`
	} `json:"error"`
}

// errorReason returns the first ErrorInfo reason of a Google error answer, or "" when there is
// none or the body is not JSON. The rest of the body is drained, so the connection can be reused.
func errorReason(body io.Reader) string {
	defer httpclient.Drain(body)
	var decoded googleErrorBody
	if httpclient.DecodeJSON(body, &decoded) != nil {
		return ""
	}
	for _, d := range decoded.Error.Details {
		if d.Reason != "" {
			return d.Reason
		}
	}
	return ""
}
