//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type streamFailedTempUnschedRepo struct {
	mockAccountRepoForGemini
	tempCalls        int
	tempReason       string
	modelScopes      []string
	rateLimitedCalls int
	errorCalls       int
}

func (r *streamFailedTempUnschedRepo) SetTempUnschedulable(_ context.Context, _ int64, _ time.Time, reason string) error {
	r.tempCalls++
	r.tempReason = reason
	return nil
}

func (r *streamFailedTempUnschedRepo) SetModelRateLimit(_ context.Context, _ int64, scope string, _ time.Time, _ ...string) error {
	r.modelScopes = append(r.modelScopes, scope)
	return nil
}

func (r *streamFailedTempUnschedRepo) SetRateLimited(_ context.Context, _ int64, _ time.Time) error {
	r.rateLimitedCalls++
	return nil
}

func (r *streamFailedTempUnschedRepo) SetError(_ context.Context, _ int64, _ string) error {
	r.errorCalls++
	return nil
}

func streamFailedTempUnschedAccount(platform string, rules ...map[string]any) *Account {
	account := &Account{
		ID: 8307, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{},
	}
	if len(rules) > 0 {
		ruleList := make([]any, 0, len(rules))
		for _, rule := range rules {
			ruleList = append(ruleList, rule)
		}
		account.Credentials["temp_unschedulable_enabled"] = true
		account.Credentials["temp_unschedulable_rules"] = ruleList
	}
	return account
}

func streamFailedTempUnschedRule(status int, keyword, scope string) map[string]any {
	rule := map[string]any{"error_code": status, "keywords": []any{keyword}, "duration_minutes": 10}
	if scope != "" {
		rule["scope"] = scope
	}
	return rule
}

func newStreamFailedTempUnschedService() (*OpenAIGatewayService, *streamFailedTempUnschedRepo) {
	repo := &streamFailedTempUnschedRepo{}
	return &OpenAIGatewayService{rateLimitService: NewRateLimitService(repo, nil, &config.Config{}, nil, nil)}, repo
}

const streamFailed503Payload = `{"type":"response.failed","response":{"status":"failed","instructions":"never match on instructions",` +
	`"error":{"status_code":503,"type":"upstream_error","message":"Upstream service temporarily unavailable"}}}`

const testTempUnschedScopeAccount = "account"

func TestOpenAIStreamFailedTempUnschedRule_UpstreamStatusMatchesRule(t *testing.T) {
	svc, repo := newStreamFailedTempUnschedService()
	account := streamFailedTempUnschedAccount(PlatformOpenAI,
		streamFailedTempUnschedRule(http.StatusServiceUnavailable, "temporarily unavailable", testTempUnschedScopeAccount))

	status, handled := svc.handleOpenAIStreamTerminalAccountSideEffects(nil, account, []byte(streamFailed503Payload),
		"Upstream service temporarily unavailable", nil, "gpt-5.4")

	require.Equal(t, http.StatusBadGateway, status)
	require.True(t, handled)
	// Known-model non-401 temp-unsched rules persist at model scope locally.
	require.Equal(t, []string{"gpt-5.4"}, repo.modelScopes)
	require.Zero(t, repo.tempCalls)
}

func TestOpenAIStreamFailedTempUnschedRule_NoMatchAndRequestScoped403(t *testing.T) {
	svc, repo := newStreamFailedTempUnschedService()
	account := streamFailedTempUnschedAccount(PlatformOpenAI,
		streamFailedTempUnschedRule(http.StatusServiceUnavailable, "quota exhausted", testTempUnschedScopeAccount))
	status, handled := svc.handleOpenAIStreamTerminalAccountSideEffects(nil, account, []byte(streamFailed503Payload), "", nil, "gpt-5.4")
	require.Equal(t, http.StatusBadGateway, status)
	require.False(t, handled)
	require.Empty(t, repo.modelScopes)
	require.Zero(t, repo.tempCalls)

	payload403 := []byte(`{"type":"response.failed","response":{"error":{"status_code":403,"type":"permission_error","message":"region not supported"}}}`)
	acc403 := streamFailedTempUnschedAccount(PlatformOpenAI,
		streamFailedTempUnschedRule(http.StatusForbidden, "region not supported", testTempUnschedScopeAccount))
	status, handled = svc.handleOpenAIStreamTerminalAccountSideEffects(nil, acc403, payload403, "", nil, "gpt-5.4")
	require.Equal(t, http.StatusForbidden, status)
	require.True(t, handled)
	require.Equal(t, []string{"gpt-5.4"}, repo.modelScopes)
	require.Zero(t, repo.tempCalls)

	// Without a model key, temp-unsched falls back to account-wide SetTempUnschedulable.
	svcNoModel, repoNoModel := newStreamFailedTempUnschedService()
	status, handled = svcNoModel.handleOpenAIStreamTerminalAccountSideEffects(nil, streamFailedTempUnschedAccount(PlatformOpenAI,
		streamFailedTempUnschedRule(http.StatusServiceUnavailable, "temporarily unavailable", testTempUnschedScopeAccount)),
		[]byte(streamFailed503Payload), "Upstream service temporarily unavailable", nil)
	require.Equal(t, http.StatusBadGateway, status)
	require.True(t, handled)
	require.Equal(t, 1, repoNoModel.tempCalls)
	var state TempUnschedState
	require.NoError(t, json.Unmarshal([]byte(repoNoModel.tempReason), &state))
	require.Equal(t, http.StatusServiceUnavailable, state.StatusCode)
	require.Equal(t, "temporarily unavailable", state.MatchedKeyword)
	require.NotContains(t, state.ErrorMessage, "instructions")
}

func TestOpenAIStreamFailedTempUnschedRule_StreamReaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, run := range map[string]func(*OpenAIGatewayService, *gin.Context, *http.Response, *Account) error{
		"stream": func(s *OpenAIGatewayService, c *gin.Context, r *http.Response, a *Account) error {
			_, err := s.handleStreamingResponse(c.Request.Context(), r, c, a, time.Now(), "gpt-5.4", "gpt-5.4")
			return err
		},
		"passthrough": func(s *OpenAIGatewayService, c *gin.Context, r *http.Response, a *Account) error {
			_, err := s.handleStreamingResponsePassthrough(c.Request.Context(), r, c, a, time.Now(), "gpt-5.4", "gpt-5.4")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo := newStreamFailedTempUnschedService()
			account := streamFailedTempUnschedAccount(PlatformOpenAI,
				streamFailedTempUnschedRule(http.StatusServiceUnavailable, "temporarily unavailable", testTempUnschedScopeAccount))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("data: " + streamFailed503Payload + "\n\n")),
			}
			err := run(svc, c, resp, account)
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, []string{"gpt-5.4"}, repo.modelScopes)
		})
	}
}
