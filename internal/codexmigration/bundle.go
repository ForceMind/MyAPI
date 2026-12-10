package codexmigration

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/ForceMind/MyAPI/common"
	"github.com/google/uuid"
)

const (
	Version              = 1
	MaxReceiverFileBytes = 4 << 10
	maxPlaintextBytes    = 1 << 20
	maxAccounts          = 3
)

var (
	ErrReceiverFile  = errors.New("invalid migration receiver file")
	ErrFingerprint   = errors.New("migration recipient fingerprint mismatch")
	ErrExpired       = errors.New("migration receiver request expired")
	ErrInvalidBundle = errors.New("invalid migration bundle")
	ErrEncryption    = errors.New("migration encryption failed")
)

// Receiver is a validated public key request from the target. Build it using
// ParseReceiver and supply the fingerprint displayed by the target separately.
type Receiver struct {
	requestID   string
	fingerprint string
	expiresAt   time.Time
	recipient   *age.X25519Recipient
}

func (r Receiver) RequestID() string { return r.requestID }

func (r Receiver) ExpiresAt() time.Time { return r.expiresAt }

type receiverFile struct {
	Version     int    `json:"version"`
	RequestID   string `json:"request_id"`
	Recipient   string `json:"recipient"`
	Fingerprint string `json:"recipient_sha256"`
	ExpiresAt   string `json:"expires_at"`
}

// ParseReceiver accepts only the v1 public request file and binds it to the
// independently confirmed fingerprint. Error values never contain input.
func ParseReceiver(data []byte, confirmedFingerprint string, now time.Time) (Receiver, error) {
	if len(data) > MaxReceiverFileBytes || !utf8.Valid(data) || common.ValidateUniqueJSONKeys(data) != nil {
		return Receiver{}, ErrReceiverFile
	}
	var fields map[string]json.RawMessage
	if common.Unmarshal(data, &fields) != nil || len(fields) != 5 ||
		fields["version"] == nil || fields["request_id"] == nil || fields["recipient"] == nil ||
		fields["recipient_sha256"] == nil || fields["expires_at"] == nil {
		return Receiver{}, ErrReceiverFile
	}
	var file receiverFile
	if common.Unmarshal(data, &file) != nil || file.Version != Version || !isRandomUUID(file.RequestID) {
		return Receiver{}, ErrReceiverFile
	}
	expiresAt, ok := parseUTC(file.ExpiresAt)
	if !ok {
		return Receiver{}, ErrReceiverFile
	}
	if !expiresAt.After(now) {
		return Receiver{}, ErrExpired
	}
	recipient, err := age.ParseX25519Recipient(file.Recipient)
	if err != nil || recipient.String() != file.Recipient {
		return Receiver{}, ErrReceiverFile
	}
	fingerprint := digest([]byte(file.Recipient))
	if file.Fingerprint != fingerprint || confirmedFingerprint != fingerprint {
		return Receiver{}, ErrFingerprint
	}
	return Receiver{
		requestID:   file.RequestID,
		fingerprint: fingerprint,
		expiresAt:   expiresAt,
		recipient:   recipient,
	}, nil
}

type Credentials struct {
	AccessToken      string            `json:"access_token"`
	RefreshToken     string            `json:"refresh_token"`
	ChatGPTAccountID string            `json:"chatgpt_account_id"`
	ExpiresAt        string            `json:"expires_at"`
	ClientID         string            `json:"client_id"`
	ModelMapping     map[string]string `json:"model_mapping"`
}

// AccountSnapshot must be populated from a verified, quiescent source
// account. This package validates the file shape, not OAuth ownership.
type AccountSnapshot struct {
	ChannelID   int
	ChannelName string
	Credentials Credentials
}

type bundleAccount struct {
	ChannelID   int         `json:"channel_id"`
	ChannelName string      `json:"channel_name"`
	Platform    string      `json:"platform"`
	Type        string      `json:"type"`
	Credentials Credentials `json:"credentials"`
}

