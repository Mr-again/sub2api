package service

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const wsFailureRecordedKey = "ops.ws.failure_recorded"

// wsAttempt is scoped to one upstream response.create, not to a pooled socket.
// A rejected handshake also consumes one attempt. A successful upgrade does not.
type wsAttempt struct {
	once   sync.Once
	metric EgressMetric
	store  EgressStore
	at     time.Time
}

func (s *OpenAIGatewayService) beginWSAttempt(c *gin.Context, a *Account, model string) *wsAttempt {
	w := &wsAttempt{at: time.Now()}
	if c == nil || c.Request == nil || a == nil {
		return w
	}
	ctx := c.Request.Context()
	w.metric, w.store = EgressAttempt(ctx, a.ID)
	if w.store == nil {
		return w
	}
	m := &w.metric
	m.WebSocket = true
	m.Minute = w.at.UTC().Truncate(time.Minute)
	m.Attempts = 1
	if model != "" {
		m.Model = model
	}
	var observed int64
	route := ""
	if a.ProxyID != nil && a.Proxy != nil {
		route = a.Proxy.URL()
	}
	// The default WS client can use environment proxies. Never attribute
	// those requests to a direct exit without evidence.
	if route != "" || (os.Getenv("HTTP_PROXY") == "" && os.Getenv("HTTPS_PROXY") == "" && os.Getenv("http_proxy") == "" && os.Getenv("https_proxy") == "") {
		if probe, ok := s.httpUpstream.(interface {
			EgressSnapshot(string, time.Time) (string, int64)
		}); ok {
			m.IP, observed = probe.EgressSnapshot(route, w.at)
		}
	}
	if m.ProxyID == 0 {
		m.ProxyID = -1
		m.ProxyName = opsProxyNameUnknown
	}
	NoteEgress(ctx, m.IP, observed)
	return w
}

func (w *wsAttempt) record(status int, quota bool) {
	if w.store == nil {
		return
	}
	m := w.metric
	switch {
	case status == 429 && !quota:
		m.Limited = 1
		m.Last429 = &w.at
	case status == 529:
		m.Overloaded = 1
	case status >= 400:
		m.Other = 1
	}
	w.store.RecordEgress(m)
}

func (w *wsAttempt) finish() {
	if w != nil {
		w.once.Do(func() { w.record(0, false) })
	}
}

func (w *wsAttempt) observe(c *gin.Context, a *Account, event string, payload []byte, pass bool) {
	if w == nil || (event != "error" && event != "response.failed") {
		return
	}
	w.once.Do(func() {
		code, typ, msg, status := wsFailureFields(event, payload)
		detail := strings.TrimSpace(code + " " + typ)
		w.record(status, isDegradationQuotaError(detail+" "+msg))
		// Never promote a client validation or policy error to provider failure.
		if status != 429 && status != 401 && status < 500 {
			return
		}
		id, name := opsUpstreamWSProxyAttribution(a)
		setOpsUpstreamError(c, status, msg, detail)
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			Stage: "ws_protocol", Kind: "ws_error", Platform: a.Platform, AccountID: a.ID, AccountName: a.Name,
			ProxyID: id, ProxyName: name, Passthrough: pass, UpstreamStatusCode: status, InferredStatus: status,
			Message: msg, Detail: detail,
		})
	})
}

func wsFailureFields(event string, payload []byte) (code, typ, msg string, status int) {
	failure := gjson.GetBytes(payload, "error")
	if event == "response.failed" {
		nested := gjson.GetBytes(payload, "response.error")
		if nested.IsObject() && len(nested.Map()) > 0 {
			failure = nested
		}
	}
	code = strings.TrimSpace(failure.Get("code").String())
	typ = strings.TrimSpace(failure.Get("type").String())
	msg = strings.TrimSpace(failure.Get("message").String())
	for _, value := range []gjson.Result{failure.Get("status_code"), failure.Get("status"), gjson.GetBytes(payload, "status_code"), gjson.GetBytes(payload, "status"), gjson.GetBytes(payload, "response.status_code")} {
		if n := value.Int(); n >= 400 && n <= 599 {
			return code, typ, msg, int(n)
		}
	}
	status = openAIWSErrorHTTPStatusFromRaw(code, typ)
	if status == 502 {
		semantic := openAIStreamFailureStatus(payload, msg)
		switch {
		case isOpenAIWSRateLimitError(code, typ, msg):
			status = 429
		case semantic == 529 || typ == "overloaded_error" || code == "overloaded_error":
			status = 529
		case openAIWSPayloadTransientStatus(payload) == 503 || semantic == 503:
			status = 503
		}
	}
	return
}
