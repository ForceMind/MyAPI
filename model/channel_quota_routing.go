package model

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

const (
	CodexHandoverQuotaSource        = "codex_handover_quota"
	CodexQuotaRouteLimitSource      = "codex_relay_usage_limit"
	CodexQuotaRouteLimitCode        = "usage_limit_reached"
	codexQuotaWindowPrimarySource   = "codex_wham_usage_primary"
	codexQuotaWindowSecondarySource = "codex_wham_usage_secondary"
)

var ErrCodexQuotaRouteIdentity = errors.New("Codex quota routing identity is unavailable")

type CodexQuotaRouteState struct {
	BelowReserve bool

	ReasonCode string
	Blocked    bool
	ResetAt    int64
	ObservedAt int64
	Source     string
}

// HasVersionedCodexQuotaEvidence prevents a missing deployment keyring from
// turning unreadable confirmed account evidence into an empty legacy lookup.
func HasVersionedCodexQuotaEvidence(ctx context.Context, db *gorm.DB) (bool, error) {
	if db == nil {
		return false, gorm.ErrInvalidDB
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var matches []struct{ ID int }
	err := db.WithContext(ctx).Model(&ChannelQuotaSnapshot{}).Select("id").
		Where("metric_type = ? AND identity_quality = ? AND subject_ref <> ?", "codex_rate_limit", ChannelQuotaIdentityQualityProviderConfirmed, "").
		Limit(1).Find(&matches).Error
	return len(matches) > 0, err
}

// Retention keeps the latest account facts until newer observations replace them.
func protectedCodexRoutingEvidenceQuery(db *gorm.DB) *gorm.DB {
	return db.Table("channel_quota_snapshots AS held").Select("held.id").
		Where("held.metric_type = ? AND ((held.source IN ? AND held.status = ?) OR (held.source IN ? AND held.status = ? AND held.error_code = ?) OR (held.source = ? AND held.status = ? AND held.error_code = ?))",
			"codex_rate_limit", []string{codexQuotaWindowPrimarySource, codexQuotaWindowSecondarySource, CodexHandoverQuotaSource}, "success",
			[]string{codexQuotaWindowPrimarySource, codexQuotaWindowSecondarySource}, "unsupported", "window_absent",
			CodexQuotaRouteLimitSource, "error", CodexQuotaRouteLimitCode).
		Where(`NOT EXISTS (
			SELECT 1 FROM channel_quota_snapshots AS newer
			WHERE newer.metric_type = held.metric_type AND newer.source = held.source AND newer.status = held.status
				AND (held.status = ? OR COALESCE(newer.error_code, '') = COALESCE(held.error_code, ''))
				AND COALESCE(newer.subject_ref, '') = COALESCE(held.subject_ref, '')
				AND COALESCE(newer.identity_quality, '') = COALESCE(held.identity_quality, '')
				AND COALESCE(newer.account_ref, '') = COALESCE(held.account_ref, '')
				AND (newer.observed_at > held.observed_at OR (newer.observed_at = held.observed_at AND newer.id > held.id))
		)`, "success")
}

// A provider can start a new quota window before the imported reset.
// Only healthy, newer evidence of the same window can supersede it early.
func codexHandoverRecovered(hold, sample ChannelQuotaSnapshot, now int64) bool {
	if hold.SubjectRef == "" || sample.SubjectRef != hold.SubjectRef ||
		sample.IdentityQuality != ChannelQuotaIdentityQualityProviderConfirmed ||
		(sample.Source != codexQuotaWindowPrimarySource && sample.Source != codexQuotaWindowSecondarySource) ||
		sample.Status != "success" || !sample.CodexObservationQualified ||
		sample.WindowSeconds != hold.WindowSeconds || sample.Available <= 0 || sample.Available > 100 ||
		sample.ObservedAt <= hold.ObservedAt || sample.ObservedAt > now {
		return false
	}
	return sample.ObservedAt >= hold.ResetAt ||
		(sample.CodexThresholdQualified && sample.ResetAt > hold.ResetAt && sample.Unit == "percent")
}

// ReadCodexQuotaRouteState uses confirmed account observations and exact limit markers.
// Read errors are returned to routing callers for a fail-closed decision.
func ReadCodexQuotaRouteState(ctx context.Context, db *gorm.DB, subjectRef, legacyAccountRef string, now int64) (CodexQuotaRouteState, error) {
	if db == nil || db.Dialector == nil {
		return CodexQuotaRouteState{}, gorm.ErrInvalidDB
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return CodexQuotaRouteState{}, err
	}
	if now <= 0 || subjectRef != "" && !canonicalChannelQuotaIdentitySubject(subjectRef) ||
		legacyAccountRef != "" && !canonicalLowerHex(legacyAccountRef, 64) ||
		subjectRef == "" && legacyAccountRef == "" {
		return CodexQuotaRouteState{}, ErrCodexQuotaRouteIdentity
	}

	// Each scalar subquery seeks to the newest row of one identity and
	// observation kind. Merge only their IDs in one statement, so all gates
	// see the same snapshot without sorting an account's entire history.
	type observation struct{ source, status, code string }
	kinds := []observation{
		{codexQuotaWindowPrimarySource, "success", ""},
		{codexQuotaWindowSecondarySource, "success", ""},
		{codexQuotaWindowPrimarySource, "unsupported", "window_absent"},
		{codexQuotaWindowSecondarySource, "unsupported", "window_absent"},
		{CodexQuotaRouteLimitSource, "error", CodexQuotaRouteLimitCode},
	}
	if subjectRef != "" {
		kinds = append(kinds, observation{CodexHandoverQuotaSource, "success", ""})
	}
	query := db.WithContext(ctx).Model(&ChannelQuotaSnapshot{})
	for _, kind := range kinds {
		for _, legacy := range []bool{false, true} {
			if legacy && legacyAccountRef == "" || !legacy && subjectRef == "" {
				continue
			}
			latest := db.WithContext(ctx).Model(&ChannelQuotaSnapshot{}).Select("id").
				Where("metric_type = ? AND source = ? AND status = ?", "codex_rate_limit", kind.source, kind.status)
			if legacy {
				latest = latest.Where("account_ref = ? AND (subject_ref = ? OR subject_ref IS NULL) AND (identity_quality = ? OR identity_quality IS NULL)", legacyAccountRef, "", "")
			} else {
				latest = latest.Where("subject_ref = ? AND identity_quality = ?", subjectRef, ChannelQuotaIdentityQualityProviderConfirmed)
			}
			if kind.code != "" {
				latest = latest.Where("error_code = ?", kind.code)
			}
			query = query.Or("id = (?)", latest.Order("observed_at DESC, id DESC").Limit(1))
		}
	}
	var rows []ChannelQuotaSnapshot
	if err := query.Find(&rows).Error; err != nil {
		return CodexQuotaRouteState{}, err
	}
	latest := make(map[[2]string]ChannelQuotaSnapshot, len(kinds))
	for _, row := range rows {
		key := [2]string{row.Source, row.Status}
		if old, ok := latest[key]; !ok || row.ObservedAt > old.ObservedAt || row.ObservedAt == old.ObservedAt && row.Id > old.Id {
			latest[key] = row
		}
	}
	observedWindows := make([]ChannelQuotaSnapshot, 0, 2)
	for _, source := range []string{codexQuotaWindowPrimarySource, codexQuotaWindowSecondarySource} {
		if snapshot, found := latest[[2]string{source, "success"}]; found {
			observedWindows = append(observedWindows, snapshot)
		}
	}
	pairedAbsence := func(snapshot ChannelQuotaSnapshot, after int64) bool {
		absence, found := latest[[2]string{snapshot.Source, "unsupported"}]
		if !found || absence.SampleID == "" ||
			absence.ObservedAt <= after || absence.ObservedAt <= snapshot.ObservedAt || absence.ObservedAt > now {
			return false
		}
		for _, other := range observedWindows {
			if other.Source != snapshot.Source && other.Available > 0 &&
				other.ObservedAt == absence.ObservedAt && other.SampleID == absence.SampleID {
				return true
			}
		}
		return false
	}

	var blocked, reserve CodexQuotaRouteState
	for _, snapshot := range observedWindows {
		if snapshot.Available > 0 {
			// Reuse the indexed observations. A low positive value is a
			// routing preference, never a 429 hold or migration evidence.
			if snapshot.CodexThresholdQualified && snapshot.SampleID != "" &&
				(snapshot.WindowSeconds == 5*3600 || snapshot.WindowSeconds == 7*86400) &&
				snapshot.ObservedAt > 0 && snapshot.ObservedAt <= now && now-snapshot.ObservedAt <= 300 &&
				snapshot.ResetAt > now && snapshot.ResetAt-snapshot.ObservedAt <= snapshot.WindowSeconds &&
				validAccountWindowPercent(snapshot) && *snapshot.Used >= 99 &&
				compareAccountRemaining(*snapshot.Used, 100) < 0 && !pairedAbsence(snapshot, 0) {
				reserve = CodexQuotaRouteState{BelowReserve: true, ObservedAt: snapshot.ObservedAt, ResetAt: snapshot.ResetAt, Source: snapshot.Source}
			}
			continue
		}
		// A reset releases only a zero observation from the preceding window.
		// A zero sampled at/after that reset is fresh exhaustion, even when
		// the provider still reports an already-passed reset timestamp.
		if snapshot.ResetAt > 0 && snapshot.ResetAt <= now && snapshot.ObservedAt < snapshot.ResetAt {
			continue
		}
		if pairedAbsence(snapshot, 0) {
			continue
		}
		blocked.Blocked = true
		if blocked.Source == "" || snapshot.ResetAt == 0 || blocked.ResetAt > 0 && snapshot.ResetAt > blocked.ResetAt {
			blocked.ResetAt = snapshot.ResetAt
			blocked.ObservedAt = snapshot.ObservedAt
			blocked.Source = snapshot.Source
		}
	}
	// Imported observations never qualify as native admission evidence.
	// Require a matching fresh provider window before lifting this hold.
	if subjectRef != "" {
		if hold, found := latest[[2]string{CodexHandoverQuotaSource, "success"}]; found {
			recovered := false
			for _, sample := range observedWindows {
				if codexHandoverRecovered(hold, sample, now) {
					recovered = true
				}
			}
			if !recovered && (!blocked.Blocked || blocked.ResetAt > 0 && hold.ResetAt > blocked.ResetAt) {
				blocked = CodexQuotaRouteState{Blocked: true, ResetAt: hold.ResetAt, ObservedAt: hold.ObservedAt, Source: hold.Source}
			}
		}
	}
	if blocked.Blocked {
		return blocked, nil
	}

	marker, found := latest[[2]string{CodexQuotaRouteLimitSource, "error"}]
	if !found || marker.Status != "error" || marker.ErrorCode != CodexQuotaRouteLimitCode ||
		marker.ResetAt > 0 && marker.ResetAt <= now && marker.ObservedAt < marker.ResetAt {
		return reserve, nil
	}
	// A larger row ID only proves commit order. Every window previously
	// observed for this account must show fresh positive capacity after the
	// 429; one healthy window cannot clear an unknown limit in another.
	recovered := len(observedWindows) > 0
	for _, snapshot := range observedWindows {
		if snapshot.Available > 0 && snapshot.ObservedAt > marker.ObservedAt && snapshot.ObservedAt <= now {
			continue
		}
		if !pairedAbsence(snapshot, marker.ObservedAt) {
			recovered = false
			break
		}
	}
	if recovered {
		return reserve, nil
	}
	return CodexQuotaRouteState{Blocked: true, ResetAt: marker.ResetAt, ObservedAt: marker.ObservedAt, Source: CodexQuotaRouteLimitSource}, nil
}
