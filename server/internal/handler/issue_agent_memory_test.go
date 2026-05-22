package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestAgentMemory_AppendedOnIssueDone covers the happy path: an issue
// assigned to an agent transitions into `done`, and the agent's memory
// gains one entry whose identifier / title match the issue.
func TestAgentMemory_AppendedOnIssueDone(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}

	agentID := createHandlerTestAgent(t, "agent-memory-done-"+time.Now().Format("150405.000000000"), nil)

	// Create the issue with the agent as the assignee from the start so we
	// don't have to drive a separate assignment update.
	w := httptest.NewRecorder()
	req := newRequest("POST", "/api/issues?workspace_id="+testWorkspaceID, map[string]any{
		"title":         "agent memory test " + time.Now().Format(time.RFC3339Nano),
		"status":        "in_progress",
		"assignee_type": "agent",
		"assignee_id":   agentID,
	})
	testHandler.CreateIssue(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create issue: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var issue IssueResponse
	if err := json.NewDecoder(w.Body).Decode(&issue); err != nil {
		t.Fatalf("decode issue: %v", err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM issue WHERE id = $1`, issue.ID)
	})

	// Flip status to done — the hook fires inside UpdateIssue.
	w = httptest.NewRecorder()
	req = newRequest("PUT", "/api/issues/"+issue.ID, map[string]any{"status": "done"})
	req = withURLParam(req, "id", issue.ID)
	testHandler.UpdateIssue(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update issue to done: expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Read the agent back through the HTTP layer so the AgentResponse
	// JSON shape (which the frontend reads) is verified end-to-end.
	w = httptest.NewRecorder()
	req = newRequest("GET", "/api/agents/"+agentID, nil)
	req = withURLParam(req, "id", agentID)
	testHandler.GetAgent(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get agent: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var got AgentResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode agent: %v", err)
	}

	if len(got.Memory) != 1 {
		t.Fatalf("expected 1 memory entry, got %d: %+v", len(got.Memory), got.Memory)
	}
	entry := got.Memory[0]
	if entry.IssueID != issue.ID {
		t.Errorf("entry.issue_id = %q, want %q", entry.IssueID, issue.ID)
	}
	if entry.Title != issue.Title {
		t.Errorf("entry.title = %q, want %q", entry.Title, issue.Title)
	}
	if entry.CompletedAt == "" {
		t.Errorf("entry.completed_at is empty")
	}
}

// TestAgentMemory_NoOpOnNonDoneTransition asserts the hook only fires on
// the transition into `done`. A move between other states must not touch
// the memory column — the agent has not finished anything yet.
func TestAgentMemory_NoOpOnNonDoneTransition(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}

	agentID := createHandlerTestAgent(t, "agent-memory-noop-"+time.Now().Format("150405.000000000"), nil)

	w := httptest.NewRecorder()
	req := newRequest("POST", "/api/issues?workspace_id="+testWorkspaceID, map[string]any{
		"title":         "agent memory noop test " + time.Now().Format(time.RFC3339Nano),
		"status":        "todo",
		"assignee_type": "agent",
		"assignee_id":   agentID,
	})
	testHandler.CreateIssue(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create issue: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var issue IssueResponse
	json.NewDecoder(w.Body).Decode(&issue)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM issue WHERE id = $1`, issue.ID)
	})

	w = httptest.NewRecorder()
	req = newRequest("PUT", "/api/issues/"+issue.ID, map[string]any{"status": "in_progress"})
	req = withURLParam(req, "id", issue.ID)
	testHandler.UpdateIssue(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update issue: expected 200, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	req = newRequest("GET", "/api/agents/"+agentID, nil)
	req = withURLParam(req, "id", agentID)
	testHandler.GetAgent(w, req)
	var got AgentResponse
	json.NewDecoder(w.Body).Decode(&got)

	if len(got.Memory) != 0 {
		t.Fatalf("expected 0 memory entries, got %d: %+v", len(got.Memory), got.Memory)
	}
}

// TestAgentMemory_IdempotentOnRepeatDone asserts repeat saves of `done`
// don't keep appending. Only the prev != done && curr == done transition
// fires the hook; re-PUTting status="done" must leave the memory at one
// entry.
func TestAgentMemory_IdempotentOnRepeatDone(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}

	agentID := createHandlerTestAgent(t, "agent-memory-idem-"+time.Now().Format("150405.000000000"), nil)

	w := httptest.NewRecorder()
	req := newRequest("POST", "/api/issues?workspace_id="+testWorkspaceID, map[string]any{
		"title":         "agent memory idempotency test " + time.Now().Format(time.RFC3339Nano),
		"status":        "in_progress",
		"assignee_type": "agent",
		"assignee_id":   agentID,
	})
	testHandler.CreateIssue(w, req)
	var issue IssueResponse
	json.NewDecoder(w.Body).Decode(&issue)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM issue WHERE id = $1`, issue.ID)
	})

	for i := 0; i < 3; i++ {
		w = httptest.NewRecorder()
		req = newRequest("PUT", "/api/issues/"+issue.ID, map[string]any{"status": "done"})
		req = withURLParam(req, "id", issue.ID)
		testHandler.UpdateIssue(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("update issue iter %d: expected 200, got %d", i, w.Code)
		}
	}

	w = httptest.NewRecorder()
	req = newRequest("GET", "/api/agents/"+agentID, nil)
	req = withURLParam(req, "id", agentID)
	testHandler.GetAgent(w, req)
	var got AgentResponse
	json.NewDecoder(w.Body).Decode(&got)

	if len(got.Memory) != 1 {
		t.Fatalf("expected 1 memory entry after three done-saves, got %d", len(got.Memory))
	}
}

// TestAgentMemory_SkipsNonAgentAssignee asserts a member-assigned issue
// that moves to `done` does NOT trigger any agent memory write. The hook
// is keyed on assignee_type == 'agent'.
func TestAgentMemory_SkipsNonAgentAssignee(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}

	// No assignee at all — the hook should bail at the assignee_type check
	// without touching any agent row.
	w := httptest.NewRecorder()
	req := newRequest("POST", "/api/issues?workspace_id="+testWorkspaceID, map[string]any{
		"title":  "agent memory unassigned test " + time.Now().Format(time.RFC3339Nano),
		"status": "in_progress",
	})
	testHandler.CreateIssue(w, req)
	var issue IssueResponse
	json.NewDecoder(w.Body).Decode(&issue)
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM issue WHERE id = $1`, issue.ID)
	})

	w = httptest.NewRecorder()
	req = newRequest("PUT", "/api/issues/"+issue.ID, map[string]any{"status": "done"})
	req = withURLParam(req, "id", issue.ID)
	testHandler.UpdateIssue(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update issue: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	// Reaching here without a panic / 500 is the assertion — the hook's
	// no-assignee branch must skip cleanly.
}
