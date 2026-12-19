//go:build unit

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func candySSEBody(answer string, reasoningTokens int) string {
	delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": answer})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage": map[string]any{
				"input_tokens":          300,
				"output_tokens":         reasoningTokens + 50,
				"output_tokens_details": map[string]any{"reasoning_tokens": reasoningTokens},
			},
		},
	})
	return "data: " + string(delta) + "\n\n" + "data: " + string(completed) + "\n\n"
}

func candySSEResponse(answer string, reasoningTokens int) *http.Response {
	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(candySSEBody(answer, reasoningTokens)))
	return resp
}

type candySSEEvent struct {
	Type  string          `json:"type"`
	Error string          `json:"error"`
	Data  json.RawMessage `json:"data"`
}

func parseCandySSEEvents(t *testing.T, body string) []candySSEEvent {
	t.Helper()
	var events []candySSEEvent
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event candySSEEvent
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event))
		events = append(events, event)
	}
	return events
}

func newCandyOAuthAccount() *Account {
	return &Account{
		ID:          77,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "test-token"},
	}
}

func TestCandyEvalAnswerIsCorrect(t *testing.T) {
	for text, want := range map[string]bool{
		"答案是 21":         true,
		"**21**":         true,
		"至少21个。":         true,
		"21":             true,
		"答案是 28":         false,
		"需要 121 个":       false,
		"需要 210 个":       false,
		"2.1":            false,
		"共 ٢21 个（阿拉伯数字）": false,
	} {
		require.Equal(t, want, candyEvalAnswerIsCorrect(text), text)
	}
}

func TestNormalizeCandyEvalOptions(t *testing.T) {
	effort, runs, failure := normalizeCandyEvalOptions(AccountTestOptions{})
	require.Empty(t, failure)
	require.Equal(t, "medium", effort)
	require.Equal(t, 1, runs)

	effort, runs, failure = normalizeCandyEvalOptions(AccountTestOptions{ReasoningEffort: "XHigh", Runs: 5})
	require.Empty(t, failure)
	require.Equal(t, "xhigh", effort)
	require.Equal(t, 5, runs)

	_, _, failure = normalizeCandyEvalOptions(AccountTestOptions{ReasoningEffort: "none"})
	require.NotEmpty(t, failure)
	_, _, failure = normalizeCandyEvalOptions(AccountTestOptions{ReasoningEffort: "ultra"})
	require.NotEmpty(t, failure)
	_, _, failure = normalizeCandyEvalOptions(AccountTestOptions{Runs: maxCandyEvalRuns + 1})
	require.NotEmpty(t, failure)
}

func TestAccountTestService_OpenAICandyEvalRunsAndSummarizes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstream := &queuedHTTPUpstream{responses: []*http.Response{
		candySSEResponse("最少取出 **21** 个。", 1200),
		candySSEResponse("答案是 28 个。", 300),
	}}
	svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: upstream}

	account := newCandyOAuthAccount()
	svc.accountRepo = &openAIAccountTestRepo{mockAccountRepoForGemini: mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}}
	err := svc.TestAccountConnection(ctx, account.ID, "gpt-5.4", "ignored", "candy", AccountTestOptions{ReasoningEffort: "high", Runs: 2})
	require.NoError(t, err)
	require.Len(t, upstream.requests, 2)

	body, err := io.ReadAll(upstream.requests[0].Body)
	require.NoError(t, err)
	require.Equal(t, "high", gjson.GetBytes(body, "reasoning.effort").String())
	require.True(t, gjson.GetBytes(body, "stream").Bool())
	require.False(t, gjson.GetBytes(body, "store").Bool())
	require.Contains(t, gjson.GetBytes(body, "input.0.content.0.text").String(), "五角星形")

	events := parseCandySSEEvents(t, recorder.Body.String())
	var results []CandyEvalRunResult
	var summary *CandyEvalSummary
	var completed bool
	for _, event := range events {
		switch event.Type {
		case "candy_result":
			var result CandyEvalRunResult
			require.NoError(t, json.Unmarshal(event.Data, &result))
			results = append(results, result)
		case "candy_summary":
			summary = &CandyEvalSummary{}
			require.NoError(t, json.Unmarshal(event.Data, summary))
		case "test_complete":
			completed = true
		case "error":
			t.Fatalf("unexpected error event: %s", event.Error)
		}
	}
	require.Len(t, results, 2)
	require.True(t, results[0].Correct)
	require.Equal(t, int64(1200), *results[0].ReasoningTokens)
	require.Equal(t, int64(1250), results[0].OutputTokens)
	require.Equal(t, int64(300), results[0].InputTokens)
	require.False(t, results[1].Correct)
	require.NotNil(t, summary)
	require.Equal(t, 2, summary.Runs)
	require.Equal(t, 1, summary.Correct)
	require.Equal(t, 50.0, summary.Accuracy)
	require.Equal(t, 750.0, *summary.AvgReasoningTokens)
	require.True(t, completed)
}

