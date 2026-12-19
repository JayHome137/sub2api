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

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type interruptTailReader struct {
	data []byte
	pos  int
	err  error
}

func (r *interruptTailReader) Read(p []byte) (int, error) {
	if r.pos < len(r.data) {
		n := copy(p, r.data[r.pos:])
		r.pos += n
		return n, nil
	}
	return 0, r.err
}

func (r *interruptTailReader) Close() error { return nil }

func TestForwardAsAnthropic_InterruptedAfterContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const partial = `data: {"type":"response.created","response":{"id":"resp_int","object":"response","model":"gpt-5.4","status":"in_progress"}}` + "\n\n" +
		`data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	body := []byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)

	for _, tc := range []struct {
		name, tail string
		readErr    error
		keepalive  int
	}{
		{"eof", "", io.EOF, 0},
		{"done_without_terminal", "data: [DONE]\n\n", io.EOF, 0},
		{"read_error", "", io.ErrUnexpectedEOF, 0},
		{"read_error_with_keepalive", "", io.ErrUnexpectedEOF, 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
			cfg := rawChatCompletionsTestConfig()
			cfg.Gateway.StreamKeepaliveInterval = tc.keepalive
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       &interruptTailReader{data: []byte(partial + tc.tail), err: tc.readErr},
			}}
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			_, err := svc.ForwardAsAnthropic(context.Background(), c, rawChatCompletionsTestAccount(), body, "", "")
			if tc.readErr == io.EOF {
				require.ErrorContains(t, err, "missing terminal event")
			} else {
				require.ErrorIs(t, err, tc.readErr)
			}
			var failoverErr *UpstreamFailoverError
			require.False(t, errors.As(err, &failoverErr))
			before, last, ok := strings.Cut(rec.Body.String(), "\n\nevent: error\ndata: ")
			require.True(t, ok, "body=%q", rec.Body.String())
			require.Contains(t, before, `"text":"partial"`)
			require.NotContains(t, before, "event: message_stop")
			require.True(t, strings.HasSuffix(last, "\n\n"))
			require.JSONEq(t, `{"type":"error","error":{"type":"api_error","message":"Upstream stream interrupted"}}`, last)
		})
	}
}
