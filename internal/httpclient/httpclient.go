// Package httpclient holds the safety rules every outbound HTTP call of the service follows, so they
// live in one place: a timeout, never following redirects (Go would forward custom headers such as
// API keys and Authorization to the redirect target), and response bodies read only up to a cap.
package httpclient

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const (
	// ContentTypeJSON is the media type of JSON requests and answers.
	ContentTypeJSON = "application/json"
	// MaxResponseBytes caps how much of an answer is read; every expected answer is far below it.
	MaxResponseBytes = 1 << 20
)

// New returns a copy of base, or a new client when base is nil, with the given timeout (base keeps
// its own) and redirects turned off: a 3xx answer is returned to the caller as it is.
func New(timeout time.Duration, base *http.Client) *http.Client {
	client := http.Client{Timeout: timeout}
	if base != nil {
		client = *base
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

// DecodeJSON decodes at most MaxResponseBytes of r into v.
func DecodeJSON(r io.Reader, v any) error {
	return json.NewDecoder(io.LimitReader(r, MaxResponseBytes)).Decode(v)
}

// Drain reads and drops at most MaxResponseBytes of an answer that is not used, so the connection
// can be reused. Error answers are drained, not kept: they can echo request details.
func Drain(r io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r, MaxResponseBytes))
}
