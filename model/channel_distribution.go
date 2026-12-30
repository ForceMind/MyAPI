package model

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"

	"github.com/ForceMind/MyAPI/common"
	"gorm.io/gorm"
)

type ChannelAllocation struct {
	ChannelID int     `json:"channel_id"`
	Name      string  `json:"name,omitempty"`
	Weighted  int     `json:"weighted"`
	Reused    int     `json:"reused"`
	Switched  int     `json:"switched"`
	Specified int     `json:"specified"`
	Expected  float64 `json:"expected"`
}

type ChannelDistribution struct {
	Channels   []*ChannelAllocation `json:"channels"`
	Unrecorded int                  `json:"unrecorded"`
	Other      int                  `json:"other"`
}

var ErrDistributionRange = errors.New("distribution query exceeds the record limit")

// Read the same canonical call records as usage statistics. Full content logs
// mirror these decisions and are never an additional source of traffic.
func GetChannelDistribution(ctx context.Context, db *gorm.DB, group, name string, start, end int64) (ChannelDistribution, error) {
	result := ChannelDistribution{Channels: []*ChannelAllocation{}}
	if db == nil || group == "" || name == "" || start <= 0 || end < start || end-start > 7*86400 {
		return result, gorm.ErrInvalidData
	}
	const limit = 10000
	rows, err := deduplicatedLogs(db).WithContext(ctx).
		Select("logs.request_id, logs.channel_id, logs.other").
		Where("logs.created_at BETWEEN ? AND ?", start, end).
		Where("logs.type IN ?", []int{LogTypeConsume, LogTypeError}).
		Where("logs.model_name = ? AND logs."+logGroupColumnForDB(db)+" = ?", name, group).
		Limit(limit + 1).Rows()
	if err != nil {
		return result, err
	}
	defer rows.Close()
	allocations := make(map[int]*ChannelAllocation)
	renamed := make(map[int]bool)
	byChannel := func(id int, label string) *ChannelAllocation {
		if allocations[id] == nil {
			allocations[id] = &ChannelAllocation{ChannelID: id}
		}
		if label != "" && !renamed[id] {
			if previous := allocations[id].Name; previous != "" && previous != label {
				// A channel can have multiple historical names within the interval.
				renamed[id] = true
				label = ""
			}
			allocations[id].Name = label
		}
		return allocations[id]
	}
	type dispatch struct {
		request string
		channel int
	}
	seen := make(map[dispatch]bool)
	missing := make(map[dispatch]bool)
	draws := 0
	for n := 0; rows.Next(); n++ {
		if n == limit {
			return ChannelDistribution{}, ErrDistributionRange
		}
		var request, other sql.NullString
		var channel sql.NullInt64
		if err := rows.Scan(&request, &channel, &other); err != nil {
			return ChannelDistribution{}, err
		}
		var record struct {
			Admin struct {
				Audit common.ModelAudit `json:"model_audit"`
			} `json:"admin_info"`
		}
		key := dispatch{request.String, int(channel.Int64)}
		if key.request == "" {
			result.Unrecorded++
			continue
		}
		if seen[key] {
			continue
		}
		if common.UnmarshalJsonStr(other.String, &record) != nil {
			missing[key] = true
			continue
		}
		d := record.Admin.Audit.Route
		if d == nil || d.ChannelID <= 0 || d.ChannelID != key.channel || d.Group != group {
			missing[key] = true
			continue
		}
		switch d.Kind {
		case "weighted":
			if !completeChannelDraw(d) {
				missing[key] = true
				continue
			}
			draws++
			byChannel(d.ChannelID, d.Name).Weighted++
			for _, v := range d.Candidates {
				byChannel(v.ChannelID, v.Name).Expected += v.Share
			}
		case "specified":
			byChannel(d.ChannelID, d.Name).Specified++
		case "reused":
			byChannel(d.ChannelID, d.Name).Reused++
		case "switched":
			byChannel(d.ChannelID, d.Name).Switched++
		case "retry":
			result.Other++
		default:
			missing[key] = true
			continue
		}
		seen[key] = true
		delete(missing, key)
	}
	if err := rows.Err(); err != nil {
		return ChannelDistribution{}, err
	}
	result.Unrecorded += len(missing)
	for _, item := range allocations {
		if draws > 0 {
			item.Expected /= float64(draws)
		}
		result.Channels = append(result.Channels, item)
	}
	sort.Slice(result.Channels, func(i, j int) bool {
		a, b := result.Channels[i], result.Channels[j]
		if a.Weighted != b.Weighted {
			return a.Weighted > b.Weighted
		}
		return a.ChannelID < b.ChannelID
	})
	return result, nil
}

func completeChannelDraw(d *common.ChannelDecision) bool {
	if d.Truncated {
		return false
	}
	seen := make(map[int]bool)
	total := 0.0
	for _, v := range d.Candidates {
		if v.ChannelID <= 0 || seen[v.ChannelID] || v.Share < 0 || v.Share > 1 ||
			(v.Reason == "selected") != (v.ChannelID == d.ChannelID) ||
			(v.Share > 0) != (v.Reason == "selected" || v.Reason == "not_drawn") {
			return false
		}
		seen[v.ChannelID] = true
		total += v.Share
	}
	return seen[d.ChannelID] && math.Abs(total-1) < 1e-9
}
