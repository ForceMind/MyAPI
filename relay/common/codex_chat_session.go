package common

import "github.com/ForceMind/MyAPI/relaykit/dto"

// CodexChatSessionSeed describes the explicit or stable part of a Chat session.
// Routing can use it before an upstream account is selected.
type CodexChatSessionSeed struct {
	ExplicitKey  string                `json:"explicit_key,omitempty"`
	Session      string                `json:"session,omitempty"`
	Model        string                `json:"model,omitempty"`
	Instructions []dto.Message         `json:"instructions,omitempty"`
	Tools        []dto.ToolCallRequest `json:"tools,omitempty"`
	Functions    any                   `json:"functions,omitempty"`
	FirstUser    *dto.Message          `json:"first_user,omitempty"`
}

// CodexChatSessionInput ignores history appended after the first user message.
func CodexChatSessionInput(request *dto.GeneralOpenAIRequest, session string) (CodexChatSessionSeed, bool) {
	if request == nil {
		return CodexChatSessionSeed{}, false
	}
	if request.PromptCacheKey != "" {
		return CodexChatSessionSeed{ExplicitKey: request.PromptCacheKey}, true
	}
	if session != "" {
		return CodexChatSessionSeed{Session: session}, true
	}
	if request.Model == "" {
		return CodexChatSessionSeed{}, false
	}
	seed := CodexChatSessionSeed{Model: request.Model, Tools: request.Tools}
	if len(request.Functions) > 0 {
		seed.Functions = request.Functions
	}
	for i := range request.Messages {
		message := &request.Messages[i]
		switch message.Role {
		case "user":
			seed.FirstUser = message
			return seed, true
		case "system", "developer":
			seed.Instructions = append(seed.Instructions, *message)
		}
	}
	return CodexChatSessionSeed{}, false
}
