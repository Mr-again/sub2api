package service

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// The candy test follows github.com/haowang02/codex-candy-eval: ask the same
// combinatorics question several times at a fixed reasoning effort and record
// accuracy and reasoning tokens.
const (
	defaultCandyEvalReasoningEffort = "medium"
	maxCandyEvalRuns                = 10
	candyEvalMaxAnswerRunes         = 4000
	candyEvalMaxErrorBodyBytes      = 1 << 20
)

// candyEvalHeartbeatInterval keeps the admin SSE connection alive while the
// model reasons silently; reverse proxies may close idle streams otherwise.
const candyEvalHeartbeatInterval = 15 * time.Second

// candyEvalPrompt is the question from codex-candy-eval. The correct answer is
// 21: take 9 round candies (8 watermelon + 1 apple or peach) and 12 star
// candies (at most 4 + 7 avoid peach, or 4 + 6 avoid apple), so at least one valid pair is guaranteed.
const candyEvalPrompt = `不使用任何外部工具回答以下问题：

在一个黑色的袋子里放有三种口味的糖果，每种糖果有两种不同的形状（圆形和五角星形，不同的形状靠手感可以分辨）。现已知不同口味的糖和不同形状的数量统计如下表。参赛者需要在活动前决定摸出的糖果数目，那么，最少取出多少个糖果才能保证手中同时拥有不同形状的苹果味和桃子味的糖？（同时手中有圆形苹果味匹配五角星桃子味糖果，或者有圆形桃子味匹配五角星苹果味糖果都满足要求）

        苹果味  桃子味  西瓜味
圆形       7      9      8
五角星形   7      6      4
`

