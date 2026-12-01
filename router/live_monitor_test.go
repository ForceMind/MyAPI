package router

import (
	"net/http"
	"os"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOperationsLiveMonitorRequiresRootAndReportsContainerFallback(t *testing.T) {
	fixture := newManagementHTTPFixture(t)
	t.Setenv("container", "myapi-test")
	t.Setenv("MYAPI_OPERATIONS_SOCKET", "")
	const path = "/api/performance/live_monitor"
	denied := fixture.request(http.MethodGet, path, fixture.adminSession, "", "", "")
	require.Equal(t, http.StatusForbidden, denied.Code, denied.Body.String())

	result := fixture.request(http.MethodGet, path, fixture.session, "", "", "")
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	assert.Equal(t, "no-store", result.Header().Get("Cache-Control"))
	var envelope struct {
		Success bool                        `json:"success"`
		Data    service.LiveMonitorSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(result.Body.Bytes(), &envelope))
	assert.True(t, envelope.Success)
	assert.Equal(t, "container", envelope.Data.Scope)
	assert.Nil(t, envelope.Data.Host)
	assert.Equal(t, int32(os.Getpid()), envelope.Data.Process.PID)
	assert.Nil(t, envelope.Data.Upstream)
	assert.Positive(t, envelope.Data.SampledAt)
}
