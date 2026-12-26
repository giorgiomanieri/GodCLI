package chat

import "testing"

func TestRunningTasks(t *testing.T) {
	task := func(status string) map[string]any {
		return map[string]any{"background_tasks": []any{map[string]any{"type": "shell", "status": status}}}
	}
	if !runningTasks(task("running")) || runningTasks(task("completed")) || runningTasks(map[string]any{}) {
		t.Fatal("wrong reading of background_tasks")
	}
}
