package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaintenanceAdmissionExpiresBeforeStaleSeal(t *testing.T) {
	admission := NewMaintenanceAdmission()
	now := time.Unix(1700000000, 0)
	admission.now = func() time.Time { return now }
	initial := admission.Status()
	require.True(t, admission.Admit())
	paused, ok := admission.Pause(initial.Instance, initial.Generation, time.Second)
	require.True(t, ok)
	assert.Equal(t, MaintenanceDraining, paused.Phase)
	assert.Equal(t, 1, paused.ActiveRequests)
	assert.False(t, admission.Admit())
	_, ok = admission.Seal(paused.Instance, paused.Generation)
	assert.False(t, ok)

	now = now.Add(time.Second)
	admission.Finish()
	state, ok := admission.Seal(paused.Instance, paused.Generation)
	require.False(t, ok)
	assert.Equal(t, MaintenanceAccepting, state.Phase)
	assert.Greater(t, state.Generation, paused.Generation)
	require.True(t, admission.Admit())
	admission.Finish()

	newPause, ok := admission.Pause(state.Instance, state.Generation, time.Second)
	require.True(t, ok)
	_, ok = admission.Resume(paused.Instance, paused.Generation)
	assert.False(t, ok)
	_, ok = admission.Seal(NewMaintenanceAdmission().Status().Instance, newPause.Generation)
	assert.False(t, ok)
	sealed, ok := admission.Seal(newPause.Instance, newPause.Generation)
	require.True(t, ok)
	assert.Equal(t, MaintenanceSealed, sealed.Phase)
	now = now.Add(time.Hour)
	assert.False(t, admission.Admit())
	resumed, ok := admission.Resume(sealed.Instance, sealed.Generation)
	require.True(t, ok)
	assert.Equal(t, MaintenanceAccepting, resumed.Phase)
}
