package codexchat_test

import (
	"context"
	"errors"
	"kuldeep/internal/codexchat"
	"os"
	"path/filepath"
	"testing"
)

func TestChatPausesBeforeModelWorkWhenProviderDeniesAllowance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
while IFS= read -r line; do
 case "$line" in
 *'"method":"initialize"'*) echo '{"id":1,"result":{}}' ;;
 *'"method":"account/read"'*) echo '{"id":2,"result":{"account":{"type":"chatgpt","planType":"plus"}}}' ;;
 *'"method":"account/rateLimits/read"'*) echo '{"id":3,"result":{"ordinaryUsageAllowed":false,"rateLimits":{"planType":"plus","credits":{"hasCredits":false,"unlimited":false}}}}' ;;
 *'"method":"thread/start"'*|*'"method":"turn/start"'*) exit 9 ;;
 esac
done`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := (codexchat.Client{Path: path}).Chat(context.Background(), codexchat.Input{Prompt: "Hello"})
	if !errors.Is(err, codexchat.ErrPaused) {
		t.Fatalf("want paused, got %v", err)
	}
}
