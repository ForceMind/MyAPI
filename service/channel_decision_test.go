package service

import (
	"net/http/httptest"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelDispatchEvidence(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 2}, UsingGroup: "auto"}
	common.SetContextKey(c, constant.ContextKeyAutoGroup, "ops")
	common.SetContextKey(c, constant.ContextKeyChannelName, "plus")
	policy := model.BuildChannelRoutingPolicy([]model.ChannelRoutingCandidate{
		{ChannelID: 1, Priority: 7, Weight: 200},
		{ChannelID: 2, ChannelName: "plus", Priority: 10, Weight: 30},
		{ChannelID: 3, Priority: 10, Weight: 10},
		{ChannelID: 4, Priority: 10},
		{ChannelID: 5, Priority: 10, Weight: 50, RouteError: "account_cooling_down"},
		{ChannelID: 6, ChannelName: "invalid\nname", RouteError: "untrusted provider text"},
	})
	c.Set(weightedSelectionKey, weightedSelection{2, policy})
	require.Nil(t, common.ModelAuditSnapshot(c), "selection alone is not a dispatch")
	ObserveChannelDispatch(c, info)
	audit := common.ModelAuditSnapshot(c)
	require.NotNil(t, audit)
	require.NotNil(t, audit.Route)
	assert.Equal(t, "ops", audit.Route.Group)
	assert.Equal(t, "weighted", audit.Route.Kind)
	assert.Equal(t, []common.ChannelCandidate{
		{ChannelID: 2, Name: "plus", Priority: 10, Weight: 30, Share: .75, Reason: "selected"},
		{ChannelID: 3, Priority: 10, Weight: 10, Share: .25, Reason: "not_drawn"},
		{ChannelID: 4, Priority: 10, Reason: "zero_weight"},
		{ChannelID: 1, Priority: 7, Weight: 200, Reason: "lower_priority"},
		{ChannelID: 5, Priority: 10, Weight: 50, Reason: "account_cooling_down"},
		{ChannelID: 6, Reason: "excluded"},
	}, audit.Route.Candidates)
	common.ResetModelAudit(c)
	require.Nil(t, common.ModelAuditSnapshot(c))
	c.Set(accountAffinityIndexKey, channelAccountAffinity{ChannelID: 2, CodexChat: true, Identity: "synthetic"})
	ObserveChannelDispatch(c, info)
	reused := common.ModelAuditSnapshot(c)
	require.NotNil(t, reused)
	require.NotNil(t, reused.Route)
	assert.Equal(t, "reused", reused.Route.Kind)
	assert.Empty(t, reused.Route.Candidates)

	for _, test := range []struct {
		kind    string
		session *codexSessionRoute
	}{
		{"reused", &codexSessionRoute{reused: true}},
		{"switched", &codexSessionRoute{switched: true}},
		{"specified", nil},
	} {
		t.Run(test.kind, func(t *testing.T) {
			request, _ := gin.CreateTestContext(httptest.NewRecorder())
			request.Set(weightedSelectionKey, weightedSelection{3, policy})
			if test.session == nil {
				common.SetContextKey(request, constant.ContextKeyTokenSpecificChannelId, "2")
			} else {
				request.Set(codexSessionKey, test.session)
			}
			ObserveChannelDispatch(request, info)
			got := common.ModelAuditSnapshot(request)
			require.NotNil(t, got)
			require.NotNil(t, got.Route)
			assert.Equal(t, test.kind, got.Route.Kind)
			assert.Equal(t, 2, got.Route.ChannelID)
			assert.Empty(t, got.Route.Candidates, "must not attribute the overridden fallback draw")
		})
	}
}

func TestChannelDispatchLargePoolKeepsSelectedChannel(t *testing.T) {
	candidates := make([]model.ChannelRoutingCandidate, 65)
	for i := range candidates {
		candidates[i].ChannelID = i + 1
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(weightedSelectionKey, weightedSelection{65, model.BuildChannelRoutingPolicy(candidates)})
	ObserveChannelDispatch(c, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 65}, UsingGroup: "ops"})
	audit := common.ModelAuditSnapshot(c)
	require.NotNil(t, audit)
	require.NotNil(t, audit.Route)
	require.Len(t, audit.Route.Candidates, 64)
	assert.True(t, audit.Route.Truncated)
	assert.Equal(t, 65, audit.Route.Candidates[0].ChannelID)
	assert.Equal(t, "selected", audit.Route.Candidates[0].Reason)
}
