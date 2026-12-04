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

func TestExtractUpdateMeta(t *testing.T) {
	meta := extractUpdateMeta([]byte(`{
		"update_id": 1,
		"message": {
			"message_id": 10,
			"message_thread_id": 42,
			"chat": {"id": -100123, "title": "Grup Dev", "type": "supergroup"},
			"reply_to_message": {"forum_topic_created": {"name": "Backend API"}},
			"text": "hi"
		}
	}`))
	if meta.ChatID != -100123 || meta.ChatTitle != "Grup Dev" || meta.ThreadID != 42 || meta.ThreadName != "Backend API" || !meta.IsRealThreadName {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	meta2 := extractUpdateMeta([]byte(`{
		"update_id": 2,
		"my_chat_member": {
			"chat": {"id": -100999, "title": "Grup Baru", "type": "group"}
		}
	}`))
	if meta2.ChatID != -100999 || meta2.ChatTitle != "Grup Baru" || meta2.ChatType != "group" {
		t.Fatalf("unexpected my_chat_member meta: %+v", meta2)
	}
}
