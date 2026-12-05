package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func (d *Database) RetentionPreviewReceipt(ctx context.Context, actor AdminActor, policy RetentionPolicy, at time.Time) (string, error) {
	key, err := cleanupPreviewKey(ctx, databaseRows{d})
	if err != nil {
		return "", err
	}
	timestamp := strconv.FormatInt(at.UnixMicro(), 10)
	return timestamp + "." + hex.EncodeToString(signPreview(key, actor, policy, timestamp)), nil
}

func cleanupPreviewKey(ctx context.Context, q rowQuerier) (string, error) {
	var key string
	err := q.QueryRowContext(ctx, "SELECT preview_key FROM cleanup_schedule WHERE id=1").Scan(&key)
	if err == nil && len(key) < 64 {
		err = ErrAdminConflict
	}
	return key, err
}

func signPreview(key string, actor AdminActor, policy RetentionPolicy, timestamp string) []byte {
	data, _ := json.Marshal([]any{actor.ID, actor.Name, policy.Key, policy.Version, policy.Hours, timestamp})
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(data)
	return mac.Sum(nil)
}

func verifyPreviewReceipt(ctx context.Context, q rowQuerier, actor AdminActor, policy RetentionPolicy, receipt string, now time.Time) (time.Time, error) {
	invalid := fmt.Errorf("%w Preview the effective retention policy before queueing cleanup.", ErrAdminInvalid)
	timestamp, signature, ok := strings.Cut(receipt, ".")
	if !ok || len(signature) != 64 {
		return time.Time{}, invalid
	}
	micros, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return time.Time{}, invalid
	}
	issued := time.UnixMicro(micros).UTC()
	if age := now.Sub(issued); age < -time.Minute || age > 15*time.Minute {
		return time.Time{}, invalid
	}
	decoded, err := hex.DecodeString(signature)
	if err != nil {
		return time.Time{}, invalid
	}
	key, err := cleanupPreviewKey(ctx, q)
	if err != nil {
		return time.Time{}, err
	}
	if !hmac.Equal(decoded, signPreview(key, actor, policy, timestamp)) {
		return time.Time{}, invalid
	}
	return issued, nil
}
