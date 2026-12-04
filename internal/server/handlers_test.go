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
