package router

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodexSyncScopeCannotUsePublicAPIRoutes(t *testing.T) {
	f := newManagementHTTPFixture(t)
	channel := model.Channel{Name: "synthetic-codex-export", Key: "synthetic-secret-not-exported", Type: constant.ChannelTypeCodex}
	require.NoError(t, model.DB.Create(&channel).Error)
	payload, err := common.Marshal(service.CreateManagementKeyInput{
		Name: "requires-root", Scopes: []string{service.CodexSyncScope}, ChannelIDs: []int{channel.Id},
	})
	require.NoError(t, err)
	admin := f.request(http.MethodPost, "/api/management/keys", f.adminSession, string(payload), "http://myapi.local", "")
	require.Equal(t, http.StatusBadRequest, admin.Code)
	assert.NotContains(t, admin.Body.String(), model.ManagementKeyPrefix)

	_, key := f.create(t, f.session, []string{service.CodexSyncScope}, []int{channel.Id}, nil)
	response := f.request(http.MethodGet, "/api/management/capabilities", key, "", "", "")
	require.Equal(t, http.StatusUnauthorized, response.Code)
	response = f.request(http.MethodGet, "/api/channel/"+strconv.Itoa(channel.Id), key, "", "", "")
	require.Equal(t, http.StatusUnauthorized, response.Code)
	response = f.request(http.MethodGet, "/api/internal/codex-sync/channels/"+strconv.Itoa(channel.Id), key, "", "", "")
	require.Equal(t, http.StatusNotFound, response.Code)
	assert.NotContains(t, response.Body.String(), "access_token")
}
