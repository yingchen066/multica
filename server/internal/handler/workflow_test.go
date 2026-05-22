package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestValidateDAG covers the cycle detector used to gate every CreateWorkflow
// and UpdateWorkflow that includes a graph payload. The detector runs Kahn's
// algorithm — if not every node is dequeued after the topological pass, the
// remaining set is part of a cycle.
func TestValidateDAG(t *testing.T) {
	t.Run("linear chain is acyclic", func(t *testing.T) {
		err := validateDAG([]string{"a", "b", "c"},
			[]string{"a", "b"},
			[]string{"b", "c"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("diamond is acyclic", func(t *testing.T) {
		// a→b, a→c, b→d, c→d  — classic diamond.
		err := validateDAG([]string{"a", "b", "c", "d"},
			[]string{"a", "a", "b", "c"},
			[]string{"b", "c", "d", "d"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("two-node cycle is rejected", func(t *testing.T) {
		err := validateDAG([]string{"a", "b"},
			[]string{"a", "b"},
			[]string{"b", "a"})
		if err == nil {
			t.Fatal("expected cycle error, got nil")
		}
	})

	t.Run("three-node cycle is rejected", func(t *testing.T) {
		// a→b→c→a
		err := validateDAG([]string{"a", "b", "c"},
			[]string{"a", "b", "c"},
			[]string{"b", "c", "a"})
		if err == nil {
			t.Fatal("expected cycle error, got nil")
		}
	})

	t.Run("edge to unknown node is rejected", func(t *testing.T) {
		err := validateDAG([]string{"a", "b"},
			[]string{"a"},
			[]string{"ghost"})
		if err == nil {
			t.Fatal("expected unknown-node error, got nil")
		}
	})

	t.Run("isolated nodes are fine", func(t *testing.T) {
		err := validateDAG([]string{"a", "b", "c"}, nil, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// TestValidateNodeKey covers the node-key regex that gates user input. Keys
// must be lowercase, 1-32 chars, alphanumeric with optional '-' or '_'.
func TestValidateNodeKey(t *testing.T) {
	cases := []struct {
		in    string
		ok    bool
		label string
	}{
		{"review", true, "simple"},
		{"in-review", true, "with dash"},
		{"code_review", true, "with underscore"},
		{"REVIEW", true, "uppercase normalized"},
		{"a", true, "single char"},
		{"", false, "empty rejected"},
		{"   ", false, "whitespace-only rejected"},
		{"-bad", false, "leading dash rejected"},
		{"bad-", false, "trailing dash rejected"},
		{"abc def", false, "space rejected"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			_, err := validateNodeKey(c.in)
			if c.ok && err != nil {
				t.Fatalf("expected ok, got error: %v", err)
			}
			if !c.ok && err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

// TestWorkflowCRUD exercises end-to-end create → bind → transition → unbind.
// Skipped automatically if the DB isn't reachable (TestMain handles that).
func TestWorkflowCRUD(t *testing.T) {
	if testHandler == nil {
		t.Skip("DB not available")
	}

	// Create a workflow with three linear nodes: backlog → review → done.
	w := httptest.NewRecorder()
	req := newRequest("POST", "/api/workflows", map[string]any{
		"name": "Engineering",
		"nodes": []map[string]any{
			{"key": "backlog", "name": "Backlog", "color": "#9ca3af", "node_type": "start"},
			{"key": "review", "name": "Code Review", "color": "#3b82f6", "node_type": "task"},
			{"key": "done", "name": "Done", "color": "#10b981", "node_type": "end"},
		},
		"edges": []map[string]any{
			{"from": "backlog", "to": "review"},
			{"from": "review", "to": "done"},
		},
		"entry_node_key": "backlog",
	})
	testHandler.CreateWorkflow(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("CreateWorkflow: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var wf WorkflowResponse
	if err := json.NewDecoder(w.Body).Decode(&wf); err != nil {
		t.Fatalf("decode workflow: %v", err)
	}
	if len(wf.Nodes) != 3 || len(wf.Edges) != 2 {
		t.Fatalf("expected 3 nodes / 2 edges, got %d / %d", len(wf.Nodes), len(wf.Edges))
	}
	if wf.EntryNodeID == nil {
		t.Fatal("expected entry_node_id to be set")
	}
	workflowID := wf.ID

	// Find the node IDs by key for later transitions.
	var backlogID, reviewID, doneID string
	for _, n := range wf.Nodes {
		switch n.Key {
		case "backlog":
			backlogID = n.ID
		case "review":
			reviewID = n.ID
		case "done":
			doneID = n.ID
		}
	}
	_ = backlogID

	t.Cleanup(func() {
		w := httptest.NewRecorder()
		req := newRequest("DELETE", "/api/workflows/"+workflowID, nil)
		req = withURLParam(req, "id", workflowID)
		testHandler.DeleteWorkflow(w, req)
	})

	// Reject cycle on create.
	w = httptest.NewRecorder()
	req = newRequest("POST", "/api/workflows", map[string]any{
		"name": "Cyclic",
		"nodes": []map[string]any{
			{"key": "a", "name": "A", "color": "#000000", "node_type": "task"},
			{"key": "b", "name": "B", "color": "#000000", "node_type": "task"},
		},
		"edges": []map[string]any{
			{"from": "a", "to": "b"},
			{"from": "b", "to": "a"},
		},
	})
	testHandler.CreateWorkflow(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("cycle create: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// Create a host issue.
	w = httptest.NewRecorder()
	req = newRequest("POST", "/api/issues", map[string]any{"title": "Test Workflow Issue"})
	testHandler.CreateIssue(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("CreateIssue: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var issue IssueResponse
	json.NewDecoder(w.Body).Decode(&issue)

	t.Cleanup(func() {
		w := httptest.NewRecorder()
		req := newRequest("DELETE", "/api/issues/"+issue.ID, nil)
		req = withURLParam(req, "id", issue.ID)
		testHandler.DeleteIssue(w, req)
	})

	// Bind to workflow.
	w = httptest.NewRecorder()
	req = newRequest("POST", "/api/issues/"+issue.ID+"/workflow", map[string]any{
		"workflow_id": workflowID,
	})
	req = withURLParam(req, "id", issue.ID)
	testHandler.BindIssueWorkflow(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("BindIssueWorkflow: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var summary IssueWorkflowSummary
	json.NewDecoder(w.Body).Decode(&summary)
	if summary.CurrentNode == nil || summary.CurrentNode.Key != "backlog" {
		t.Fatalf("expected to land on backlog, got %+v", summary.CurrentNode)
	}
	if len(summary.AllowedNext) != 1 || summary.AllowedNext[0].Key != "review" {
		t.Fatalf("expected one allowed next (review), got %+v", summary.AllowedNext)
	}

	// Reject illegal transition (backlog → done has no edge).
	w = httptest.NewRecorder()
	req = newRequest("PATCH", "/api/issues/"+issue.ID+"/workflow/node", map[string]any{
		"to_node_id": doneID,
	})
	req = withURLParam(req, "id", issue.ID)
	testHandler.TransitionIssueWorkflowNode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("illegal transition: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// Legal transition backlog → review.
	w = httptest.NewRecorder()
	req = newRequest("PATCH", "/api/issues/"+issue.ID+"/workflow/node", map[string]any{
		"to_node_id": reviewID,
	})
	req = withURLParam(req, "id", issue.ID)
	testHandler.TransitionIssueWorkflowNode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("legal transition: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	json.NewDecoder(w.Body).Decode(&summary)
	if summary.CurrentNode == nil || summary.CurrentNode.Key != "review" {
		t.Fatalf("expected to land on review, got %+v", summary.CurrentNode)
	}

	// Verify the mirror label is attached to the issue.
	w = httptest.NewRecorder()
	req = newRequest("GET", "/api/issues/"+issue.ID+"/labels", nil)
	req = withURLParam(req, "id", issue.ID)
	testHandler.ListLabelsForIssue(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ListLabelsForIssue: expected 200, got %d", w.Code)
	}
	var labelsResp struct {
		Labels []LabelResponse `json:"labels"`
	}
	json.NewDecoder(w.Body).Decode(&labelsResp)
	foundMirror := false
	for _, l := range labelsResp.Labels {
		// Mirror label uses prefix "▸ " + node name.
		if l.Name == "▸ Code Review" {
			foundMirror = true
		}
	}
	if !foundMirror {
		t.Fatalf("expected mirror label attached, got %+v", labelsResp.Labels)
	}

	// Transition to terminal node.
	w = httptest.NewRecorder()
	req = newRequest("PATCH", "/api/issues/"+issue.ID+"/workflow/node", map[string]any{
		"to_node_id": doneID,
	})
	req = withURLParam(req, "id", issue.ID)
	testHandler.TransitionIssueWorkflowNode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("review → done: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	json.NewDecoder(w.Body).Decode(&summary)
	if !summary.IsTerminal {
		t.Fatal("expected is_terminal=true on 'done' node")
	}

	// Unbind.
	w = httptest.NewRecorder()
	req = newRequest("DELETE", "/api/issues/"+issue.ID+"/workflow", nil)
	req = withURLParam(req, "id", issue.ID)
	testHandler.UnbindIssueWorkflow(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("UnbindIssueWorkflow: expected 204, got %d", w.Code)
	}
}

// TestSystemLabelRejection ensures that mirror labels can't be edited or
// attached via the user-facing label endpoints. This protects the invariant
// that workflow position lives at exactly one source of truth.
func TestSystemLabelRejection(t *testing.T) {
	if testHandler == nil {
		t.Skip("DB not available")
	}

	// Create a one-node workflow so we get a mirror label.
	w := httptest.NewRecorder()
	req := newRequest("POST", "/api/workflows", map[string]any{
		"name": "SystemLabelTest",
		"nodes": []map[string]any{
			{"key": "only", "name": "Only Node", "color": "#3b82f6", "node_type": "task"},
		},
		"edges":          []map[string]any{},
		"entry_node_key": "only",
	})
	testHandler.CreateWorkflow(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("CreateWorkflow: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var wf WorkflowResponse
	json.NewDecoder(w.Body).Decode(&wf)
	workflowID := wf.ID
	t.Cleanup(func() {
		w := httptest.NewRecorder()
		req := newRequest("DELETE", "/api/workflows/"+workflowID, nil)
		req = withURLParam(req, "id", workflowID)
		testHandler.DeleteWorkflow(w, req)
	})

	// Find the mirror label id.
	w = httptest.NewRecorder()
	req = newRequest("GET", "/api/labels", nil)
	testHandler.ListLabels(w, req)
	var listResp struct {
		Labels []LabelResponse `json:"labels"`
	}
	json.NewDecoder(w.Body).Decode(&listResp)
	var mirrorID string
	for _, l := range listResp.Labels {
		if l.Name == "▸ Only Node" {
			mirrorID = l.ID
			break
		}
	}
	if mirrorID == "" {
		t.Fatal("mirror label not found in ListLabels")
	}

	// Attempt UPDATE → 403.
	w = httptest.NewRecorder()
	req = newRequest("PUT", "/api/labels/"+mirrorID, map[string]any{"name": "Stolen"})
	req = withURLParam(req, "id", mirrorID)
	testHandler.UpdateLabel(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("system label UPDATE: expected 403, got %d: %s", w.Code, w.Body.String())
	}

	// Attempt DELETE → 403.
	w = httptest.NewRecorder()
	req = newRequest("DELETE", "/api/labels/"+mirrorID, nil)
	req = withURLParam(req, "id", mirrorID)
	testHandler.DeleteLabel(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("system label DELETE: expected 403, got %d: %s", w.Code, w.Body.String())
	}
}
