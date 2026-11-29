package skill

import "testing"

func TestRegistryIsolatesSkillConfiguration(t *testing.T) {
	r := NewRegistry()
	input := &Skill{ID: "s", Instructions: "check", Tools: []string{"lookup"}}
	if err := r.Register(input); err != nil {
		t.Fatal(err)
	}
	input.Instructions, input.Tools[0] = "changed", "other"
	got, ok := r.Get("s")
	if !ok || got.Instructions != "check" || got.Tools[0] != "lookup" {
		t.Fatalf("registered skill changed with input: %+v", got)
	}
	got.Instructions, got.Tools[0] = "changed", "other"
	listed := r.List()[0]
	if listed.Instructions != "check" || listed.Tools[0] != "lookup" {
		t.Fatalf("registered skill changed through Get: %+v", listed)
	}
	listed.Instructions, listed.Tools[0] = "changed", "other"
	got, ok = r.Get("s")
	if !ok || got.Instructions != "check" || got.Tools[0] != "lookup" {
		t.Fatalf("registered skill changed through List: %+v", got)
	}
}
