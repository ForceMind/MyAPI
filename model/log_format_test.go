package model

import (
	"encoding/json"
	"testing"

	"github.com/ForceMind/MyAPI/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettlementDisplayOnStoredConsumeLog(t *testing.T) {
	db := useLogDedupTestDB(t)
	const raw = `{"admin_info":{"billing_settlement":{"state":"applied","event_key":"private","actual_quota":42},"id":9007199254740993},"audit_info":{"actor":2}}`
	row := Log{UserId: 1, Type: LogTypeConsume, CreatedAt: 101, RequestId: "settlement-display", Quota: 42, Other: raw}
	require.NoError(t, CreateLog(db, &row))

	admin, _, err := GetAllLogs(0, 0, 0, "", "", "", 0, 10, 0, "", "", "", "")
	require.NoError(t, err)
	require.Len(t, admin, 1)
	assert.Contains(t, admin[0].Other, `"settlement_status":"applied"`)
	assert.Contains(t, admin[0].Other, `"event_key":"private"`)
	assert.Contains(t, admin[0].Other, "9007199254740993")

	personal, _, err := GetUserLogs(1, 0, 0, 0, "", "", 0, 10, "", "", "", "")
	require.NoError(t, err)
	require.Len(t, personal, 1)
	assert.JSONEq(t, `{"settlement_status":"applied"}`, personal[0].Other)

	var stored Log
	require.NoError(t, db.Where("request_id = ?", row.RequestId).First(&stored).Error)
	assert.Equal(t, raw, stored.Other)
	assert.Equal(t, 42, stored.Quota)
}

func TestSettlementDisplayRequiresRecordedState(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"review wins", `{"settlement_status":"pending_review","admin_info":{"billing_settlement":{"state":"applied"}}}`, `{"settlement_status":"pending_review"}`},
		{"pending", `{"admin_info":{"billing_settlement":{"state":"applied_readback_pending"}}}`, `{"settlement_status":"pending"}`},
		{"manual", `{"admin_info":{"billing_settlement":{"state":"manual"}}}`, `{"settlement_status":"manual"}`},
		{"unknown", `{"admin_info":{"billing_settlement":{"state":"unsupported"}}}`, `{}`},
		{"missing", `{"http_status":200}`, `{"http_status":200}`},
		{"invalid", `{"admin_info":{"billing_settlement":{"state":true}}}`, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &Log{Type: LogTypeConsume, Quota: 42, Other: tc.raw}
			admin := formatLogOther(row, true)
			var view map[string]json.RawMessage
			require.NoError(t, common.UnmarshalJsonStr(admin, &view))
			delete(view, "admin_info")
			visible, err := common.Marshal(view)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(visible))
			assert.JSONEq(t, tc.want, formatLogOther(row, false))
		})
	}
}

// TestFormatUserLogsStripsQuotaSaturation verifies the admin-only quota
// saturation marker (nested under other.admin_info) is removed for non-admin
// log views, since formatUserLogs strips the whole admin_info object.
func TestFormatUserLogsStripsQuotaSaturation(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 0.004,
		"admin_info": map[string]interface{}{
			"quota_saturation": map[string]interface{}{
				"op":      "QuotaFromDecimal",
				"kind":    "overflow",
				"clamped": common.MaxQuota,
			},
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	_, hasAdminInfo := parsed["admin_info"]
	require.False(t, hasAdminInfo, "admin_info (and nested quota_saturation) must be stripped for non-admin views")
	// Non-admin billing fields remain visible.
	require.Contains(t, parsed, "model_price")
}