func TestAccountTestService_OpenAICandyEvalUsesFinalOutputWhenNoDeltas(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	completed := `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"答案：21"}]}],"usage":{"input_tokens":10,"output_tokens":20,"output_tokens_details":{"reasoning_tokens":15}}}}` + "\n\n"
	resp := newJSONResponse(http.StatusOK, "")
	resp.Body = io.NopCloser(strings.NewReader(completed))
	svc := &AccountTestService{httpUpstream: &queuedHTTPUpstream{responses: []*http.Response{resp}}}

	require.NoError(t, svc.testOpenAICandyEval(ctx, newCandyOAuthAccount(), "gpt-5.4", AccountTestOptions{}))
	events := parseCandySSEEvents(t, recorder.Body.String())
	var result CandyEvalRunResult
	for _, event := range events {
		if event.Type == "candy_result" {
			require.NoError(t, json.Unmarshal(event.Data, &result))
		}
	}
	require.True(t, result.Correct)
	require.Equal(t, "答案：21", result.Answer)
	require.Equal(t, int64(15), *result.ReasoningTokens)
}

func TestAccountTestService_OpenAICandyEvalStopsOnUpstreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstream := &queuedHTTPUpstream{responses: []*http.Response{
		newJSONResponse(http.StatusBadRequest, `{"error":{"message":"bad effort"}}`),
	}}
	svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: upstream}

	err := svc.testOpenAICandyEval(ctx, newCandyOAuthAccount(), "gpt-5.4", AccountTestOptions{Runs: 3})
	require.Error(t, err)
	require.Len(t, upstream.requests, 1)
	require.Contains(t, recorder.Body.String(), "Run 1: API returned 400")
	require.NotContains(t, recorder.Body.String(), "test_complete")
}

func TestAccountTestService_OpenAICandyEvalRejectsChatCompletionsOnlyUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, recorder := newTestContext()

	upstream := &queuedHTTPUpstream{}
	svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{
		ID:          78,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://api.openai.com"},
		Extra:       map[string]any{"openai_responses_supported": false},
	}

	err := svc.testOpenAICandyEval(ctx, account, "gpt-5.4", AccountTestOptions{})
	require.Error(t, err)
	require.Empty(t, upstream.requests)
	require.Contains(t, recorder.Body.String(), "Responses API")
}

func TestCandyEvalIncompleteAndMissingUsage(t *testing.T) {
	for _, event := range []string{"response.incomplete", "response.completed"} {
		ctx, recorder := newTestContext()
		stream := `data: {"type":"response.output_text.delta","delta":"21"}` + "\n\n" +
			`data: {"type":"` + event + `","response":{}}` + "\n\n"
		svc := &AccountTestService{httpUpstream: &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(200, stream)}}}
		err := svc.testOpenAICandyEval(ctx, newCandyOAuthAccount(), "gpt-5.4", AccountTestOptions{})
		if event == "response.incomplete" {
			require.Error(t, err)
			require.NotContains(t, recorder.Body.String(), "candy_result")
		} else {
			require.NoError(t, err)
			require.Contains(t, recorder.Body.String(), `"reasoning_tokens":null`)
			require.Contains(t, recorder.Body.String(), `"avg_reasoning_tokens":null`)
		}
	}
}