type bundle struct {
	Version          int             `json:"version"`
	SourceInstanceID string          `json:"source_instance_id"`
	RequestID        string          `json:"request_id"`
	Fingerprint      string          `json:"recipient_sha256"`
	PackageID        string          `json:"package_id"`
	IssuedAt         string          `json:"issued_at"`
	ExpiresAt        string          `json:"expires_at"`
	Accounts         []bundleAccount `json:"accounts"`
}

type EncryptedBundle struct {
	Ciphertext []byte
	SHA256     string
}

// EncryptBundle creates a standard binary age file. Callers must retain the
// original ciphertext for repeated downloads of the same package ID.
func EncryptBundle(receiver Receiver, sourceInstanceID, packageID string, issuedAt, expiresAt time.Time, snapshots []AccountSnapshot) (EncryptedBundle, error) {
	issuedAt = issuedAt.UTC().Truncate(time.Second)
	expiresAt = expiresAt.UTC().Truncate(time.Second)
	if receiver.recipient == nil || !validText(sourceInstanceID, 200) || !isRandomUUID(packageID) ||
		issuedAt.IsZero() || !expiresAt.After(issuedAt) || expiresAt.After(receiver.expiresAt) ||
		len(snapshots) == 0 || len(snapshots) > maxAccounts {
		return EncryptedBundle{}, ErrInvalidBundle
	}

	channels := make(map[int]bool, len(snapshots))
	identities := make(map[string]bool, len(snapshots))
	accounts := make([]bundleAccount, 0, len(snapshots))
	for _, snapshot := range snapshots {
		c := snapshot.Credentials
		tokenExpiry, ok := parseUTC(c.ExpiresAt)
		if snapshot.ChannelID <= 0 || channels[snapshot.ChannelID] || identities[c.ChatGPTAccountID] ||
			!validText(snapshot.ChannelName, 512) || !validText(c.ChatGPTAccountID, 200) ||
			!validText(c.AccessToken, 32<<10) || !validText(c.RefreshToken, 32<<10) ||
			!validText(c.ClientID, 256) || !ok || tokenExpiry.Before(expiresAt) ||
			len(c.ModelMapping) > 256 {
			return EncryptedBundle{}, ErrInvalidBundle
		}
		for source, target := range c.ModelMapping {
			if !validText(source, 256) || !validText(target, 256) {
				return EncryptedBundle{}, ErrInvalidBundle
			}
		}
		if c.ModelMapping == nil {
			c.ModelMapping = map[string]string{}
		}
		channels[snapshot.ChannelID] = true
		identities[c.ChatGPTAccountID] = true
		accounts = append(accounts, bundleAccount{
			ChannelID: snapshot.ChannelID, ChannelName: snapshot.ChannelName,
			Platform: "openai", Type: "oauth", Credentials: c,
		})
	}

	plaintext, err := common.Marshal(bundle{
		Version: Version, SourceInstanceID: sourceInstanceID, RequestID: receiver.requestID,
		Fingerprint: receiver.fingerprint, PackageID: packageID,
		IssuedAt: issuedAt.Format(time.RFC3339), ExpiresAt: expiresAt.Format(time.RFC3339),
		Accounts: accounts,
	})
	defer clear(plaintext)
	if err != nil || len(plaintext) > maxPlaintextBytes {
		return EncryptedBundle{}, ErrInvalidBundle
	}

	var ciphertext bytes.Buffer
	writer, err := age.Encrypt(&ciphertext, receiver.recipient)
	if err != nil {
		return EncryptedBundle{}, ErrEncryption
	}
	if _, err := writer.Write(plaintext); err != nil {
		return EncryptedBundle{}, ErrEncryption
	}
	if err := writer.Close(); err != nil {
		return EncryptedBundle{}, ErrEncryption
	}
	return EncryptedBundle{Ciphertext: ciphertext.Bytes(), SHA256: digest(ciphertext.Bytes())}, nil
}

func isRandomUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.Version() == 4 && id.Variant() == uuid.RFC4122 && value == id.String()
}

func parseUTC(value string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return parsed, err == nil && strings.HasSuffix(value, "Z") && !strings.Contains(value, ",")
}

func digest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func validText(value string, maxBytes int) bool {
	return len(value) > 0 && len(value) <= maxBytes && utf8.ValidString(value) &&
		strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}
