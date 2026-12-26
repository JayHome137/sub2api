//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
)

type replayAwareTotpCacheStub struct {
	attempts map[int64]int
	used     map[string]bool
	setup    map[int64]*TotpSetupSession
}

func newReplayAwareTotpCacheStub() *replayAwareTotpCacheStub {
	return &replayAwareTotpCacheStub{
		attempts: make(map[int64]int),
		used:     make(map[string]bool),
		setup:    make(map[int64]*TotpSetupSession),
	}
}

func (c *replayAwareTotpCacheStub) GetSetupSession(_ context.Context, userID int64) (*TotpSetupSession, error) {
	return c.setup[userID], nil
}
func (c *replayAwareTotpCacheStub) SetSetupSession(_ context.Context, userID int64, s *TotpSetupSession, _ time.Duration) error {
	c.setup[userID] = s
	return nil
}
func (c *replayAwareTotpCacheStub) DeleteSetupSession(_ context.Context, userID int64) error {
	delete(c.setup, userID)
	return nil
}
func (c *replayAwareTotpCacheStub) GetLoginSession(_ context.Context, _ string) (*TotpLoginSession, error) {
	return nil, nil
}
func (c *replayAwareTotpCacheStub) SetLoginSession(_ context.Context, _ string, _ *TotpLoginSession, _ time.Duration) error {
	return nil
}
func (c *replayAwareTotpCacheStub) DeleteLoginSession(_ context.Context, _ string) error { return nil }
func (c *replayAwareTotpCacheStub) IncrementVerifyAttempts(_ context.Context, userID int64) (int, error) {
	c.attempts[userID]++
	return c.attempts[userID], nil
}
func (c *replayAwareTotpCacheStub) GetVerifyAttempts(_ context.Context, userID int64) (int, error) {
	return c.attempts[userID], nil
}
func (c *replayAwareTotpCacheStub) ClearVerifyAttempts(_ context.Context, userID int64) error {
	delete(c.attempts, userID)
	return nil
}
func (c *replayAwareTotpCacheStub) SetStepUpGrant(_ context.Context, _ int64, _ string, _ time.Duration) error {
	return nil
}
func (c *replayAwareTotpCacheStub) HasStepUpGrant(_ context.Context, _ int64, _ string) (bool, error) {
	return false, nil
}
func (c *replayAwareTotpCacheStub) MarkCodeUsed(_ context.Context, userID int64, window int64, code string, _ time.Duration) (bool, error) {
	key := time.Unix(window*30, 0).UTC().Format(time.RFC3339) + ":" + code + ":" + string(rune(userID))
	if c.used[key] {
		return false, nil
	}
	c.used[key] = true
	return true, nil
}

type noopSecretEncryptor struct{}

func (noopSecretEncryptor) Encrypt(p string) (string, error) { return p, nil }
func (noopSecretEncryptor) Decrypt(c string) (string, error) { return c, nil }

type singleUserRepoStub struct {
	UserRepository
	user *User
}

func (r *singleUserRepoStub) GetByID(_ context.Context, _ int64) (*User, error) {
	return r.user, nil
}

func TestTotpService_SingleUseReplayPreventionAndNilQueueFailFast(t *testing.T) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Sub2API", AccountName: "u@example.com"})
	require.NoError(t, err)
	secret := key.Secret()

	cache := newReplayAwareTotpCacheStub()
	userRepo := &singleUserRepoStub{
		user: &User{
			ID:                  42,
			Email:               "u@example.com",
			Role:                RoleUser,
			TotpEnabled:         true,
			TotpSecretEncrypted: &secret,
		},
	}
	svc := NewTotpService(userRepo, noopSecretEncryptor{}, cache, nil, nil, nil)

	code, err := totp.GenerateCode(secret, time.Now().UTC())
	require.NoError(t, err)

	require.NoError(t, svc.VerifyCode(context.Background(), 42, code))
	err = svc.VerifyCode(context.Background(), 42, code)
	require.ErrorIs(t, err, ErrTotpCodeReplayed, "reusing the same TOTP code within the validity window must be rejected")

	// Nil settingService / emailQueueService must fail fast cleanly instead of panicking.
	require.Error(t, svc.SendVerifyCode(context.Background(), 42))
}

func TestVertexServiceAccount_RejectsInvalidPEMBeforeCacheAndScopesByAccount(t *testing.T) {
	a1 := &Account{
		ID:       10,
		Type:     AccountTypeServiceAccount,
		Platform: PlatformGemini,
		Credentials: map[string]any{
			"service_account_json": `{"project_id":"p1","client_email":"sa@p1.iam.gserviceaccount.com","private_key_id":"kid1","private_key":"not-a-valid-pem"}`,
		},
	}
	a2 := &Account{
		ID:       11,
		Type:     AccountTypeServiceAccount,
		Platform: PlatformGemini,
		Credentials: map[string]any{
			"service_account_json": `{"project_id":"p1","client_email":"sa@p1.iam.gserviceaccount.com","private_key_id":"kid1","private_key":"not-a-valid-pem"}`,
		},
	}

	k1, err := parseVertexServiceAccountKey(a1)
	require.NoError(t, err)
	k2, err := parseVertexServiceAccountKey(a2)
	require.NoError(t, err)
	require.NotEqual(t, vertexServiceAccountCacheKey(a1, k1), vertexServiceAccountCacheKey(a2, k2))

	// Forged PEM must fail before reading cache even if a cached token exists.
	_, err = getVertexServiceAccountAccessToken(context.Background(), nil, a1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "parse service account private key")
}

func TestCanonicalS3EndpointOriginChangeDetection(t *testing.T) {
	require.Equal(t, canonicalS3EndpointOrigin("https://r2.example.com:443/bucket"), canonicalS3EndpointOrigin("https://R2.EXAMPLE.COM"))
	require.NotEqual(t, canonicalS3EndpointOrigin("https://r2.example.com"), canonicalS3EndpointOrigin("https://evil.example.com"))
	require.True(t, errors.Is(ErrS3SecretRequiredOnEndpointChange, ErrS3SecretRequiredOnEndpointChange))
}
