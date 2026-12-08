package service

import (
	"sync"
	"time"

	"github.com/ForceMind/MyAPI/common"
)

type MaintenanceAdmissionPhase string

const (
	MaintenanceAccepting MaintenanceAdmissionPhase = "accepting"
	MaintenanceDraining  MaintenanceAdmissionPhase = "draining"
	MaintenanceSealed    MaintenanceAdmissionPhase = "sealed"

	MaxMaintenanceWait = 15 * time.Minute
)

type MaintenanceAdmissionStatus struct {
	Instance       string                    `json:"instance"`
	Generation     uint64                    `json:"generation"`
	Phase          MaintenanceAdmissionPhase `json:"phase"`
	ActiveRequests int                       `json:"active_requests"`
	ExpiresAt      time.Time                 `json:"expires_at,omitzero"`
}

// MaintenanceAdmission accounts for work admitted to a single HTTP process.
// A sealed admission pause does not constitute authorization to stop it.
type MaintenanceAdmission struct {
	mu    sync.Mutex
	state MaintenanceAdmissionStatus
	now   func() time.Time
}

func NewMaintenanceAdmission() *MaintenanceAdmission {
	return &MaintenanceAdmission{
		state: MaintenanceAdmissionStatus{Instance: common.GetUUID(), Phase: MaintenanceAccepting},
		now:   time.Now,
	}
}

func (a *MaintenanceAdmission) expireLocked(now time.Time) {
	if a.state.Phase == MaintenanceDraining && !now.Before(a.state.ExpiresAt) {
		a.state.Phase = MaintenanceAccepting
		a.state.Generation++
		a.state.ExpiresAt = time.Time{}
	}
}

func (a *MaintenanceAdmission) Admit() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireLocked(a.now())
	if a.state.Phase != MaintenanceAccepting {
		return false
	}
	a.state.ActiveRequests++
	return true
}

func (a *MaintenanceAdmission) Finish() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state.ActiveRequests--
}

func (a *MaintenanceAdmission) Status() MaintenanceAdmissionStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireLocked(a.now())
	return a.state
}

func (a *MaintenanceAdmission) Pause(instance string, generation uint64, wait time.Duration) (MaintenanceAdmissionStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.expireLocked(now)
	if a.state.Instance != instance || a.state.Generation != generation ||
		a.state.Phase != MaintenanceAccepting || wait <= 0 || wait > MaxMaintenanceWait {
		return a.state, false
	}
	a.state.Phase = MaintenanceDraining
	a.state.Generation++
	a.state.ExpiresAt = now.Add(wait)
	return a.state, true
}

// Seal cancels the automatic reopening only while this exact pause still
// owns admission. An expired pause can never stand in for a new maintenance
// window, even if all earlier requests subsequently finish.
func (a *MaintenanceAdmission) Seal(instance string, generation uint64) (MaintenanceAdmissionStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireLocked(a.now())
	if a.state.Instance != instance || a.state.Generation != generation ||
		a.state.Phase != MaintenanceDraining || a.state.ActiveRequests != 0 {
		return a.state, false
	}
	a.state.Phase = MaintenanceSealed
	a.state.Generation++
	a.state.ExpiresAt = time.Time{}
	return a.state, true
}

func (a *MaintenanceAdmission) Resume(instance string, generation uint64) (MaintenanceAdmissionStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireLocked(a.now())
	if a.state.Instance != instance || a.state.Generation != generation || a.state.Phase == MaintenanceAccepting {
		return a.state, false
	}
	a.state.Phase = MaintenanceAccepting
	a.state.Generation++
	a.state.ExpiresAt = time.Time{}
	return a.state, true
}
