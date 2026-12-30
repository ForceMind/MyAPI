package common

import "github.com/gin-gonic/gin"

// Selection evidence is deliberately independent of account/session identifiers.
// Shares are probabilities at the time of selection, never billing multipliers.
type ChannelCandidate struct {
	ChannelID int     `json:"channel_id"`
	Name      string  `json:"name,omitempty"`
	Priority  int64   `json:"priority"`
	Weight    uint    `json:"weight"`
	Share     float64 `json:"share"`
	Reason    string  `json:"reason"`
}

type ChannelDecision struct {
	ChannelID  int                `json:"channel_id"`
	Name       string             `json:"name,omitempty"`
	Group      string             `json:"group"`
	Kind       string             `json:"kind"`
	Candidates []ChannelCandidate `json:"candidates,omitempty"`
	Truncated  bool               `json:"truncated,omitempty"`
}

const channelDecisionKey = "relay_channel_decision"

func RecordChannelDecision(c *gin.Context, decision *ChannelDecision) {
	c.Set(channelDecisionKey, decision)
}
