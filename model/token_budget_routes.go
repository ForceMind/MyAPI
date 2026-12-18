package model

import (
	"github.com/ForceMind/MyAPI/common"
	"gorm.io/gorm"
)

// Budget routes deliberately exclude credentials and temporary quota/health
// state. A recovering channel must not silently change the budget contract.
func TokenBudgetRoutes(db *gorm.DB, groups []string) ([]Ability, map[int]Channel, error) {
	var abilities []Ability
	if len(groups) == 0 {
		return nil, nil, nil
	}
	if err := db.Where(commonGroupCol+" IN ? AND enabled = ?", groups, true).Find(&abilities).Error; err != nil {
		return nil, nil, err
	}
	ids := make(map[int]bool)
	for _, ability := range abilities {
		ids[ability.ChannelId] = true
	}
	keys := make([]int, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	var channels []Channel
	if err := db.Select("id", "type", "base_url", "models", "model_mapping", "settings", "param_override", "header_override").
		Where("id IN ? AND status = ?", keys, common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
		return nil, nil, err
	}
	result := make(map[int]Channel, len(channels))
	for _, ch := range channels {
		result[ch.Id] = ch
	}
	return abilities, result, nil
}
