package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type wsMetricRecorder struct {
	EgressStore
	metrics []EgressMetric
}

func (m *wsMetricRecorder) RecordEgress(metric EgressMetric) { m.metrics = append(m.metrics, metric) }

func (m *wsMetricRecorder) bind(c *gin.Context, a *Account) {
	ctx := context.WithValue(c.Request.Context(), egressContextKey{}, &egressContext{store: m})
	c.Request = c.Request.WithContext(ctx)
	SelectEgress(ctx, a, 12, "original")
}

func TestWSMonitorTurnsRetriesAndEvidence(t *testing.T) {
	monitor := &DegradationMonitor{events: make(chan degradationSignal, 16)}
	cfg := DefaultDegradationConfig()
	cfg.Enabled = true
	monitor.snapshot.Store(&degradationSnapshot{Config: cfg})
	old := activeMonitor.Swap(monitor)
	defer activeMonitor.Store(old)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/v1/responses", nil)
	SetOpenAIClientTransport(c, OpenAIClientTransportWS)
	a := &Account{ID: 1, Platform: PlatformOpenAI}
	s := &OpenAIGatewayService{}
	m := &wsMetricRecorder{}
	m.bind(c, a)
	limited := []byte(`{"type":"error","error":{"code":"rate_limit_exceeded","message":"Rate limit exceeded"}}`)
	for turn := 1; turn <= 5; turn++ {
		BeginOpsStreamTurn(c, turn)
		for retry := 0; retry < 2; retry++ {
			w := s.beginWSAttempt(c, a, "mapped")
			w.observe(c, a, "error", limited, false)
			w.observe(c, a, "response.failed", limited, false)
			w.finish()
		}
		require.Len(t, monitor.events, turn)
		require.Len(t, m.metrics, turn*2)
		markOpenAIWSClientVisibleFailure(c, "error", limited)
		failure, ok := GetOpsStreamError(c)
		require.True(t, ok)
		require.Len(t, failure.UpstreamErrors, 2)
		entry := &OpsInsertErrorLogInput{ErrorOwner: "provider", UpstreamErrors: failure.UpstreamErrors}
		FinalizeOpsHTTP(c.Request.Context(), entry, 101, failure.IntendedStatus, true, false)
		require.Nil(t, entry.UpstreamStatusCode)
		require.Equal(t, 429, entry.InferredStatusCode)
		require.Equal(t, "ws_protocol", entry.FailureStage)
	}
	for _, metric := range m.metrics {
		require.True(t, metric.WebSocket)
		require.EqualValues(t, 1, metric.Attempts)
		require.EqualValues(t, 1, metric.Limited)
		require.Equal(t, "mapped", metric.Model)
		require.EqualValues(t, 12, metric.GroupID)
	}
	BeginOpsStreamTurn(c, 6)
	s.beginWSAttempt(c, a, "").observe(c, a, "response.failed", []byte(`{"response":{"error":{"code":"usage_limit_reached"}}}`), true)
	require.Len(t, monitor.events, 5)
	require.Zero(t, m.metrics[10].Limited)
	for _, tc := range []struct {
		body string
		code int
	}{
		{`{"response":{"error":{"status_code":529}}}`, 529},
		{`{"response":{"error":{"code":"server_is_overloaded"}}}`, 503},
		{`{"status":429,"error":{}}`, 429},
	} {
		BeginOpsStreamTurn(c, 7)
		s.beginWSAttempt(c, a, "").observe(c, a, "response.failed", []byte(tc.body), true)
		require.Equal(t, tc.code, c.GetInt(OpsUpstreamStatusCodeKey))
	}
	require.Len(t, monitor.events, 8)
	require.EqualValues(t, 1, m.metrics[11].Overloaded)
	BeginOpsStreamTurn(c, 8)
	recordOpenAIWSDialOpsError(c, a, 429, errors.New("handshake rejected"), nil, nil, true)
	v, _ := c.Get(OpsUpstreamErrorsKey)
	entry := &OpsInsertErrorLogInput{ErrorOwner: "provider", UpstreamErrors: v.([]*OpsUpstreamErrorEvent)}
	FinalizeOpsHTTP(c.Request.Context(), entry, 101, 0, false, true)
	require.Equal(t, 429, *entry.UpstreamStatusCode)
	require.Equal(t, "ws_handshake", entry.FailureStage)
	require.Len(t, monitor.events, 9)
	var signals []degradationSignal
	for i := 0; i < 5; i++ {
		signals = append(signals, <-monitor.events)
	}
	now := time.Now().UnixMilli()
	stats := degradationStatsFor(cfg, nil, signals, now)[a.ID]
	state := degradationState{Checked: now - dmDay/2}
	state.plan(cfg, stats, now, false)
	require.Equal(t, "anomaly", state.Pending)
}
