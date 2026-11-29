package task

import (
	"testing"

	"github.com/Jeffery-source/agent-runtime/internal/execution"
)

func TestManagerOwnsStoredExecution(t *testing.T) {
	for _, method := range []string{"Complete", "Restore", "Update"} {
		t.Run(method, func(t *testing.T) {
			m := NewManager()
			if _, err := m.Create("t", "agent", "s", "input"); err != nil {
				t.Fatal(err)
			}
			trace := testExecution()
			var err error
			switch method {
			case "Complete":
				if err := m.Start("t"); err != nil {
					t.Fatal(err)
				}
				err = m.Complete("t", "done", trace)
			case "Restore":
				err = m.Restore([]*Task{{ID: "t", Execution: trace}})
			case "Update":
				err = m.Update("t", func(task *Task) { task.Execution = trace })
			}
			if err != nil {
				t.Fatal(err)
			}
			trace.Steps[0].Result = "changed"
			trace.Steps[0].ToolCall.Name = "changed"
			assertStoredTrace(t, m)
		})
	}
}

func TestManagerReturnsIndependentExecutions(t *testing.T) {
	m := NewManager()
	if err := m.Restore([]*Task{{ID: "t", Execution: testExecution()}}); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get("t")
	if err != nil {
		t.Fatal(err)
	}
	got.Execution.Steps[0].Result = "changed through Get"
	listed := m.List()[0]
	listed.Execution.Steps[0].ToolCall.Name = "changed through List"
	assertStoredTrace(t, m)
}

func testExecution() *execution.Execution {
	trace := execution.NewExecution()
	trace.AddStep(execution.Step{
		Type:     execution.StepObservation,
		Result:   "12:00",
		ToolCall: &execution.ToolCallInfo{Name: "get_time"},
	})
	return trace
}

func assertStoredTrace(t *testing.T, m *Manager) {
	t.Helper()
	task, err := m.Get("t")
	if err != nil {
		t.Fatal(err)
	}
	step := task.Execution.Steps[0]
	if step.Result != "12:00" || step.ToolCall.Name != "get_time" {
		t.Fatalf("stored trace changed: result %q, tool %q", step.Result, step.ToolCall.Name)
	}
}
