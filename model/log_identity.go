package model

import (
	"github.com/ForceMind/MyAPI/common"
	"gorm.io/gorm"
)

// LogIdentityFilter identifies saved requests independently of mutable Key names.
// UserID is mandatory for self-service callers; zero retains the admin scope.
type LogIdentityFilter struct {
	TokenID, UserID              int
	RequestID, UpstreamRequestID string
	ModelConsistency             string
}

func applyLogIdentityFilter(query *gorm.DB, filters []LogIdentityFilter) (*gorm.DB, error) {
	if len(filters) == 0 {
		return query, nil
	}
	if len(filters) != 1 || filters[0].TokenID < 0 || filters[0].UserID < 0 {
		return nil, gorm.ErrInvalidData
	}
	filter := filters[0]
	if status := filter.ModelConsistency; status != "" {
		if filter.UserID != 0 || !common.ValidModelConsistency(status) {
			return nil, gorm.ErrInvalidData
		}
		// As with LogResultFailed, use the compact JSON marker on all log
		// stores, including ClickHouse. Missing history is never a match.
		marker := `"model_consistency":`
		if status != "unrecorded" {
			marker += `"` + status + `"`
		}
		condition, pattern, err := buildLogLikeCondition("COALESCE(logs.other, '')", "%"+marker+"%")
		if err != nil {
			return nil, err
		}
		if status == "unrecorded" {
			condition = "NOT (" + condition + ")"
		}
		query = query.Where(condition, pattern)
	}
	if filter.TokenID > 0 {
		query = query.Where("logs.token_id = ?", filter.TokenID)
	}
	if filter.UserID > 0 {
		query = query.Where("logs.user_id = ?", filter.UserID)
	}
	if filter.RequestID != "" {
		query = query.Where("logs.request_id = ?", filter.RequestID)
	}
	if filter.UpstreamRequestID != "" {
		query = query.Where("logs.upstream_request_id = ?", filter.UpstreamRequestID)
	}
	return query, nil
}
