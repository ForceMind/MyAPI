package middleware

import (
	"net/http"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCPUOverloadEvidenceOnlyRecordsActualCPURejections(t *testing.T) {
	status := common.SystemStatus{SampleID: 33, SampledAt: time.UnixMilli(5000), CPUUsage: 94.4, MemoryUsage: 99.1}
	config := common.PerformanceMonitorConfig{Enabled: false, CPUThreshold: 90, MemoryThreshold: 90}
	count := len(common.RecentCPUOverloads())
	assert.Nil(t, checkPerformanceStatus(config, status))
	config.Enabled = true
	status.CPUUsage = 90.9
	err := checkPerformanceStatus(config, status)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, err.StatusCode)
	assert.Equal(t, "system_memory_overloaded", string(err.GetErrorCode()))
	assert.Len(t, common.RecentCPUOverloads(), count)

	status.CPUUsage = 94.4
	err = checkPerformanceStatus(config, status)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, err.StatusCode)
	assert.Equal(t, "system_cpu_overloaded", string(err.GetErrorCode()))
	assert.Equal(t, "system cpu overloaded (current: 94.4%, threshold: 90%)", err.Error())
	evidence := common.RecentCPUOverloads()
	require.Len(t, evidence, count+1)
	assert.Equal(t, status.SampleID, evidence[0].SampleID)
	assert.Equal(t, 94.4, evidence[0].CPUPercent)
	assert.Equal(t, 90, evidence[0].Threshold)
	assert.Nil(t, evidence[0].ProcessCPUPercent)
}
