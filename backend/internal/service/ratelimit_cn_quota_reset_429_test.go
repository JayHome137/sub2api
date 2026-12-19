//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseZhipuQuotaResetTime_UsesBeijingTime(t *testing.T) {
	now := time.Date(2026, 12, 6, 6, 1, 52, 0, time.UTC)
	body := []byte(`{"error":{"code":"1310","message":"您已达到每周/每月使用上限，您的限额将在 2026-12-07 18:05:04 重置。"}}`)
	got := parseZhipuQuotaResetTime(body, now)
	require.NotNil(t, got)
	require.True(t, got.Equal(time.Date(2026, 12, 7, 10, 5, 4, 0, time.UTC)), "got %s", got.UTC())
	require.Nil(t, parseZhipuQuotaResetTime([]byte(`{"error":{"code":"1310","message":"您的限额将在 2026-12-05 18:05:04 重置。"}}`), now))
}

func TestCNProviderResponseIndicatesTransient429(t *testing.T) {
	require.True(t, cnProviderResponseIndicatesTransient429([]byte(`{"error":{"message":"The engine is currently overloaded, please try again later","type":"engine_overloaded_error"}}`)))
	require.True(t, cnProviderResponseIndicatesTransient429([]byte(`{"error":{"code":"1305","message":"该模型当前访问量过大，请您稍后再试"}}`)))
	require.False(t, cnProviderResponseIndicatesTransient429([]byte(`{"error":{"message":"You've reached your weekly usage limit"}}`)))
}
