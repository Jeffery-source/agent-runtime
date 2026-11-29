package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Jeffery-source/agent-runtime/internal/task"
)

func TestOpenTaskStore(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := task.NewManager()
	if store, err := openTaskStore("", manager); store != nil || err != nil {
		t.Fatalf("disabled persistence opened the working-directory snapshot: %v, %v", store, err)
	}
	if store, err := openTaskStore(dir, manager); err == nil || store != nil {
		t.Fatalf("corrupt snapshot returned %v, %v", store, err)
	}
	source := task.NewManager()
	if _, err := source.Create("existing", "agent", "session", "input"); err != nil {
		t.Fatal(err)
	}
	if err := task.NewFileStore(filepath.Join(dir, "tasks.json")).Save(source.List()); err != nil {
		t.Fatal(err)
	}
	store, err := openTaskStore(dir, manager)
	if err != nil || store == nil {
		t.Fatalf("open valid snapshot: %v, %v", store, err)
	}
	if _, err := manager.Get("existing"); err != nil {
		t.Fatalf("restore existing task: %v", err)
	}
}
