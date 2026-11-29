package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Jeffery-source/agent-runtime/internal/message"
)

func TestFileStoreRetryAfterSaveFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	// A directory at the destination prevents the atomic rename.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	msg := message.Message{Role: message.RoleUser, Content: "retry me"}
	if err := store.Save(ctx, "s1", msg); err == nil {
		t.Fatal("expected save to fail")
	}
	got, err := store.Get(ctx, "s1")
	if err != nil || len(got) != 0 {
		t.Fatalf("history after failed save = %v, %v; want empty history", got, err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, "s1", msg); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err = reopened.Get(ctx, "s1")
	if err != nil || len(got) != 1 || got[0].Content != msg.Content {
		t.Fatalf("history after retry = %v, %v; want the message once", got, err)
	}
}

func TestFileStoreCanAppendToNullHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.json")
	if err := os.WriteFile(path, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), "s1", message.Message{Role: message.RoleUser, Content: "first"}); err != nil {
		t.Fatal(err)
	}
}

// TestFileStorePersistIsAtomic 验证消息落盘采用原子写：
// 不残留 .tmp，且重新打开后可完整恢复全部消息。
func TestFileStorePersistIsAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "messages.json")

	store, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if err := store.Save(ctx, "s1", message.Message{
			Role:    message.RoleUser,
			Content: "你好",
		}); err != nil {
			t.Fatalf("save #%d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}

	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf(
				"atomic save should not leave temp file, got %q",
				e.Name(),
			)
		}
	}

	reopened, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}

	got, err := reopened.Get(ctx, "s1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	if len(got) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(got))
	}
}
