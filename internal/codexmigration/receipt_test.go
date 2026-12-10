package codexmigration

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func signedReceiptFixture(t *testing.T, private ed25519.PrivateKey, claims receiptPayload) []byte {
	t.Helper()
	raw, err := common.Marshal(claims)
	require.NoError(t, err)
	signature := ed25519.Sign(private, append([]byte(receiptSignatureDomain), raw...))
	encoded, err := common.Marshal(signedReceiptFile{
		Version: 1, Payload: base64.RawURLEncoding.EncodeToString(raw),
		Signature: base64.RawURLEncoding.EncodeToString(signature),
	})
	require.NoError(t, err)
	return encoded
}

func TestVerifyReceiptBindsTerminalResultToSourceBatchAndAccount(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	untrusted, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	issued := time.Date(2026, 12, 9, 20, 15, 0, 0, time.UTC)
	binding := ReceiptBinding{
		SourceInstanceID: "synthetic-source", TargetInstanceID: "synthetic-target",
		RequestID: testRequestID, PackageID: testPackageID,
		Fingerprint: strings.Repeat("a", 64), CiphertextSHA: strings.Repeat("b", 64), IssuedAt: issued,
		Accounts: map[int]string{
			1: AccountReceiptBinding(testPackageID, 1, "fixture-codex-1"),
			2: AccountReceiptBinding(testPackageID, 2, "fixture-codex-2"),
		},
	}
	terminal := receiptPayload{
		SourceInstanceID: binding.SourceInstanceID, TargetInstanceID: binding.TargetInstanceID,
		RequestID: binding.RequestID, PackageID: binding.PackageID,
		Fingerprint: binding.Fingerprint, CiphertextSHA: binding.CiphertextSHA,
		Accounts: []ReceiptAccount{
			{ChannelID: 1, AccountBinding: binding.Accounts[1], Status: ReceiptTakenOver, TargetID: 50, CommittedAt: "2026-12-09T20:20:00Z"},
			{ChannelID: 2, AccountBinding: binding.Accounts[2], Status: ReceiptNotTakenOver, CommittedAt: "2026-12-09T20:20:00Z"},
		},
	}
	proof := signedReceiptFixture(t, private, terminal)
	accounts, err := VerifyReceipt(proof, public, binding)
	require.NoError(t, err)
	assert.Equal(t, terminal.Accounts, accounts)
	_, err = VerifyReceipt(proof, untrusted, binding)
	require.ErrorIs(t, err, ErrInvalidReceipt)

	var outer signedReceiptFile
	require.NoError(t, common.Unmarshal(proof, &outer))
	raw, err := base64.RawURLEncoding.DecodeString(outer.Payload)
	require.NoError(t, err)
	replaced := strings.Replace(string(raw), "taken_over", "not_taken_over", 1)
	require.NotEqual(t, string(raw), replaced)
	outer.Payload = base64.RawURLEncoding.EncodeToString([]byte(replaced))
	tampered, err := common.Marshal(outer)
	require.NoError(t, err)
	_, err = VerifyReceipt(tampered, public, binding)
	require.ErrorIs(t, err, ErrInvalidReceipt)

	for _, change := range []struct {
		name   string
		mutate func(*receiptPayload)
	}{
		{"different origin", func(p *receiptPayload) { p.SourceInstanceID = "other-source" }},
		{"different target", func(p *receiptPayload) { p.TargetInstanceID = "other-target" }},
		{"wrong request", func(p *receiptPayload) { p.RequestID = testPackageID }},
		{"wrong package", func(p *receiptPayload) { p.PackageID = testRequestID }},
		{"wrong fingerprint", func(p *receiptPayload) { p.Fingerprint = strings.Repeat("2", 64) }},
		{"wrong digest", func(p *receiptPayload) { p.CiphertextSHA = strings.Repeat("3", 64) }},
		{"different account", func(p *receiptPayload) { p.Accounts[0].AccountBinding = binding.Accounts[2] }},
		{"duplicate channel", func(p *receiptPayload) { p.Accounts[1] = p.Accounts[0] }},
		{"old outcome", func(p *receiptPayload) { p.Accounts[0].CommittedAt = "2026-12-09T19:00:00Z" }},
		{"nonterminal outcome claims a target", func(p *receiptPayload) { p.Accounts[0].Status = ReceiptUnknown }},
		{"sealed outcome claims a target", func(p *receiptPayload) { p.Accounts[1].TargetID = 51 }},
	} {
		t.Run(change.name, func(t *testing.T) {
			claims := terminal
			claims.Accounts = append([]ReceiptAccount(nil), terminal.Accounts...)
			change.mutate(&claims)
			_, err := VerifyReceipt(signedReceiptFixture(t, private, claims), public, binding)
			require.ErrorIs(t, err, ErrInvalidReceipt)
		})
	}
	unknown := terminal
	unknown.Accounts = []ReceiptAccount{{ChannelID: 1, AccountBinding: binding.Accounts[1], Status: ReceiptUnknown}}
	rows, err := VerifyReceipt(signedReceiptFixture(t, private, unknown), public, binding)
	require.NoError(t, err)
	assert.Equal(t, unknown.Accounts, rows)
}
