package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestValidateTelegramWebhook(t *testing.T) {
	body := []byte(`{"update_id":1}`)
	secret := "super-secret"

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	validSig := hex.EncodeToString(mac.Sum(nil))

	if !ValidateTelegramWebhook(body, secret, validSig) {
		t.Fatal("expected valid signature to pass")
	}
	if ValidateTelegramWebhook(body, secret, "bad-sig") {
		t.Fatal("expected invalid signature to fail")
	}
	if !ValidateTelegramWebhook(body, "", "") {
		t.Fatal("expected empty secret to skip validation")
	}
}

func TestExtractMessageThreadID(t *testing.T) {
	if got := extractMessageThreadID([]byte(`{"update_id":1,"message":{"message_id":10,"message_thread_id":42,"text":"hi"}}`)); got != 42 {
		t.Errorf("expected thread ID 42, got %d", got)
	}
	if got := extractMessageThreadID([]byte(`{"update_id":1,"message":{"message_id":10,"text":"hi"}}`)); got != 0 {
		t.Errorf("expected thread ID 0 when absent, got %d", got)
	}
	if got := extractMessageThreadID([]byte(`invalid-json`)); got != 0 {
		t.Errorf("expected thread ID 0 on invalid json, got %d", got)
	}
}
