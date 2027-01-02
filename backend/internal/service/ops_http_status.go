package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
)

// BeginOpsHTTP clears an earlier retry before validation or client acquisition
// can fail. No response exists yet, even when the same account is reused.
func BeginOpsHTTP(req *http.Request, id int64) {
	if req == nil {
		return
	}
	if e := egressFrom(req.Context()); e != nil {
		e.Lock()
		defer e.Unlock()
		if id > 0 && e.route.AccountID == id {
			e.httpStatus = 0
			e.stage = "prepare"
			e.lastIP = ""
			e.observed = 0
		}
	}
}

// Observe the transport result before failover and protocol translation.
// A nil response is never replaced with the status sent to the caller.
func ObserveOpsHTTP(ctx context.Context, id int64, resp *http.Response, err error, proxy bool) {
	e := egressFrom(ctx)
	if e == nil {
		return
	}
	e.Lock()
	defer e.Unlock()
	if id <= 0 || id != e.route.AccountID {
		return
	}
	e.httpStatus = 0
	if resp != nil && resp.StatusCode >= 100 && resp.StatusCode <= 599 {
		e.httpStatus = resp.StatusCode
		e.stage = "http"
		return
	}
	e.stage = opsTransportStage(err, proxy)
}

func opsTransportStage(err error, proxy bool) string {
	if err == nil {
		return "network"
	}
	var dns *net.DNSError
	var netErr net.Error
	msg := strings.ToLower(err.Error())
	switch {
	case errors.As(err, &dns):
		return "dns"
	case strings.Contains(msg, "tls:"), strings.Contains(msg, "x509:"), strings.Contains(msg, "tls handshake"):
		return "tls"
	case strings.Contains(msg, "proxyconnect"), strings.Contains(msg, "socks"), strings.Contains(msg, "proxy authentication"):
		return "proxy"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case proxy && strings.Contains(msg, "dial tcp"):
		return "proxy"
	default:
		return "network"
	}
}

// Capture the failed attempt rather than a later successful retry. The gateway
// status is the wire status, distinct from the logical SLA failure.
func FinalizeOpsHTTP(ctx context.Context, entry *OpsInsertErrorLogInput, wire, intended int, streamFailure, recovered bool) {
	entry.GatewayHTTPStatus = wire
	entry.FailureStage = entry.ErrorPhase
	if entry.FailureStage == "" {
		entry.FailureStage = "internal"
	}
	status, stage := 0, ""
	if e := egressFrom(ctx); e != nil {
		e.Lock()
		status, stage = e.httpStatus, e.stage
		e.Unlock()
	}
	var last *OpsUpstreamErrorEvent
	for i := len(entry.UpstreamErrors) - 1; i >= 0; i-- {
		if entry.UpstreamErrors[i] != nil {
			last = entry.UpstreamErrors[i]
			break
		}
	}
	if recovered || entry.RequestType != nil && *entry.RequestType == int16(RequestTypeWSV2) {
		status, stage = 0, ""
		if last != nil {
			status, stage = last.ObservedHTTPStatus, last.HTTPStage
		}
	} else if stage == "" && !streamFailure && last != nil && last.HTTPStage != "" && (entry.AccountID == nil || *entry.AccountID == last.AccountID) {
		status, stage = last.ObservedHTTPStatus, last.HTTPStage
	}
	// Only explicit upstream WS evidence can supply a protocol status.
	if last != nil && !entry.IsBusinessLimited && entry.ErrorOwner == "provider" {
		switch last.Stage {
		case "ws_protocol":
			status, stage = 0, last.Stage
			intended = last.UpstreamStatusCode
			entry.InferredStatusCode = intended
		case "ws_handshake":
			status, stage = last.UpstreamStatusCode, last.Stage
		}
	}
	auth := entry.ErrorPhase == "account_auth" || last != nil && last.Stage == "account_auth" && !streamFailure
	if auth {
		status, stage = 0, "account_auth"
	} else if entry.IsBusinessLimited || entry.ErrorOwner != "provider" && !streamFailure && status == 0 {
		status, stage = 0, ""
	} else if streamFailure && (status == 0 || status < 400) && stage != "account_auth" && (stage == "" || stage == "http") {
		stage = "stream"
	}
	if stage != "" {
		entry.FailureStage = stage
	}
	if streamFailure && intended >= 400 && intended <= 599 && intended != status {
		entry.InferredStatusCode = intended
	} else if !auth && entry.UpstreamStatusCode != nil && *entry.UpstreamStatusCode >= 400 && *entry.UpstreamStatusCode <= 599 && *entry.UpstreamStatusCode != status {
		entry.InferredStatusCode = *entry.UpstreamStatusCode
	}
	entry.UpstreamStatusCode = nil
	if status >= 100 && status <= 599 {
		entry.UpstreamStatusCode = &status
	}
}