// CandyEvalRunResult is sent as the data of a "candy_result" SSE event.
type CandyEvalRunResult struct {
	Run             int     `json:"run"`
	Correct         bool    `json:"correct"`
	Answer          string  `json:"answer"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	ReasoningTokens *int64  `json:"reasoning_tokens"`
	DurationMs      int64   `json:"duration_ms"`
	TokensPerSecond float64 `json:"tokens_per_second"`
}

// CandyEvalStart is sent as the data of the "candy_start" SSE event.
type CandyEvalStart struct {
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
	Runs            int    `json:"runs"`
}

// CandyEvalSummary is sent as the data of the "candy_summary" SSE event.
type CandyEvalSummary struct {
	Runs               int      `json:"runs"`
	Correct            int      `json:"correct"`
	Accuracy           float64  `json:"accuracy"`
	AvgReasoningTokens *float64 `json:"avg_reasoning_tokens"`
	AvgDurationMs      int64    `json:"avg_duration_ms"`
}

// normalizeCandyEvalOptions validates the effort and run count chosen in the
// admin UI. An empty effort or a run count below 1 uses the defaults.
func normalizeCandyEvalOptions(opts AccountTestOptions) (effort string, runs int, failure string) {
	raw := strings.TrimSpace(opts.ReasoningEffort)
	effort = defaultCandyEvalReasoningEffort
	if raw != "" {
		effort = NormalizeMaxReasoningEffort(raw)
		switch effort {
		case "low", "medium", "high", "xhigh", "max":
		default:
			return "", 0, fmt.Sprintf("Unsupported reasoning effort for candy test: %q (use low, medium, high, xhigh or max)", raw)
		}
	}
	runs = opts.Runs
	if runs < 1 {
		runs = 1
	}
	if runs > maxCandyEvalRuns {
		return "", 0, fmt.Sprintf("Candy test runs must be between 1 and %d", maxCandyEvalRuns)
	}
	return effort, runs, ""
}

func createOpenAICandyEvalPayload(model, effort string, isOAuth, officialAPIKey bool) map[string]any {
	payload := createOpenAITestPayload(model, isOAuth)
	payload["input"] = []map[string]any{
		{
			"role": "user",
			"content": []map[string]any{
				{"type": "input_text", "text": candyEvalPrompt},
			},
		},
	}
	payload["reasoning"] = map[string]any{"effort": effort}
	if officialAPIKey {
		delete(payload, "instructions")
	}
	return payload
}

// candyEvalAnswerIsCorrect matches codex-candy-eval: the answer counts as
// correct when it contains "21" with no digit directly before or after it.
func candyEvalAnswerIsCorrect(text string) bool {
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '2' || text[i+1] != '1' {
			continue
		}
		if before, _ := utf8.DecodeLastRuneInString(text[:i]); i > 0 && unicode.IsDigit(before) {
			continue
		}
		if after, _ := utf8.DecodeRuneInString(text[i+2:]); i+2 < len(text) && unicode.IsDigit(after) {
			continue
		}
		return true
	}
	return false
}

func truncateCandyEvalAnswer(text string) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= candyEvalMaxAnswerRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:candyEvalMaxAnswerRunes]) + "…"
}

// testOpenAICandyEval runs the candy question runs times in sequence on one
// OpenAI Responses account and streams one result per run.
func (s *AccountTestService) testOpenAICandyEval(c *gin.Context, account *Account, modelID string, opts AccountTestOptions) error {
	ctx := c.Request.Context()
	effort, runs, failure := normalizeCandyEvalOptions(opts)
	if failure != "" {
		return s.sendErrorAndEnd(c, failure)
	}

	testModelID := strings.TrimSpace(modelID)
	if testModelID == "" {
		testModelID = openai.DefaultTestModel
	}
	testModelID = account.GetMappedModel(testModelID)
	if isOpenAIImageModel(testModelID) {
		return s.sendErrorAndEnd(c, "Candy test needs a text model, not an image model")
	}

	target, failure := s.resolveOpenAIResponsesTestTarget(ctx, account)
	if failure != "" {
		return s.sendErrorAndEnd(c, failure)
	}
	if target.chatCompletionsBaseURL != "" {
		return s.sendErrorAndEnd(c, "Candy test requires an upstream with Responses API support")
	}

	upstreamModelID := testModelID
	if target.isOAuth {
		upstreamModelID = normalizeOpenAIModelForUpstream(target.credentialAccount, testModelID)
	}
	// Send the effort that real forwarding would send for this model, so that
	// legacy models receive xhigh instead of max.
	effort = normalizeOpenAIReasoningEffortForModel(effort, upstreamModelID)

	writeAccountTestSSEHeaders(c)
	s.sendEvent(c, TestEvent{Type: "test_start", Model: testModelID})
	s.sendEvent(c, TestEvent{Type: "candy_start", Data: CandyEvalStart{
		Model:           upstreamModelID,
		ReasoningEffort: effort,
		Runs:            runs,
	}})

	results := make([]CandyEvalRunResult, 0, runs)
	payloadBytes, _ := json.Marshal(createOpenAICandyEvalPayload(upstreamModelID, effort, target.isOAuth, target.officialAPIKey))
	for run := 1; run <= runs; run++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result, failure, retryAgentTask := s.runOpenAICandyEvalOnce(c, account, target, payloadBytes, run)
		if retryAgentTask {
			// The Agent Identity task expired: register a replacement once and
			// retry the same run with refreshed credentials.
			expectedTaskID := target.credentialAccount.GetCredential("task_id")
			if err := ensureAgentIdentityTaskForAccount(ctx, s.accountRepo, s.agentIdentityWS, &s.agentIdentityTaskMu, target.credentialAccount, expectedTaskID); err != nil {
				return s.sendErrorAndEnd(c, fmt.Sprintf("Agent Identity task recovery failed: %s", err.Error()))
			}
			ctx = markAgentIdentityTaskRecoveryTried(ctx)
			c.Request = c.Request.WithContext(ctx)
			if target, failure = s.resolveOpenAIResponsesTestTarget(ctx, account); failure != "" {
				return s.sendErrorAndEnd(c, failure)
			}
			run--
			continue
		}
		if failure != "" {
			return s.sendErrorAndEnd(c, fmt.Sprintf("Run %d: %s", run, failure))
		}
		results = append(results, result)
		s.sendEvent(c, TestEvent{Type: "candy_result", Data: result})
	}

	s.sendEvent(c, TestEvent{Type: "candy_summary", Data: summarizeCandyEval(results)})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

func summarizeCandyEval(results []CandyEvalRunResult) CandyEvalSummary {
	summary := CandyEvalSummary{Runs: len(results)}
	if len(results) == 0 {
		return summary
	}
	var reasoning, duration int64
	known := 0
	for _, result := range results {
		if result.Correct {
			summary.Correct++
		}
		if result.ReasoningTokens != nil {
			reasoning += *result.ReasoningTokens
			known++
		}
		duration += result.DurationMs
	}
	n := float64(len(results))
	summary.Accuracy = math.Round(float64(summary.Correct)/n*1000) / 10
	if known > 0 {
		avg := math.Round(float64(reasoning)/float64(known)*10) / 10
		summary.AvgReasoningTokens = &avg
	}
	summary.AvgDurationMs = duration / int64(len(results))
	return summary
}

// runOpenAICandyEvalOnce sends one candy question. retryAgentTask reports an
// expired Agent Identity task that the caller may recover from once.
func (s *AccountTestService) runOpenAICandyEvalOnce(
	c *gin.Context,
	account *Account,
	target openAIResponsesTestTarget,
	payloadBytes []byte,
	run int,
) (result CandyEvalRunResult, failure string, retryAgentTask bool) {
	ctx := c.Request.Context()
	startedAt := time.Now()
	resp, failure := s.sendOpenAIResponsesTestRequest(c, account, target, payloadBytes)
	if failure != "" {
		return result, failure, false
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, candyEvalMaxErrorBodyBytes))
		body = redactAgentIdentitySensitiveBodyForAccount(ctx, s.accountRepo, target.credentialAccount, body)
		if !agentIdentityTaskRecoveryWasTried(ctx) && target.credentialAccount.IsOpenAIAgentIdentity() && isAgentIdentityTaskInvalidHTTPResponse(resp.StatusCode, body) {
			return result, "", true
		}
		// Background checks own their retry policy. Only explicit quota resets
		// should affect scheduling outside the monitor.
		background := c.GetBool(accountTestBackgroundKey)
		if resp.StatusCode == http.StatusTooManyRequests && (!background || isDegradationQuotaError(string(body))) {
			s.reconcileOpenAI429State(ctx, account, resp.Header, body)
		}
		if !background && resp.StatusCode == http.StatusUnauthorized && s.accountRepo != nil {
			_ = s.accountRepo.SetError(ctx, account.ID, fmt.Sprintf("Authentication failed (401): %s", string(body)))
		}
		return result, fmt.Sprintf("API returned %d: %s", resp.StatusCode, string(body)), false
	}

	outcome, failure := s.readCandyEvalStream(c, resp.Body)
	if failure != "" {
		return result, failure, false
	}
	if outcome.incomplete || strings.TrimSpace(outcome.answer) == "" {
		return result, "Incomplete or empty answer, cannot grade", false
	}
	duration := time.Since(startedAt)
	result = CandyEvalRunResult{
		Run:             run,
		Correct:         candyEvalAnswerIsCorrect(outcome.answer),
		Answer:          truncateCandyEvalAnswer(outcome.answer),
		InputTokens:     outcome.inputTokens,
		OutputTokens:    outcome.outputTokens,
		ReasoningTokens: outcome.reasoningTokens,
		DurationMs:      duration.Milliseconds(),
	}
	if seconds := duration.Seconds(); seconds > 0 && outcome.outputTokens > 0 {
		result.TokensPerSecond = math.Round(float64(outcome.outputTokens)/seconds*10) / 10
	}
	return result, "", false
}

type candyEvalStreamOutcome struct {
	answer          string
	inputTokens     int64
	outputTokens    int64
	reasoningTokens *int64
	incomplete      bool
}

// readCandyEvalStream collects the answer text and usage from a Responses SSE
// stream. A reader goroutine feeds lines so this goroutine, the only writer to
// the admin response, can send keepalive comments while the model reasons.
func (s *AccountTestService) readCandyEvalStream(c *gin.Context, body io.Reader) (candyEvalStreamOutcome, string) {
	lines := make(chan string)
	readErr := make(chan error, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		reader := bufio.NewReader(body)
		for {
			line, err := reader.ReadString('\n')
			if line != "" {
				select {
				case lines <- line:
				case <-done:
					return
				}
			}
			if err != nil {
				readErr <- err
				return
			}
		}
	}()

	heartbeat := time.NewTicker(candyEvalHeartbeatInterval)
	defer heartbeat.Stop()

	var answer strings.Builder
	for {
		select {
		case <-c.Request.Context().Done():
			return candyEvalStreamOutcome{}, c.Request.Context().Err().Error()
		case <-heartbeat.C:
			if _, err := io.WriteString(c.Writer, ": keepalive\n\n"); err == nil {
				c.Writer.Flush()
			}
		case err := <-readErr:
			if err == io.EOF {
				return candyEvalStreamOutcome{}, "Stream ended before response.completed"
			}
			return candyEvalStreamOutcome{}, fmt.Sprintf("Stream read error: %s", err.Error())
		case line := <-lines:
			line = strings.TrimSpace(line)
			if line == "" || !sseDataPrefix.MatchString(line) {
				continue
			}
			data := sseDataPrefix.ReplaceAllString(line, "")
			if data == "[DONE]" {
				return candyEvalStreamOutcome{}, "Stream ended before response.completed"
			}
			if !gjson.Valid(data) {
				continue
			}
			event := gjson.Parse(data)
			switch event.Get("type").String() {
			case "response.output_text.delta":
				answer.WriteString(event.Get("delta").String())
			case "response.completed", "response.done", "response.incomplete":
				return candyEvalOutcomeFromResponse(event.Get("response"), answer.String(), event.Get("type").String() == "response.incomplete"), ""
			case "response.failed":
				if msg := event.Get("response.error.message").String(); msg != "" {
					return candyEvalStreamOutcome{}, msg
				}
				return candyEvalStreamOutcome{}, "OpenAI response failed"
			case "error":
				if msg := event.Get("error.message").String(); msg != "" {
					return candyEvalStreamOutcome{}, msg
				}
				return candyEvalStreamOutcome{}, "Unknown error"
			}
		}
	}
}

func candyEvalOutcomeFromResponse(response gjson.Result, streamedAnswer string, incomplete bool) candyEvalStreamOutcome {
	outcome := candyEvalStreamOutcome{
		answer:       streamedAnswer,
		inputTokens:  response.Get("usage.input_tokens").Int(),
		outputTokens: response.Get("usage.output_tokens").Int(),

		incomplete: incomplete || response.Get("status").String() == "incomplete",
	}
	if tokens := response.Get("usage.output_tokens_details.reasoning_tokens"); tokens.Type == gjson.Number {
		count := tokens.Int()
		outcome.reasoningTokens = &count
	}
	if strings.TrimSpace(outcome.answer) != "" {
		return outcome
	}
	// Some upstreams send the text only in the final response object.
	var answer strings.Builder
	for _, item := range response.Get("output").Array() {
		if item.Get("type").String() != "message" {
			continue
		}
		for _, part := range item.Get("content").Array() {
			if part.Get("type").String() == "output_text" {
				answer.WriteString(part.Get("text").String())
			}
		}
	}
	outcome.answer = answer.String()
	return outcome
}
