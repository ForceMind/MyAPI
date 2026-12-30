package model

import (
	"context"

	"github.com/ForceMind/MyAPI/common"
	"gorm.io/gorm"
)

const codexRefreshLog = "codex_credential_refresh"

// Only opaque classifications and timestamps are admitted, including when
// reading historical rows. Never store a token, identity or upstream text.
type CodexRefreshEvent struct {
	ID      int    `json:"id,omitempty"`
	Time    int64  `json:"time"`
	Source  string `json:"source"`
	Result  string `json:"result"`
	Reason  string `json:"reason,omitempty"`
	Expires int64  `json:"expires,omitempty"`
}

func (event CodexRefreshEvent) valid() bool {
	switch event.Source {
	case "scheduled", "manual", "on_demand":
	default:
		return false
	}
	switch event.Result {
	case "success", "reused":
		return event.Reason == ""
	case "failed":
		switch event.Reason {
		case "timeout", "persistence", "upstream", "unavailable":
			return event.Expires == 0
		}
	}
	return false
}

func RecordCodexRefresh(ctx context.Context, db *gorm.DB, channelID int, event CodexRefreshEvent) error {
	if db == nil || channelID <= 0 || !event.valid() {
		return gorm.ErrInvalidData
	}
	metadata, err := common.Marshal(map[string]any{"admin_info": map[string]any{"codex_refresh": event}})
	if err != nil {
		return err
	}
	return CreateLog(db.WithContext(ctx), &Log{
		Type: LogTypeSystem, Content: codexRefreshLog, ChannelId: channelID,
		CreatedAt: common.GetTimestamp(), Other: string(metadata),
	})
}

// Recent history is scoped to one channel. Filters in the UI operate only on
// this bounded window, with an explicit indication when older records exist.
func ListCodexRefreshHistory(ctx context.Context, db *gorm.DB, channelID int) ([]CodexRefreshEvent, bool, error) {
	if db == nil || channelID <= 0 {
		return nil, false, gorm.ErrInvalidData
	}
	const limit = 100
	var rows []Log
	err := db.WithContext(ctx).Model(&Log{}).Select("id", "created_at", "other").
		Where("channel_id = ? AND type = ? AND content = ?", channelID, LogTypeSystem, codexRefreshLog).
		Order("created_at DESC, id DESC").Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	events := make([]CodexRefreshEvent, 0, len(rows))
	for _, row := range rows {
		var metadata struct {
			Admin struct {
				Event CodexRefreshEvent `json:"codex_refresh"`
			} `json:"admin_info"`
		}
		if common.UnmarshalJsonStr(row.Other, &metadata) != nil || !metadata.Admin.Event.valid() {
			continue
		}
		event := metadata.Admin.Event
		event.ID = row.Id
		event.Time = row.CreatedAt
		events = append(events, event)
	}
	return events, more, nil
}
