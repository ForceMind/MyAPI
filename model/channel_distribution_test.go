package model

import (
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelObservationsSQLite(t *testing.T) {
	channelObservationsContract(t, useLogDedupTestDB(t))
}

func channelObservationsContract(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := t.Context()
	weighted := &common.ChannelDecision{
		ChannelID: 2, Group: "ops", Kind: "weighted",
		Candidates: []common.ChannelCandidate{
			{ChannelID: 2, Reason: "selected", Share: 0.75},
			{ChannelID: 3, Name: "plus", Reason: "not_drawn", Share: 0.25},
			{ChannelID: 1, Reason: "other_tier"},
		},
	}
	for _, sample := range []struct {
		id    string
		route *common.ChannelDecision
	}{
		{"first", weighted}, {"first", weighted},
		{"new-weights", &common.ChannelDecision{ChannelID: 2, Group: "ops", Kind: "weighted", Candidates: []common.ChannelCandidate{
			{ChannelID: 2, Reason: "selected", Share: 0.25}, {ChannelID: 3, Reason: "not_drawn", Share: 0.75},
		}}},
		{"same", &common.ChannelDecision{ChannelID: 2, Group: "ops", Kind: "reused"}},
		{"new-owner", &common.ChannelDecision{ChannelID: 2, Group: "ops", Kind: "switched"}},
		{"fixed", &common.ChannelDecision{ChannelID: 2, Group: "ops", Kind: "specified"}},
		{"partial", &common.ChannelDecision{ChannelID: 2, Group: "ops", Kind: "weighted", Truncated: true}},
		{"old", nil},
	} {
		data, err := common.Marshal(map[string]any{"admin_info": map[string]any{"model_audit": common.ModelAudit{Route: sample.route}}})
		require.NoError(t, err)
		require.NoError(t, CreateLog(db, &Log{
			CreatedAt: 856, Type: LogTypeConsume, ChannelId: 2, ModelName: "test_1", Group: "ops",
			RequestId: sample.id, Other: string(data),
		}))
	}
	got, err := GetChannelDistribution(ctx, db, "ops", "test_1", 855, 856)
	require.NoError(t, err)
	assert.Equal(t, 2, got.Unrecorded)
	assert.Equal(t, []*ChannelAllocation{
		{ChannelID: 2, Weighted: 2, Expected: 0.5, Reused: 1, Switched: 1, Specified: 1},
		{ChannelID: 1}, {ChannelID: 3, Name: "plus", Expected: 0.5},
	}, got.Channels)
	outside, err := GetChannelDistribution(ctx, db, "ops", "test_1", 857, 858)
	require.NoError(t, err)
	assert.Empty(t, outside.Channels)
	_, err = GetChannelDistribution(ctx, db, "ops", "test_1", 857, 856)
	require.Error(t, err)

	for _, event := range []CodexRefreshEvent{
		{Source: "manual", Result: "success", Expires: 2000},
		{Source: "on_demand", Result: "reused", Expires: 2000},
		{Source: "scheduled", Result: "failed", Reason: "persistence"},
	} {
		require.NoError(t, RecordCodexRefresh(ctx, db, 2, event))
	}
	require.Error(t, RecordCodexRefresh(ctx, db, 2, CodexRefreshEvent{Source: "scheduled", Result: "failed", Reason: "raw-error"}))
	events, more, err := ListCodexRefreshHistory(ctx, db, 2)
	require.NoError(t, err)
	require.Len(t, events, 3)
	assert.Positive(t, events[0].ID)
	assert.NotEqual(t, events[0].ID, events[1].ID)
	assert.False(t, more)
	assert.Equal(t, "persistence", events[0].Reason)
	assert.Equal(t, "reused", events[1].Result)
	assert.Equal(t, int64(2000), events[2].Expires)
	other, _, err := ListCodexRefreshHistory(ctx, db, 3)
	require.NoError(t, err)
	assert.Empty(t, other)
}
