package claude

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"
)

func TestRefreshLostResponseDoesNotImmediatelyReplayRotatingToken(t *testing.T) {
	resetClaudeRefreshState()
	defer resetClaudeRefreshState()
	calls := 0
	auth := &ClaudeAuth{httpClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, syscall.ECONNRESET
		}
		return &http.Response{StatusCode: 400, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`)), Request: req}, nil
	})}}
	_, err := auth.RefreshTokensWithRetry(context.Background(), "test-rotation", 3)
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	if !strings.Contains(err.Error(), "after 1 attempts") {
		t.Fatal("attempt count was overstated")
	}
}

func TestRefreshTerminalClassification(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{400, `{"error":"invalid_grant","error_description":"Refresh token expired"}`, true},
		{401, `{"error":"invalid_grant"}`, true},
		{400, `{"error":"invalid_request"}`, false},
		{429, `{"error":"invalid_grant"}`, false},
		{503, `{"error":"invalid_grant"}`, false},
		{400, `upstream unavailable`, false},
	} {
		e := &refreshHTTPError{status: tc.status, message: tc.body}
		if e.IsTerminalAuth() != tc.want {
			t.Fatalf("status=%d body=%s", tc.status, tc.body)
		}
	}
	if isClaudeRefreshRetryable(errors.New("unknown transport outcome")) {
		t.Fatal("ambiguous transport error immediately retryable")
	}
	if !isClaudeRefreshRetryable(&refreshHTTPError{status: 503, retryable: true}) {
		t.Fatal("explicit temporary rejection must remain retryable")
	}
}
