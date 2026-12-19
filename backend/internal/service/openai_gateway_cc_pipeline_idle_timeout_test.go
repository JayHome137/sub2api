//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func requireReturnsWithin(t *testing.T, limit time.Duration, fn func()) time.Duration {
	t.Helper()
	start := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
		return time.Since(start)
	case <-time.After(limit):
		t.Fatalf("stream did not end within %s; stream_data_interval_timeout was not applied", limit)
		return 0
	}
}

func newHangingUpstreamBody(t *testing.T, frames string) io.ReadCloser {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	if frames != "" {
		go func() { _, _ = io.WriteString(pw, frames) }()
	}
	return pr
}

func ccIdleTimeoutTestConfig(intervalSeconds int) *config.Config {
	cfg := rawChatCompletionsTestConfig()
	cfg.Gateway.StreamDataIntervalTimeout = intervalSeconds
	return cfg
}

func TestScanCCStream_IdleTimeoutEndsHungStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	frames := `data: {"id":"chatcmpl_idle","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[{"index":0,"delta":{"content":"he"},"finish_reason":null}]}` + "\n\n" +
		`data: {"id":"chatcmpl_idle","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}` + "\n\n"
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: newHangingUpstreamBody(t, frames)}
	svc := &OpenAIGatewayService{cfg: ccIdleTimeoutTestConfig(1)}

	var st ccStreamScanState
	emitted := 0
	elapsed := requireReturnsWithin(t, 10*time.Second, func() {
		st = svc.scanCCStream(c, resp, rawChatCompletionsTestAccount(), "deepseek-v4-pro", "test cc stream", "rid_idle", time.Now(),
			func(*apicompat.ChatCompletionsChunk) { emitted++ })
	})

	require.GreaterOrEqual(t, elapsed, 900*time.Millisecond)
	require.ErrorIs(t, st.Err, errAnthropicNativeStreamIdle)
	require.False(t, st.SawDone)
	require.Equal(t, 2, emitted)
	require.Equal(t, 4, st.Usage.InputTokens)
	require.Equal(t, 1, st.Usage.OutputTokens)
	require.NotNil(t, st.FirstTokenMs)
}

func TestForwardAsRawChatCompletions_StreamIdleTimeoutBehavior(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"model":"deepseek-v4-pro","messages":[{"role":"user","content":"hello"}],"stream":true}`)

	t.Run("before_output_fails_over", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "x-request-id": []string{"rid_idle_pre"}},
			Body:       newHangingUpstreamBody(t, ""),
		}}
		svc := &OpenAIGatewayService{cfg: ccIdleTimeoutTestConfig(1), httpUpstream: upstream}
		var result *OpenAIForwardResult
		var err error
		elapsed := requireReturnsWithin(t, 10*time.Second, func() {
			result, err = svc.forwardAsRawChatCompletions(context.Background(), c, rawChatCompletionsTestAccount(), body, "")
		})
		require.GreaterOrEqual(t, elapsed, 900*time.Millisecond)
		require.Nil(t, result)
		var failoverErr *UpstreamFailoverError
		require.ErrorAs(t, err, &failoverErr)
		require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
		require.False(t, c.Writer.Written())
	})

	t.Run("after_output_returns_read_error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		frames := `data: {"id":"chatcmpl_idle","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[{"index":0,"delta":{"content":"half"},"finish_reason":null}]}` + "\n\n"
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "x-request-id": []string{"rid_idle_post"}},
			Body:       newHangingUpstreamBody(t, frames),
		}}
		svc := &OpenAIGatewayService{cfg: ccIdleTimeoutTestConfig(1), httpUpstream: upstream}
		var result *OpenAIForwardResult
		var err error
		requireReturnsWithin(t, 10*time.Second, func() {
			result, err = svc.forwardAsRawChatCompletions(context.Background(), c, rawChatCompletionsTestAccount(), body, "")
		})
		require.ErrorIs(t, err, errAnthropicNativeStreamIdle)
		var failoverErr *UpstreamFailoverError
		require.False(t, errors.As(err, &failoverErr))
		require.NotNil(t, result)
		require.Contains(t, rec.Body.String(), `"content":"half"`)
		require.NotContains(t, rec.Body.String(), "data: [DONE]")
	})

	t.Run("after_terminal_keeps_usage", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		frames := strings.Join([]string{
			`data: {"id":"chatcmpl_idle","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[{"index":0,"delta":{"content":"done"},"finish_reason":"stop"}]}`,
			"",
			`data: {"id":"chatcmpl_idle","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7}}`,
			"",
			"",
		}, "\n")
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "x-request-id": []string{"rid_idle_terminal"}},
			Body:       newHangingUpstreamBody(t, frames),
		}}
		svc := &OpenAIGatewayService{cfg: ccIdleTimeoutTestConfig(1), httpUpstream: upstream}
		var result *OpenAIForwardResult
		var err error
		requireReturnsWithin(t, 10*time.Second, func() {
			result, err = svc.forwardAsRawChatCompletions(context.Background(), c, rawChatCompletionsTestAccount(), body, "")
		})
		require.NoError(t, err)
		require.Equal(t, 4, result.Usage.InputTokens)
		require.Equal(t, 3, result.Usage.OutputTokens)
	})
}
