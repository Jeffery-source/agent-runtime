package memory

import (
	"path/filepath"
	"testing"

	"github.com/Jeffery-source/agent-runtime/internal/message"
)

func TestMemoryOwnsToolArguments(t *testing.T) {
	file, err := NewFileStore(filepath.Join(t.TempDir(), "messages.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, store := range map[string]Memory{"in-memory": NewInMemory(), "file": file} {
		t.Run(name, func(t *testing.T) {
			args := []byte("{}")
			msg := message.Message{ToolCalls: []message.ToolCall{{Arguments: args}}}
			if err := store.Save(t.Context(), "s", msg); err != nil {
				t.Fatal(err)
			}
			args[0] = 'x'
			first, err := store.Get(t.Context(), "s")
			if err != nil {
				t.Fatal(err)
			}
			first[0].ToolCalls[0].Arguments[1] = 'y'
			got, err := store.Get(t.Context(), "s")
			if err != nil {
				t.Fatal(err)
			}
			if arg := string(got[0].ToolCalls[0].Arguments); arg != "{}" {
				t.Fatalf("stored arguments = %q, want {}", arg)
			}
		})
	}
}
