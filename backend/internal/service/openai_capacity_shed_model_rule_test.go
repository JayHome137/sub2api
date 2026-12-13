//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func openAICapacityShedModelRuleAccount(accountType string) *Account {
	return &Account{
		ID:          1,
		Name:        "openai-" + accountType,
		Platform:    PlatformOpenAI,
		Type:        accountType,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Priority:    1,
		Credentials: map[string]any{},
		Extra:       map[string]any{},
	}
}

func TestOpenAICapacityShedModelRule_NextSelection(t *testing.T) {
	const (
		upstreamModel = "gpt-6-astra"
		otherModel    = "gpt-6.1-sol"
	)
	for _, routing := range []struct {
		name, accountType, requestedModel, mappedModel string
		passthrough                                    bool
	}{
		{"oauth_canonical", AccountTypeOAuth, upstreamModel, upstreamModel, false},
		{"oauth_normalized_mapping", AccountTypeOAuth, "astra-alias", "openai/" + upstreamModel, false},
		{"apikey_passthrough", AccountTypeAPIKey, upstreamModel, otherModel, true},
	} {
		t.Run(routing.name, func(t *testing.T) {
			account := openAICapacityShedModelRuleAccount(routing.accountType)
			account.Credentials["model_mapping"] = map[string]any{
				routing.requestedModel: routing.mappedModel,
				otherModel:             otherModel,
			}
			account.Credentials["access_token"] = "fixture"
			account.Credentials["api_key"] = "fixture"
			account.Extra = map[string]any{
				"openai_passthrough":         routing.passthrough,
				"openai_responses_supported": true,
			}
			backup := openAICapacityShedModelRuleAccount(routing.accountType)
			backup.ID = account.ID + 1
			backup.Priority = account.Priority + 1
			backup.Credentials["model_mapping"] = map[string]any{
				routing.requestedModel: routing.mappedModel,
				otherModel:             otherModel,
			}
			backup.Credentials["access_token"] = "fixture"
			backup.Credentials["api_key"] = "fixture"
			backup.Extra = map[string]any{
				"openai_passthrough":         routing.passthrough,
				"openai_responses_supported": true,
			}
			// Reload cooldown stored under the canonical upstream model (e.g. from
			// passthrough failover or normalized OAuth mapping) into the account snapshot.
			setAccountModelRateLimitSnapshot(account, upstreamModel, time.Now().Add(5*time.Minute), "upstream_404_model_not_found", time.Now())
			svc := &OpenAIGatewayService{
				cfg:         &config.Config{},
				accountRepo: stubOpenAIAccountRepo{accounts: []Account{*account, *backup}},
			}
			selection, selErr := svc.SelectAccountWithLoadAwareness(context.Background(), nil, "", routing.requestedModel, nil)
			require.NoError(t, selErr)
			require.NotNil(t, selection)
			require.NotNil(t, selection.Account)
			require.Equal(t, backup.ID, selection.Account.ID, "the next request should skip the cooled account and model")
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			require.True(t, account.IsSchedulableForModel(otherModel))
		})
	}

	t.Run("model_rate_limit_keys_include_canonical_upstream_model", func(t *testing.T) {
		account := openAICapacityShedModelRuleAccount(AccountTypeOAuth)
		account.Credentials["model_mapping"] = map[string]any{
			"astra-alias": "openai/" + upstreamModel,
		}
		setAccountModelRateLimitSnapshot(account, upstreamModel, time.Now().Add(5*time.Minute), "upstream_404_model_not_found", time.Now())
		keys := account.modelRateLimitKeysForRequest(context.Background(), "astra-alias")
		require.Contains(t, keys, upstreamModel)
		require.False(t, account.IsSchedulableForModel("astra-alias"))
		require.True(t, account.IsSchedulableForModel(otherModel))
	})
}
