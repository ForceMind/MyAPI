package codexmigration

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/ForceMind/MyAPI/common"
)

const (
	receiptSignatureDomain = "myapi-codex-migration-receipt-v1\x00"
	accountBindingDomain   = "myapi-codex-migration-account-v1\x00"
	MaxSignedReceiptBytes  = 32 << 10
)

var ErrInvalidReceipt = errors.New("invalid or untrusted Codex migration receipt")

type ReceiptStatus string

const (
	ReceiptTakenOver    ReceiptStatus = "taken_over"
	ReceiptNotTakenOver ReceiptStatus = "not_taken_over"
	ReceiptUnknown      ReceiptStatus = "unknown"
)

type ReceiptBinding struct {
	SourceInstanceID string
	TargetInstanceID string
	RequestID        string
	PackageID        string
	Fingerprint      string
	CiphertextSHA    string
	IssuedAt         time.Time
	Accounts         map[int]string
}

type ReceiptAccount struct {
	ChannelID      int           `json:"channel_id"`
	AccountBinding string        `json:"account_binding_sha256"`
	Status         ReceiptStatus `json:"state"`
	TargetID       int64         `json:"target_account_id,omitempty"`
	CommittedAt    string        `json:"committed_at,omitempty"`
}

type signedReceiptFile struct {
	Version   int    `json:"version"`
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

type receiptPayload struct {
	SourceInstanceID string           `json:"source_instance_id"`
	TargetInstanceID string           `json:"target_instance_id"`
	RequestID        string           `json:"request_id"`
	PackageID        string           `json:"package_id"`
	Fingerprint      string           `json:"recipient_sha256"`
	CiphertextSHA    string           `json:"ciphertext_sha256"`
	Accounts         []ReceiptAccount `json:"channels"`
}

// AccountReceiptBinding produces an identifier scoped to one batch and channel.
// A receipt can bind the credential identity without displaying it in clear.
func AccountReceiptBinding(packageID string, channelID int, accountID string) string {
	if !isRandomUUID(packageID) || channelID <= 0 || !validText(accountID, 200) {
		return ""
	}
	value := accountBindingDomain + packageID + "\x00" + strconv.Itoa(channelID) + "\x00" + accountID
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// VerifyReceipt authenticates raw target-signed JSON before interpreting it.
// The signer and expected fields must come from trusted source-side state.
// Missing or unknown rows do not authorize releasing any account.
func VerifyReceipt(data []byte, signer ed25519.PublicKey, expected ReceiptBinding) ([]ReceiptAccount, error) {
	if len(data) > MaxSignedReceiptBytes || len(signer) != ed25519.PublicKeySize ||
		len(expected.Accounts) == 0 || len(expected.Accounts) > maxAccounts ||
		!validText(expected.SourceInstanceID, 200) || !validText(expected.TargetInstanceID, 200) ||
		!isRandomUUID(expected.RequestID) || !isRandomUUID(expected.PackageID) || expected.IssuedAt.IsZero() ||
		!receiptSHA(expected.Fingerprint) || !receiptSHA(expected.CiphertextSHA) {
		return nil, ErrInvalidReceipt
	}
	var outer signedReceiptFile
	if common.ValidateUniqueJSONKeys(data) != nil || common.DecodeJsonStrict(bytes.NewReader(data), &outer) != nil || outer.Version != Version {
		return nil, ErrInvalidReceipt
	}
	encoding := base64.RawURLEncoding.Strict()
	payload, err := encoding.DecodeString(outer.Payload)
	if err != nil || encoding.EncodeToString(payload) != outer.Payload {
		return nil, ErrInvalidReceipt
	}
	signature, err := encoding.DecodeString(outer.Signature)
	if err != nil || encoding.EncodeToString(signature) != outer.Signature ||
		!ed25519.Verify(signer, append([]byte(receiptSignatureDomain), payload...), signature) {
		return nil, ErrInvalidReceipt
	}
	var inner receiptPayload
	if common.ValidateUniqueJSONKeys(payload) != nil || common.DecodeJsonStrict(bytes.NewReader(payload), &inner) != nil ||
		inner.SourceInstanceID != expected.SourceInstanceID || inner.TargetInstanceID != expected.TargetInstanceID ||
		inner.RequestID != expected.RequestID || inner.PackageID != expected.PackageID ||
		inner.Fingerprint != expected.Fingerprint || inner.CiphertextSHA != expected.CiphertextSHA ||
		len(inner.Accounts) == 0 || len(inner.Accounts) > len(expected.Accounts) {
		return nil, ErrInvalidReceipt
	}
	seen := make(map[int]bool, len(inner.Accounts))
	for _, account := range inner.Accounts {
		if account.ChannelID <= 0 || seen[account.ChannelID] || !receiptSHA(account.AccountBinding) ||
			account.AccountBinding != expected.Accounts[account.ChannelID] {
			return nil, ErrInvalidReceipt
		}
		seen[account.ChannelID] = true
		switch account.Status {
		case ReceiptTakenOver, ReceiptNotTakenOver:
			stampedAt, ok := parseUTC(account.CommittedAt)
			if !ok || stampedAt.Before(expected.IssuedAt) ||
				(account.Status == ReceiptTakenOver && account.TargetID <= 0) ||
				(account.Status == ReceiptNotTakenOver && account.TargetID != 0) {
				return nil, ErrInvalidReceipt
			}
		case ReceiptUnknown:
			if account.TargetID != 0 || account.CommittedAt != "" {
				return nil, ErrInvalidReceipt
			}
		default:
			return nil, ErrInvalidReceipt
		}
	}
	return inner.Accounts, nil
}

func receiptSHA(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && value == hex.EncodeToString(decoded)
}
