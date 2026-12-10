package codexmigration

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/ForceMind/MyAPI/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testRequestID = "1270deaf-5ced-43c2-850c-4d0345cd27ba"
	testPackageID = "e22a110b-fcac-4a7b-81ea-81d3ea00eb0b"
)

func testReceiverFile(t *testing.T) (*age.X25519Identity, receiverFile, time.Time) {
	t.Helper()

	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	identity, err := age.GenerateX25519Identity()
	require.NoError(t, err)
	publicKey := identity.Recipient().String()
	return identity, receiverFile{
		Version: 1, RequestID: testRequestID, Recipient: publicKey,
		Fingerprint: fmt.Sprintf("%x", sha256.Sum256([]byte(publicKey))),
		ExpiresAt:   now.Add(time.Hour).Format(time.RFC3339),
	}, now
}

func TestParseReceiverRejectsInvalidOrUnconfirmedTarget(t *testing.T) {
	_, file, now := testReceiverFile(t)
	encoded, err := common.Marshal(file)
	require.NoError(t, err)
	fingerprint := file.Fingerprint

	altered, err := age.GenerateX25519Identity()
	require.NoError(t, err)
	otherKey := altered.Recipient().String()
	otherFingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(otherKey)))
	swapped := strings.NewReplacer(file.Recipient, otherKey, fingerprint, otherFingerprint).Replace(string(encoded))

	for _, tc := range []struct {
		name        string
		file        string
		fingerprint string
		want        error
	}{
		{"file not independently confirmed", string(encoded), "", ErrFingerprint},
		{"self-consistent substituted recipient", swapped, fingerprint, ErrFingerprint},
		{"false embedded fingerprint", strings.Replace(string(encoded), fingerprint, otherFingerprint, 1), fingerprint, ErrFingerprint},
		{"duplicate key", strings.Replace(string(encoded), "\"version\":1", "\"version\":2,\"version\":1", 1), fingerprint, ErrReceiverFile},
		{"unknown version", strings.Replace(string(encoded), "\"version\":1", "\"version\":2", 1), fingerprint, ErrReceiverFile},
		{"wrong field case", strings.Replace(string(encoded), "\"recipient\":", "\"Recipient\":", 1), fingerprint, ErrReceiverFile},
		{"unknown field", "{\"unexpected\":1," + string(encoded[1:]), fingerprint, ErrReceiverFile},
		{"trailing value", string(encoded) + " {}", fingerprint, ErrReceiverFile},
		{"noncanonical key", strings.Replace(string(encoded), file.Recipient, strings.ToUpper(file.Recipient), 1), fingerprint, ErrReceiverFile},
		{"non-UTC timestamp", strings.Replace(string(encoded), file.ExpiresAt, "2026-12-09T18:00:00+02:00", 1), fingerprint, ErrReceiverFile},
		{"expired at boundary", strings.Replace(string(encoded), file.ExpiresAt, now.Format(time.RFC3339), 1), fingerprint, ErrExpired},
		{"over size limit", string(encoded) + strings.Repeat(" ", MaxReceiverFileBytes), fingerprint, ErrReceiverFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseReceiver([]byte(tc.file), tc.fingerprint, now)
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestEncryptedBundleV1HasExactTargetContract(t *testing.T) {
	identity, file, now := testReceiverFile(t)
	raw, err := common.Marshal(file)
	require.NoError(t, err)
	receiver, err := ParseReceiver(raw, file.Fingerprint, now)
	require.NoError(t, err)
	expiresAt := now.Add(25 * time.Minute)
	tokenExpiry := now.Add(24 * time.Hour).Format(time.RFC3339)
	snapshot := AccountSnapshot{
		ChannelID: 2, ChannelName: "合成渠道",
		Credentials: Credentials{
			AccessToken: "synthetic-access", RefreshToken: "synthetic-refresh",
			ChatGPTAccountID: "synthetic-account", ClientID: "synthetic-client",
			ExpiresAt: tokenExpiry, ModelMapping: map[string]string{"example": "example-model"},
		},
	}

	result, err := EncryptBundle(receiver, "synthetic-source", testPackageID, now, expiresAt, []AccountSnapshot{snapshot})
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("%x", sha256.Sum256(result.Ciphertext)), result.SHA256)
	assert.True(t, bytes.HasPrefix(result.Ciphertext, []byte("age-encryption.org/v1\n")))
	assert.False(t, bytes.Contains(result.Ciphertext, []byte(snapshot.Credentials.AccessToken)))
	assert.False(t, bytes.Contains(result.Ciphertext, []byte(snapshot.Credentials.RefreshToken)))
	reader, err := age.Decrypt(bytes.NewReader(result.Ciphertext), identity)
	require.NoError(t, err)
	plaintext, err := io.ReadAll(reader)
	require.NoError(t, err)
	want := fmt.Sprintf(`{
		"version":1,"source_instance_id":"synthetic-source","request_id":%q,"recipient_sha256":%q,
		"package_id":%q,"issued_at":"2026-12-09T15:00:00Z","expires_at":"2026-12-09T15:25:00Z",
		"accounts":[{
			"channel_id":2,"channel_name":"合成渠道","platform":"openai","type":"oauth",
			"credentials":{"access_token":"synthetic-access","refresh_token":"synthetic-refresh",
				"chatgpt_account_id":"synthetic-account","client_id":"synthetic-client",
				"expires_at":%q,"model_mapping":{"example":"example-model"}}
		}]
	}`, testRequestID, file.Fingerprint, testPackageID, tokenExpiry)
	assert.JSONEq(t, want, string(plaintext))

	wrongIdentity, err := age.GenerateX25519Identity()
	require.NoError(t, err)
	_, err = age.Decrypt(bytes.NewReader(result.Ciphertext), wrongIdentity)
	require.Error(t, err)
	corrupted := bytes.Clone(result.Ciphertext)
	corrupted[len(corrupted)-1] ^= 1
	reader, err = age.Decrypt(bytes.NewReader(corrupted), identity)
	require.NoError(t, err)
	_, err = io.ReadAll(reader)
	require.Error(t, err)

	other := snapshot
	other.ChannelID = 1
	_, err = EncryptBundle(receiver, "synthetic-source", testPackageID, now, expiresAt, []AccountSnapshot{snapshot, other})
	require.ErrorIs(t, err, ErrInvalidBundle)

	other.Credentials.ChatGPTAccountID = "different-synthetic-account"
	other.ChannelID = snapshot.ChannelID
	_, err = EncryptBundle(receiver, "synthetic-source", testPackageID, now, expiresAt, []AccountSnapshot{snapshot, other})
	require.ErrorIs(t, err, ErrInvalidBundle)

	_, err = EncryptBundle(receiver, "synthetic-source", testPackageID, now, now.Add(2*time.Hour), []AccountSnapshot{snapshot})
	require.ErrorIs(t, err, ErrInvalidBundle)

	missingMapping := snapshot
	missingMapping.Credentials.ModelMapping = nil
	_, err = EncryptBundle(receiver, "synthetic-source", testPackageID, now, expiresAt, []AccountSnapshot{missingMapping})
	require.ErrorIs(t, err, ErrInvalidBundle)

	snapshot.Credentials.ExpiresAt = now.Format(time.RFC3339)
	_, err = EncryptBundle(receiver, "synthetic-source", testPackageID, now, expiresAt, []AccountSnapshot{snapshot})
	require.ErrorIs(t, err, ErrInvalidBundle)
}
