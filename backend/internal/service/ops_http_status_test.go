package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpsHTTPStatusEvidence(t *testing.T) {
	for _, tc := range []struct {
		name           string
		resp           int
		err            error
		wire, intended int
		stage          string
	}{
		{"credentials", 0, nil, 503, 0, "account_auth"},
		{"dns", 0, &net.DNSError{Err: "not found"}, 502, 0, "dns"},
		{"tls", 0, errors.New("tls: handshake failure"), 502, 0, "tls"},
		{"proxy", 0, errors.New("proxyconnect tcp: connection refused"), 502, 0, "proxy"},
		{"timeout", 0, context.DeadlineExceeded, 504, 0, "timeout"},
		{"limit", 429, nil, 503, 0, "http"},
		{"overload", 529, nil, 503, 0, "http"},
		{"stream", 200, nil, 200, 429, "stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), egressContextKey{}, &egressContext{})
			SelectEgress(ctx, &Account{ID: 1}, 0, "")
			entry := &OpsInsertErrorLogInput{ErrorOwner: "provider", ErrorPhase: "upstream"}
			if tc.resp != 0 {
				ObserveOpsHTTP(ctx, 1, &http.Response{StatusCode: tc.resp}, nil, false)
			} else if tc.err != nil {
				ObserveOpsHTTP(ctx, 1, nil, tc.err, true)
			} else {
				entry.ErrorPhase = "account_auth"
			}
			FinalizeOpsHTTP(ctx, entry, tc.wire, tc.intended, tc.intended != 0, false)
			require.Equal(t, tc.stage, entry.FailureStage)
			require.Equal(t, tc.wire, entry.GatewayHTTPStatus)
			require.Equal(t, tc.intended, entry.InferredStatusCode)
			if tc.resp == 0 {
				require.Nil(t, entry.UpstreamStatusCode)
			} else {
				require.Equal(t, tc.resp, *entry.UpstreamStatusCode)
			}
		})
	}
}

func TestOpsHTTPFailoverPreservesOnlyFailedAttempt(t *testing.T) {
	ctx := context.WithValue(t.Context(), egressContextKey{}, &egressContext{})
	SelectEgress(ctx, &Account{ID: 1}, 0, "")
	ObserveOpsHTTP(ctx, 1, &http.Response{StatusCode: 429}, nil, false)
	ev := &OpsUpstreamErrorEvent{AccountID: 1}
	attachEgress(ctx, ev)
	SelectEgress(ctx, &Account{ID: 2}, 0, "")
	entry := &OpsInsertErrorLogInput{ErrorOwner: "provider", ErrorPhase: "account_auth", UpstreamErrors: []*OpsUpstreamErrorEvent{ev, {Stage: "account_auth"}}}
	FinalizeOpsHTTP(ctx, entry, 503, 0, false, false)
	require.Nil(t, entry.UpstreamStatusCode)
	ObserveOpsHTTP(ctx, 2, &http.Response{StatusCode: 200}, nil, false)
	entry = &OpsInsertErrorLogInput{ErrorOwner: "provider", ErrorPhase: "upstream", UpstreamErrors: []*OpsUpstreamErrorEvent{ev}}
	FinalizeOpsHTTP(ctx, entry, 200, 0, false, true)
	require.Equal(t, 429, *entry.UpstreamStatusCode)
}
