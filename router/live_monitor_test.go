package router

import (
	"net/http"
	"os"
	"testing"
	"time"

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

	status := common.SystemStatus{CPUUsage: 94.4, SampleID: 42, SampledAt: time.UnixMilli(5000)}
	common.RecordCPUOverload(status, 90)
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
	require.NotEmpty(t, envelope.Data.CPUOverloads)
	assert.Equal(t, uint64(42), envelope.Data.CPUOverloads[0].SampleID)
	assert.Equal(t, 94.4, envelope.Data.CPUOverloads[0].CPUPercent)
	assert.Equal(t, 90, envelope.Data.CPUOverloads[0].Threshold)
	assert.Nil(t, envelope.Data.CPUOverloads[0].ThrottledPeriods)

	const statsPath = "/api/performance/stats"
	deniedStats := fixture.request(http.MethodGet, statsPath, fixture.adminSession, "", "", "")
	require.Equal(t, http.StatusForbidden, deniedStats.Code, deniedStats.Body.String())
	stats := fixture.request(http.MethodGet, statsPath, fixture.session, "", "", "")
	require.Equal(t, http.StatusOK, stats.Code, stats.Body.String())
	assert.Equal(t, "no-store", stats.Header().Get("Cache-Control"))
	envelope.Data = service.LiveMonitorSnapshot{}
	require.NoError(t, common.Unmarshal(stats.Body.Bytes(), &envelope))
	require.NotEmpty(t, envelope.Data.CPUOverloads)
	assert.Equal(t, uint64(42), envelope.Data.CPUOverloads[0].SampleID)
}
