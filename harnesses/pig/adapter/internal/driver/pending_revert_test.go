package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	a2atype "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/kagent-dev/kagent/go/harness/runtime"

	"github.com/MichaelKinsy/pigpen/components/kagent/harness/adapter/internal/config"
	"github.com/MichaelKinsy/pigpen/components/kagent/harness/adapter/internal/journal"
)

type stubTaskStates struct {
	state a2atype.TaskState
	err   error
	asked []string
}

func (s *stubTaskStates) TaskState(_ context.Context, taskID string) (a2atype.TaskState, error) {
	s.asked = append(s.asked, taskID)
	return s.state, s.err
}

type noopToolCaller struct{}
func (noopToolCaller) Call(context.Context, config.PolicyServer, string, map[string]any) (*mcp.CallToolResult, error) {
	return nil, errors.New("unused in restore test")
}

func newRestoreDriver(t *testing.T, tasks TaskStates, logger *slog.Logger) (*Driver, *journal.Store) {
	t.Helper()
	root := t.TempDir()
	adapterDir := filepath.Join(root, "adapter")
	d, err := New(Config{
		Executable:  "/usr/local/bin/pig",
		Workspace:   filepath.Join(root, "workspace"),
		SessionDir:  filepath.Join(root, "sessions"),
		PigHome:     filepath.Join(root, "pig-home"),
		AdapterDir:  adapterDir,
		Compiled:    &config.Compiled{},
		Tools:       noopToolCaller{},
		Tasks:       tasks,
		Logger:      logger,
		Now:         func() time.Time { return time.Unix(1700000000, 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return d, journal.Open(adapterDir)
}

func writeWaitingRecord(t *testing.T, store *journal.Store, taskID, contextID string) {
	t.Helper()
	rec := &journal.Record{
		Version:          journal.Version,
		TaskID:           taskID,
		ContextID:        contextID,
		SessionID:        "sess-1",
		Phase:            journal.Waiting,
		Kind:             journal.KindApproval,
		AssistantEntryID: "entry-1",
		Calls:            []journal.Call{{ID: "call-1", Name: "mcp__srv__probe", Arguments: json.RawMessage(`{"note":"x"}`)}},
		CallID:           "call-1",
		Server:           "srv",
		Tool:             "probe",
		Approval: &runtime.ApprovalRequest{
			ID:     "req-1",
			CallID: "call-1",
			Name:   "mcp__srv__probe",
			Args:   map[string]any{"note": "x"},
			Hint:   "approve probe",
		},
	}
	if err := store.Save(rec); err != nil {
		t.Fatal(err)
	}
}

// Verifies the RevertSession recovery contract: when kagent settled a parked task into any terminal state
// (for example TASK_STATE_FAILED after a crash during continuation), RestorePending cancels the restored
// waiting record so the Actor accepts new work instead of staying wedged.
func TestRestorePendingReleasesTerminalTasksAfterRevert(t *testing.T) {
	for _, state := range []a2atype.TaskState{
		a2atype.TaskStateFailed,
		a2atype.TaskStateCanceled,
		a2atype.TaskStateCompleted,
		a2atype.TaskStateRejected,
	} {
		t.Run(string(state), func(t *testing.T) {
			tasks := &stubTaskStates{state: state}
			d, store := newRestoreDriver(t, tasks, slog.New(slog.DiscardHandler))
			writeWaitingRecord(t, store, "task-revert-1", "ctx-1")

			taskID, ctxID, pending, err := d.RestorePending()
			if err != nil || pending != nil || taskID != "" || ctxID != "" {
				t.Fatalf("RestorePending = (%q, %q, %v, %v), want empty/nil after terminal task %s", taskID, ctxID, pending, err, state)
			}
			if len(tasks.asked) != 1 || tasks.asked[0] != "task-revert-1" {
				t.Fatalf("TaskStore queried with %v, want [task-revert-1]", tasks.asked)
			}
			loaded, err := store.Load()
			if err != nil || loaded == nil || loaded.Phase != journal.Canceled {
				t.Fatalf("journal after release = %+v, %v; want phase canceled", loaded, err)
			}
		})
	}
}

// Verifies that RestorePending keeps a parked task when kagent still holds it open or when the TaskStore
// cannot answer (logging the reason instead of guessing).
func TestRestorePendingKeepsOpenOrUnknownTasks(t *testing.T) {
	cases := map[string]stubTaskStates{
		"input-required": {state: a2atype.TaskStateInputRequired},
		"working":        {state: a2atype.TaskStateWorking},
		"unreachable":    {err: errors.New("controller unavailable")},
		"not-found":      {err: a2atype.ErrTaskNotFound},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tasks := &stubTaskStates{state: tc.state, err: tc.err}
			var logs bytes.Buffer
			d, store := newRestoreDriver(t, tasks, slog.New(slog.NewTextHandler(&logs, nil)))
			writeWaitingRecord(t, store, "task-open-1", "ctx-1")

			taskID, ctxID, pending, err := d.RestorePending()
			if err != nil || pending == nil || taskID != "task-open-1" || ctxID != "ctx-1" {
				t.Fatalf("RestorePending = (%q, %q, %v, %v), want parked task-open-1", taskID, ctxID, pending, err)
			}
			loaded, err := store.Load()
			if err != nil || loaded == nil || loaded.Phase != journal.Waiting {
				t.Fatalf("journal = %+v, %v; want waiting", loaded, err)
			}
			if tc.err != nil && !strings.Contains(logs.String(), "kept the parked task") {
				t.Fatalf("expected explanation in logs, got %q", logs.String())
			}
		})
	}
}
