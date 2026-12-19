//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type restrictListingChannelRepoStub struct {
	ChannelRepository
	channels       []Channel
	groupPlatforms map[int64]string
}

func (s *restrictListingChannelRepoStub) ListAll(context.Context) ([]Channel, error) {
	return append([]Channel(nil), s.channels...), nil
}

func (s *restrictListingChannelRepoStub) GetGroupPlatforms(context.Context, []int64) (map[int64]string, error) {
	return s.groupPlatforms, nil
}

func TestChannelService_FilterModelsAllowedByRestriction(t *testing.T) {
	const groupID int64 = 10
	repo := &restrictListingChannelRepoStub{
		channels: []Channel{{
			ID:             1,
			Name:           "restricted",
			Status:         StatusActive,
			GroupIDs:       []int64{groupID},
			RestrictModels: true,
			ModelPricing: []ChannelModelPricing{{
				Platform: PlatformOpenAI,
				Models:   []string{"gpt-5.5", "gpt-6"},
			}},
		}},
		groupPlatforms: map[int64]string{groupID: PlatformOpenAI},
	}
	svc := NewChannelService(repo, nil, nil, nil, nil)

	require.True(t, svc.ChannelRestrictsModels(context.Background(), groupID))
	require.Equal(t,
		[]string{"gpt-5.5", "gpt-6"},
		svc.FilterModelsAllowedByRestriction(context.Background(), groupID, PlatformOpenAI, []string{"gpt-5.5", "gpt-5.6", "gpt-6"}),
	)
	require.False(t, svc.ChannelRestrictsModels(context.Background(), 999))
}
