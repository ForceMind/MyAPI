package service

import (
	"context"
	"errors"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/model"
)

// Called after releasing the credential gate. A log failure must never replay
// the upstream exchange or change its outcome.
func recordCodexRefresh(ctx context.Context, channelID int, source string, key *CodexOAuthKey, reused, attempted bool, err error) {
	if model.LOG_DB == nil {
		return
	}
	event := model.CodexRefreshEvent{Source: source, Result: "failed"}
	var persistence *CodexCredentialPersistenceError
	switch {
	case err == nil && key != nil:
		event.Result = "success"
		if reused {
			event.Result = "reused"
		}
		if expires, parseErr := time.Parse(time.RFC3339, key.Expired); parseErr == nil {
			event.Expires = expires.Unix()
		}
	case errors.As(err, &persistence):
		event.Reason = "persistence"
	case attempted && errors.Is(err, context.DeadlineExceeded):
		event.Reason = "timeout"
	case attempted:
		event.Reason = "upstream"
	default:
		event.Reason = "unavailable"
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if writeErr := model.RecordCodexRefresh(logCtx, model.LOG_DB, channelID, event); writeErr != nil {
		common.SysError("could not save Codex refresh history")
	}
}
