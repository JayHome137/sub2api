package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type blockingNonStreamUpstream struct {
	server   *httptest.Server
	received chan struct{}
	release  chan struct{}
	canceled chan struct{}
}

func newBlockingNonStreamUpstream(t *testing.T) *blockingNonStreamUpstream {
	t.Helper()
	u := &blockingNonStreamUpstream{
		received: make(chan struct{}),
		release:  make(chan struct{}),
		canceled: make(chan struct{}),
	}
	var recvOnce, cancelOnce sync.Once
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		recvOnce.Do(func() { close(u.received) })
		select {
		case <-u.release:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("x-request-id", "rid-drain")
			_, _ = io.WriteString(w, `{"id":"msg_drain","type":"message","model":"claude-3-5-sonnet-latest","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":120,"output_tokens":34,"cache_read_input_tokens":5}}`)
		case <-r.Context().Done():
			cancelOnce.Do(func() { close(u.canceled) })
		}
	}))
	t.Cleanup(u.server.Close)
	return u
}

type directTestUpstream struct {
	target string
}

func (u *directTestUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.URL.Scheme = "http"
	out.URL.Host = u.target[len("http://"):]
	out.Host = ""
	out.RequestURI = ""
	return http.DefaultClient.Do(out)
}

func (u *directTestUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func startTestNonStreamPassthrough(t *testing.T, upstream *blockingNonStreamUpstream, ctx context.Context) <-chan struct {
	result *ForwardResult
	err    error
} {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
	svc := &GatewayService{
		cfg:              &config.Config{},
		httpUpstream:     &directTestUpstream{target: upstream.server.URL},
		rateLimitService: &RateLimitService{},
	}
	body := []byte(`{"model":"claude-3-5-sonnet-latest","stream":false,"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`)
	done := make(chan struct {
		result *ForwardResult
		err    error
	}, 1)
	go func() {
		result, err := svc.forwardAnthropicAPIKeyPassthrough(ctx, c, newAnthropicAPIKeyAccountForTest(), body, "claude-3-5-sonnet-latest", "claude-3-5-sonnet-latest", false, time.Now())
		done <- struct {
			result *ForwardResult
			err    error
		}{result: result, err: err}
	}()
	return done
}

func TestNonStreamDisconnectDrain_ClientCancelKeepsUpstreamAndReturnsUsage(t *testing.T) {
	upstream := newBlockingNonStreamUpstream(t)
	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()
	drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 5*time.Second)
	require.NotNil(t, drain)
	defer drain.Stop()

	done := startTestNonStreamPassthrough(t, upstream, drainCtx)
	<-upstream.received
	cancelClient()

	select {
	case <-upstream.canceled:
		t.Fatal("upstream request was cancelled after client disconnect")
	case <-time.After(250 * time.Millisecond):
	}
	_, ok := drain.DisconnectedAt()
	require.True(t, ok)

	close(upstream.release)
	out := <-done
	require.NoError(t, out.err)
	require.NotNil(t, out.result)
	require.Equal(t, 120, out.result.Usage.InputTokens)
	require.Equal(t, 34, out.result.Usage.OutputTokens)
	require.Equal(t, 5, out.result.Usage.CacheReadInputTokens)
	require.Equal(t, "rid-drain", out.result.RequestID)
}

func TestNonStreamDisconnectDrain_DisabledCancelsUpstreamWithClient(t *testing.T) {
	upstream := newBlockingNonStreamUpstream(t)
	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()

	done := startTestNonStreamPassthrough(t, upstream, clientCtx)
	<-upstream.received
	cancelClient()

	select {
	case <-upstream.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for upstream cancel")
	}
	out := <-done
	require.Error(t, out.err)
	require.Nil(t, out.result)
}

func TestNonStreamDisconnectDrain_TimeoutCancelsUpstream(t *testing.T) {
	upstream := newBlockingNonStreamUpstream(t)
	clientCtx, cancelClient := context.WithCancel(context.Background())
	defer cancelClient()
	drainCtx, drain := WithNonStreamDisconnectDrain(clientCtx, 300*time.Millisecond)
	require.NotNil(t, drain)
	defer drain.Stop()

	done := startTestNonStreamPassthrough(t, upstream, drainCtx)
	<-upstream.received
	start := time.Now()
	cancelClient()

	select {
	case <-upstream.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for drain timeout cancel")
	}
	require.GreaterOrEqual(t, time.Since(start), 250*time.Millisecond)
	out := <-done
	require.Error(t, out.err)
	require.Nil(t, out.result)
}
