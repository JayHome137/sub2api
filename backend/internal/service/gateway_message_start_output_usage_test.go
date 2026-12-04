//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func messageStartUsageParsers() map[string]func(string, *ClaudeUsage) {
	svc := newMinimalGatewayService()
	return map[string]func(string, *ClaudeUsage){
		"standard":    svc.parseSSEUsage,
		"passthrough": parseSSEUsagePassthrough,
	}
}

func TestMessageStartOutputTokens_RetainedWithoutMessageDelta(t *testing.T) {
	for name, parse := range messageStartUsageParsers() {
		t.Run(name, func(t *testing.T) {
			usage := &ClaudeUsage{}
			parse(`{"type":"message_start","message":{"usage":{"input_tokens":2,"output_tokens":8,"cache_read_input_tokens":1000}}}`, usage)

			require.Equal(t, 8, usage.OutputTokens)
			require.Equal(t, 2, usage.InputTokens)
			require.Equal(t, 1000, usage.CacheReadInputTokens)
		})
	}
}

func TestMessageStartOutputTokens_CumulativeDeltaOverridesStart(t *testing.T) {
	for name, parse := range messageStartUsageParsers() {
		t.Run(name, func(t *testing.T) {
			usage := &ClaudeUsage{}
			parse(`{"type":"message_start","message":{"usage":{"input_tokens":2,"output_tokens":8}}}`, usage)
			parse(`{"type":"message_delta","usage":{"output_tokens":20}}`, usage)

			require.Equal(t, 20, usage.OutputTokens)
			require.Equal(t, 2, usage.InputTokens)
		})
	}
}

func TestMessageStartOutputTokens_NonPositiveOrMissingIgnored(t *testing.T) {
	cases := map[string]string{
		"missing":  `{"type":"message_start","message":{"usage":{"input_tokens":2}}}`,
		"zero":     `{"type":"message_start","message":{"usage":{"input_tokens":2,"output_tokens":0}}}`,
		"negative": `{"type":"message_start","message":{"usage":{"input_tokens":2,"output_tokens":-3}}}`,
	}
	for name, parse := range messageStartUsageParsers() {
		for caseName, data := range cases {
			t.Run(name+"/"+caseName, func(t *testing.T) {
				usage := &ClaudeUsage{}
				parse(data, usage)

				require.Equal(t, 0, usage.OutputTokens)
				require.Equal(t, 2, usage.InputTokens)
			})
		}
	}
}

func TestHandleStreamingResponse_ReadErrorAfterMessageStartKeepsObservedOutputTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newMinimalGatewayService()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: &streamReadCloser{
			payload: []byte("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":2,\"output_tokens\":8,\"cache_read_input_tokens\":1000}}}\n\n"),
			err:     io.ErrUnexpectedEOF,
		},
	}

	result, err := svc.handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, time.Now(), "model", "model", false)

	require.Error(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.usage)
	require.Equal(t, 8, result.usage.OutputTokens)
	require.Equal(t, 2, result.usage.InputTokens)
	require.Equal(t, 1000, result.usage.CacheReadInputTokens)
}
