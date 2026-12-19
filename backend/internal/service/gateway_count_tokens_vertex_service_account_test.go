//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestForwardCountTokensVertexServiceAccountReturnsNotFoundWithoutUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", nil)

	account := &Account{
		ID:       9497,
		Platform: PlatformAnthropic,
		Type:     AccountTypeServiceAccount,
		Credentials: map[string]any{
			"project_id": "vertex-proj",
			"location":   "us-east5",
		},
	}
	parsed, err := ParseGatewayRequest(
		NewRequestBodyRef([]byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hello"}]}`)),
		PlatformAnthropic,
	)
	require.NoError(t, err)

	err = (&GatewayService{}).ForwardCountTokens(context.Background(), c, account, parsed)
	require.Equal(t, http.StatusNotFound, rec.Code, "body=%s", rec.Body.String())
	require.NoError(t, err)

	body := rec.Body.Bytes()
	require.Equal(t, "error", gjson.GetBytes(body, "type").String(), string(body))
	require.Equal(t, "not_found_error", gjson.GetBytes(body, "error.type").String(), string(body))
	require.Contains(t, gjson.GetBytes(body, "error.message").String(), "count_tokens", string(body))
	require.NotEqual(t, StatusError, account.Status)
	require.Empty(t, account.ErrorMessage)
}

func TestForwardCountTokensVertexServiceAccountGuardKeepsGeminiServiceAccountNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", nil)

	account := &Account{
		ID:       9498,
		Platform: PlatformGemini,
		Type:     AccountTypeServiceAccount,
		Credentials: map[string]any{
			"project_id": "vertex-proj",
			"location":   "us-central1",
		},
	}
	parsed, err := ParseGatewayRequest(
		NewRequestBodyRef([]byte(`{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`)),
		PlatformAnthropic,
	)
	require.NoError(t, err)

	err = (&GatewayService{}).ForwardCountTokens(context.Background(), c, account, parsed)
	require.ErrorContains(t, err, "unsupported service account platform: gemini")
}
