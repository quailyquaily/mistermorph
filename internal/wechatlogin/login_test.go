package wechatlogin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveRefusesToWriteThePlainTokenWithoutAKeyring(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	err := Save(context.Background(), configPath, nil, Result{BotToken: "T", BotID: "b"})
	if !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatal("the config was written")
	}
}
