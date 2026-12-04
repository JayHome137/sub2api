//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type totpFailClosedCacheStub struct {
	attempts    int
	attemptsErr error
}

func (s *totpFailClosedCacheStub) GetSetupSession(context.Context, int64) (*TotpSetupSession, error) {
	return nil, nil
}
func (s *totpFailClosedCacheStub) SetSetupSession(context.Context, int64, *TotpSetupSession, time.Duration) error {
	return nil
}
func (s *totpFailClosedCacheStub) DeleteSetupSession(context.Context, int64) error { return nil }
func (s *totpFailClosedCacheStub) GetLoginSession(context.Context, string) (*TotpLoginSession, error) {
	return nil, nil
}
func (s *totpFailClosedCacheStub) SetLoginSession(context.Context, string, *TotpLoginSession, time.Duration) error {
	return nil
}
func (s *totpFailClosedCacheStub) DeleteLoginSession(context.Context, string) error { return nil }
func (s *totpFailClosedCacheStub) IncrementVerifyAttempts(context.Context, int64) (int, error) {
	return s.attempts + 1, nil
}
func (s *totpFailClosedCacheStub) GetVerifyAttempts(context.Context, int64) (int, error) {
	return s.attempts, s.attemptsErr
}
func (s *totpFailClosedCacheStub) ClearVerifyAttempts(context.Context, int64) error { return nil }
func (s *totpFailClosedCacheStub) SetStepUpGrant(context.Context, int64, string, time.Duration) error {
	return nil
}
func (s *totpFailClosedCacheStub) HasStepUpGrant(context.Context, int64, string) (bool, error) {
	return false, nil
}

func TestTotpServiceVerifyCode_FailClosedOnRateLimitError(t *testing.T) {
	svc := &TotpService{
		cache: &totpFailClosedCacheStub{attemptsErr: errors.New("redis unavailable")},
	}
	err := svc.VerifyCode(context.Background(), 42, "123456")
	require.Error(t, err)
	require.Contains(t, err.Error(), "two-factor verification temporarily unavailable")
}

func TestTotpServiceVerifyCode_FailClosedOnNilCache(t *testing.T) {
	svc := &TotpService{}
	err := svc.VerifyCode(context.Background(), 42, "123456")
	require.Error(t, err)
	require.Contains(t, err.Error(), "two-factor verification temporarily unavailable")
}

func TestTotpServiceVerifyCode_BlocksAtMaxAttempts(t *testing.T) {
	svc := &TotpService{
		cache: &totpFailClosedCacheStub{attempts: maxTotpAttempts},
	}
	err := svc.VerifyCode(context.Background(), 42, "123456")
	require.ErrorIs(t, err, ErrTotpTooManyAttempts)
}
