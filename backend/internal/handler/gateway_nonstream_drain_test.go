package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func newDrainTestContext(t *testing.T) (*gin.Context, context.CancelFunc) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	clientCtx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(clientCtx)
	return c, cancel
}

func newDrainTestHandler(timeoutSeconds int) *GatewayHandler {
	cfg := &config.Config{}
	cfg.Gateway.NonStreamClientDisconnectTimeout = timeoutSeconds
	return &GatewayHandler{cfg: cfg}
}

func newDrainObserverLogger() (*zap.Logger, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.InfoLevel)
	return zap.New(core), logs
}

func waitDisconnected(t *testing.T, tracker *nonStreamDrainTracker) {
	t.Helper()
	require.Eventually(t, func() bool { _, ok := tracker.drain.DisconnectedAt(); return ok }, time.Second, 5*time.Millisecond)
}

func TestPrepareNonStreamDisconnectDrain_HoldsSlotsUntilExplicitRelease(t *testing.T) {
	h := newDrainTestHandler(1800)
	c, cancelClient := newDrainTestContext(t)
	defer cancelClient()

	slotCtx, tracker, cleanup := h.prepareNonStreamDisconnectDrain(c, zap.NewNop(), false)
	require.NotNil(t, tracker)
	require.Equal(t, 1800*time.Second, tracker.drain.Timeout)
	require.Same(t, tracker.drain, service.NonStreamDisconnectDrainFromContext(c.Request.Context()))

	var userReleased, accountReleased atomic.Int32
	userRelease := wrapReleaseOnDone(slotCtx, func() { userReleased.Add(1) })
	accountRelease := wrapReleaseOnDone(slotCtx, func() { accountReleased.Add(1) })

	cancelClient()
	require.Error(t, c.Request.Context().Err())
	time.Sleep(100 * time.Millisecond)
	require.Equal(t, int32(0), userReleased.Load())
	require.Equal(t, int32(0), accountReleased.Load())
	waitDisconnected(t, tracker)

	accountRelease()
	userRelease()
	cleanup()
	time.Sleep(50 * time.Millisecond)
	accountRelease()
	userRelease()
	require.Equal(t, int32(1), userReleased.Load())
	require.Equal(t, int32(1), accountReleased.Load())
}

func TestPrepareNonStreamDisconnectDrain_StreamAndDisabledKeepOldBehavior(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout int
		stream  bool
	}{
		{name: "stream", timeout: 1800, stream: true},
		{name: "non-stream disabled", timeout: 0, stream: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newDrainTestHandler(tc.timeout)
			c, cancelClient := newDrainTestContext(t)
			defer cancelClient()
			originalCtx := c.Request.Context()

			slotCtx, tracker, cleanup := h.prepareNonStreamDisconnectDrain(c, zap.NewNop(), tc.stream)
			defer cleanup()
			require.Nil(t, tracker)
			require.Equal(t, originalCtx, slotCtx)
			require.Nil(t, service.NonStreamDisconnectDrainFromContext(c.Request.Context()))
			tracker.noteForward(nil, nil, errors.New("x"))

			var released atomic.Int32
			release := wrapReleaseOnDone(slotCtx, func() { released.Add(1) })
			cancelClient()
			require.Eventually(t, func() bool { return released.Load() == 1 }, time.Second, 5*time.Millisecond)
			release()
			require.Equal(t, int32(1), released.Load())
		})
	}
}

func TestLogNonStreamDisconnectBillingAndUnbilled(t *testing.T) {
	reqLog, logs := newDrainObserverLogger()
	h := newDrainTestHandler(1800)
	account := &service.Account{ID: 42, Name: "test-account-a"}
	result := &service.ForwardResult{
		RequestID:     "rid-1",
		Model:         "claude-sonnet-4-5",
		UpstreamModel: "claude-sonnet-4-5",
		Duration:      320 * time.Second,
		Usage:         service.ClaudeUsage{InputTokens: 100, OutputTokens: 20},
	}

	c, cancelClient := newDrainTestContext(t)
	_, tracker, cleanup := h.prepareNonStreamDisconnectDrain(c, reqLog, false)
	logNonStreamDisconnectBilling(c, reqLog, tracker, account, result)
	require.Equal(t, 0, logs.Len())

	cancelClient()
	waitDisconnected(t, tracker)
	logNonStreamDisconnectBilling(c, reqLog, tracker, account, result)
	tracker.noteForward(account, result, nil)
	cleanup()
	require.Len(t, logs.FilterMessage("gateway.nonstream_client_disconnected_billed").All(), 1)
	require.Empty(t, logs.FilterMessage("gateway.nonstream_client_disconnected_unbilled").All())

	reason, status := classifyNonStreamUnbilled(c, fmt.Errorf("wrap: %w", &service.UpstreamFailoverError{StatusCode: 503}), time.Second, 1800*time.Second)
	require.Equal(t, "upstream_status", reason)
	require.Equal(t, 503, status)
}
