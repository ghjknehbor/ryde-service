package httpclient_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/httpclient"
)

func TestNew_DoesNotFollowRedirects(t *testing.T) {
	authSeenElsewhere := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		authSeenElsewhere = r.Header.Get("Authorization") != ""
	}))
	t.Cleanup(elsewhere.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	client := httpclient.New(time.Second, redirecting.Client())
	req, _ := http.NewRequest(http.MethodGet, redirecting.URL, nil)
	req.Header.Set("Authorization", "Basic secret")

	resp, err := client.Do(req)

	if err != nil {
		t.Fatalf("Do() error = %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || authSeenElsewhere {
		t.Errorf("status %d, auth forwarded = %v; want the 307 returned and nothing forwarded", resp.StatusCode, authSeenElsewhere)
	}
}

func TestNew_TimeoutAndBase(t *testing.T) {
	if got := httpclient.New(3*time.Second, nil).Timeout; got != 3*time.Second {
		t.Errorf("New(3s, nil).Timeout = %v, want 3s", got)
	}
	base := &http.Client{Timeout: time.Minute}
	got := httpclient.New(3*time.Second, base)
	if got.Timeout != time.Minute || got == base || base.CheckRedirect != nil {
		t.Errorf("New(3s, base) = %+v; want a copy keeping the base timeout, base left unchanged", got)
	}
}

func TestDecodeJSON_StopsAtTheCap(t *testing.T) {
	huge := `{"a":"` + strings.Repeat("x", httpclient.MaxResponseBytes) + `"}`
	var v map[string]string

	if err := httpclient.DecodeJSON(strings.NewReader(huge), &v); err == nil {
		t.Error("DecodeJSON() of an answer over the cap = nil error, want a decode error")
	}
	if err := httpclient.DecodeJSON(strings.NewReader(`{"a":"b"}`), &v); err != nil || v["a"] != "b" {
		t.Errorf("DecodeJSON() = %v, %v; want a=b", v, err)
	}
}

func TestDrain_ReadsAtMostTheCap(t *testing.T) {
	r := strings.NewReader(strings.Repeat("x", httpclient.MaxResponseBytes+10))

	httpclient.Drain(r)

	if r.Len() != 10 {
		t.Errorf("left %d bytes, want 10 (only the cap read)", r.Len())
	}
}
