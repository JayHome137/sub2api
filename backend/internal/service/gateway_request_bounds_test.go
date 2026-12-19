//go:build unit

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseGatewayRequest_GuardsDepthAndModelLength(t *testing.T) {
	deep := []byte(strings.Repeat("[", MaxGatewayJSONDepth+1) + "1" + strings.Repeat("]", MaxGatewayJSONDepth+1))
	_, err := ParseGatewayRequest(NewRequestBodyRef(deep), PlatformAnthropic)
	require.ErrorContains(t, err, "nesting depth")

	// Braces inside strings must not count toward nesting depth.
	quoted := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"` + strings.Repeat("{", MaxGatewayJSONDepth+10) + `"}]}`)
	parsed, err := ParseGatewayRequest(NewRequestBodyRef(quoted), PlatformAnthropic)
	require.NoError(t, err)
	require.Equal(t, "claude-sonnet-4-5", parsed.Model)

	longModel := strings.Repeat("m", MaxGatewayModelNameLength+1)
	_, err = ParseGatewayRequest(NewRequestBodyRef([]byte(`{"model":"`+longModel+`"}`)), PlatformOpenAI)
	require.ErrorIs(t, err, ErrModelNameTooLong)
}

func TestShouldPreFilterThinkingBlocksForAccount(t *testing.T) {
	require.False(t, shouldPreFilterThinkingBlocksForAccount(&Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}, "claude-sonnet-4-5"))
	require.False(t, shouldPreFilterThinkingBlocksForAccount(&Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth}, "claude-opus-4-6"))
	require.True(t, shouldPreFilterThinkingBlocksForAccount(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, "claude-sonnet-4-5"))
}
