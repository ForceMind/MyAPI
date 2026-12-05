package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/ForceMind/MyAPI/common"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/relaykit/dto"
)

// deriveCodexChatCacheIdentity is deliberately independent of channel IDs and
// credentials. Only the stable account ID enters the caller-supplied namespace.
// A history append cannot change the initial instruction/user prefix.
func deriveCodexChatCacheIdentity(request *dto.GeneralOpenAIRequest, userID, tokenID int, accountID, session string) (string, string) {
	if userID <= 0 || tokenID <= 0 || strings.TrimSpace(accountID) == "" {
		return "", ""
	}
	input, ok := relaycommon.CodexChatSessionInput(request, session)
	if !ok {
		return "", ""
	}
	seed := struct {
		Version   string `json:"version"`
		UserID    int    `json:"user_id"`
		TokenID   int    `json:"token_id"`
		AccountID string `json:"account_id"`
		relaycommon.CodexChatSessionSeed
	}{
		Version: "myapi-codex-chat-v1", UserID: userID, TokenID: tokenID,
		AccountID: strings.TrimSpace(accountID), CodexChatSessionSeed: input,
	}
	encoded, err := common.Marshal(seed)
	if err != nil {
		return "", ""
	}
	// Canonical hashing also sorts object members in raw function schemas and
	// multimodal content. Oversized/invalid optional identity seeds are skipped;
	// they never cause the generation request to fail or expose input in errors.
	digest, err := common.CanonicalJSONObjectDigest(encoded)
	if err != nil {
		return "", ""
	}
	key := input.ExplicitKey
	if key == "" {
		key = "myapi-codex-" + hex.EncodeToString(digest[:])
	}
	sessionDigest := sha256.Sum256(append([]byte("myapi-codex-session-v1:"), digest[:]...))
	return key, hex.EncodeToString(sessionDigest[:])
}
