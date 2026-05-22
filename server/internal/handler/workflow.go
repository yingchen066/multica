// Workflow / DAG handlers.
//
// Lifecycle:
//   - CreateWorkflow: workflow + nodes + edges in one payload, transactional,
//     application-level DAG validation (Kahn's algorithm) + mirror-label
//     creation per node.
//   - UpdateWorkflow: same payload shape; recomputes nodes/edges/mirror labels.
//   - BindIssueWorkflow: attach an issue to a workflow's entry node.
//   - TransitionIssueWorkflowNode: move along a DAG edge (validated).
//   - UnbindIssueWorkflow: detach issue from workflow.
//
// Mirror labels:
//   - Each workflow_node has a 1:1 label in issue_label (is_system=true,
//     workflow_node_id=node.id). The label is the visual carrier of "current
//     node" — it appears in board groupings, filters, and chips the same way
//     a user label does, but cannot be attached/detached or renamed via the
//     user label API (see system-label guard in label.go).
//   - On node create/update we upsert the label. On node delete the label is
//     cascade-deleted via FK (workflow_node ON DELETE CASCADE).

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/logger"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// ---------------------------------------------------------------------------
// Response types
// ---------------------------------------------------------------------------

type WorkflowResponse struct {
	ID          string                 `json:"id"`
	WorkspaceID string                 `json:"workspace_id"`
	Name        string                 `json:"name"`
	Description *string                `json:"description"`
	EntryNodeID *string                `json:"entry_node_id"`
	IsActive    bool                   `json:"is_active"`
	CreatedAt   string                 `json:"created_at"`
	UpdatedAt   string                 `json:"updated_at"`
	Nodes       []WorkflowNodeResponse `json:"nodes"`
	Edges       []WorkflowEdgeResponse `json:"edges"`
}

type WorkflowNodeResponse struct {
	ID         string         `json:"id"`
	WorkflowID string         `json:"workflow_id"`
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Color      string         `json:"color"`
	NodeType   string         `json:"node_type"`
	Config     map[string]any `json:"config"`
	PositionX  int32          `json:"position_x"`
	PositionY  int32          `json:"position_y"`
	CreatedAt  string         `json:"created_at"`
	UpdatedAt  string         `json:"updated_at"`
}

type WorkflowEdgeResponse struct {
	ID         string `json:"id"`
	WorkflowID string `json:"workflow_id"`
	FromNodeID string `json:"from_node_id"`
	ToNodeID   string `json:"to_node_id"`
	CreatedAt  string `json:"created_at"`
}

type WorkflowTransitionResponse struct {
	ID         string  `json:"id"`
	IssueID    string  `json:"issue_id"`
	WorkflowID string  `json:"workflow_id"`
	FromNodeID *string `json:"from_node_id"`
	ToNodeID   *string `json:"to_node_id"`
	ActorType  string  `json:"actor_type"`
	ActorID    *string `json:"actor_id"`
	Reason     *string `json:"reason"`
	CreatedAt  string  `json:"created_at"`
}

type WorkflowAutoBindResponse struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	WorkflowID  string `json:"workflow_id"`
	Kind        string `json:"kind"`
	TargetID    string `json:"target_id"`
	CreatedAt   string `json:"created_at"`
}

// ---------------------------------------------------------------------------
// Request types
// ---------------------------------------------------------------------------

type workflowNodeInput struct {
	// ID is optional on update — present means "update existing node", absent
	// means "create new node". On create, all nodes have empty ID.
	ID        string         `json:"id"`
	Key       string         `json:"key"`
	Name      string         `json:"name"`
	Color     string         `json:"color"`
	NodeType  string         `json:"node_type"`
	Config    map[string]any `json:"config"`
	PositionX int32          `json:"position_x"`
	PositionY int32          `json:"position_y"`
}

type workflowEdgeInput struct {
	// from/to use the same identifier scheme as nodes: client-supplied UUIDs
	// for existing nodes, or the node's "key" prefixed with "@" for newly
	// created nodes (so an edge can reference a node created in the same
	// payload before the server has assigned its UUID).
	From string `json:"from"`
	To   string `json:"to"`
}

type CreateWorkflowRequest struct {
	Name        string              `json:"name"`
	Description *string             `json:"description"`
	IsActive    *bool               `json:"is_active"`
	Nodes       []workflowNodeInput `json:"nodes"`
	Edges       []workflowEdgeInput `json:"edges"`
	// EntryNodeKey points at the workflow's start node by its key (not UUID),
	// since on create the UUIDs don't exist yet client-side.
	EntryNodeKey string `json:"entry_node_key"`
}

type UpdateWorkflowRequest struct {
	Name         *string             `json:"name"`
	Description  *string             `json:"description"`
	IsActive     *bool               `json:"is_active"`
	Nodes        []workflowNodeInput `json:"nodes"`
	Edges        []workflowEdgeInput `json:"edges"`
	EntryNodeKey *string             `json:"entry_node_key"`
}

type BindIssueWorkflowRequest struct {
	WorkflowID string  `json:"workflow_id"`
	NodeID     *string `json:"node_id"` // optional override; defaults to entry node
	Reason     *string `json:"reason"`
}

type TransitionIssueWorkflowRequest struct {
	ToNodeID string  `json:"to_node_id"`
	Reason   *string `json:"reason"`
}

type CreateAutoBindRuleRequest struct {
	WorkflowID string `json:"workflow_id"`
	Kind       string `json:"kind"`      // "project" | "label"
	TargetID   string `json:"target_id"` // project id or label id
}

// ---------------------------------------------------------------------------
// Validation
// ---------------------------------------------------------------------------

const (
	maxWorkflowNameLen = 64
	maxNodeKeyLen      = 32
	maxNodeNameLen     = 32
)

var nodeKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,30}[a-z0-9]$|^[a-z0-9]$`)

func validateWorkflowName(raw string) (string, error) {
	n := strings.TrimSpace(raw)
	if n == "" {
		return "", errors.New("name is required")
	}
	if len(n) > maxWorkflowNameLen {
		return "", fmt.Errorf("name must be %d characters or fewer", maxWorkflowNameLen)
	}
	return n, nil
}

func validateNodeKey(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	if k == "" {
		return "", errors.New("node key is required")
	}
	k = strings.ToLower(k)
	if !nodeKeyRE.MatchString(k) {
		return "", errors.New("node key must be lowercase alphanumeric with - or _ (1-32 chars)")
	}
	return k, nil
}

func validateNodeType(t string) (string, error) {
	switch t {
	case "start", "task", "end":
		return t, nil
	case "":
		return "task", nil
	default:
		return "", errors.New("node_type must be 'start', 'task', or 'end'")
	}
}

// ---------------------------------------------------------------------------
// Response helpers
// ---------------------------------------------------------------------------

func workflowToResponse(w db.Workflow, nodes []db.WorkflowNode, edges []db.WorkflowEdge) WorkflowResponse {
	resp := WorkflowResponse{
		ID:          uuidToString(w.ID),
		WorkspaceID: uuidToString(w.WorkspaceID),
		Name:        w.Name,
		Description: textToPtr(w.Description),
		EntryNodeID: uuidToPtr(w.EntryNodeID),
		IsActive:    w.IsActive,
		CreatedAt:   timestampToString(w.CreatedAt),
		UpdatedAt:   timestampToString(w.UpdatedAt),
		Nodes:       make([]WorkflowNodeResponse, len(nodes)),
		Edges:       make([]WorkflowEdgeResponse, len(edges)),
	}
	for i, n := range nodes {
		resp.Nodes[i] = nodeToResponse(n)
	}
	for i, e := range edges {
		resp.Edges[i] = edgeToResponse(e)
	}
	return resp
}

func nodeToResponse(n db.WorkflowNode) WorkflowNodeResponse {
	cfg := map[string]any{}
	if len(n.Config) > 0 {
		_ = json.Unmarshal(n.Config, &cfg)
	}
	return WorkflowNodeResponse{
		ID:         uuidToString(n.ID),
		WorkflowID: uuidToString(n.WorkflowID),
		Key:        n.Key,
		Name:       n.Name,
		Color:      n.Color,
		NodeType:   n.NodeType,
		Config:     cfg,
		PositionX:  n.PositionX,
		PositionY:  n.PositionY,
		CreatedAt:  timestampToString(n.CreatedAt),
		UpdatedAt:  timestampToString(n.UpdatedAt),
	}
}

func edgeToResponse(e db.WorkflowEdge) WorkflowEdgeResponse {
	return WorkflowEdgeResponse{
		ID:         uuidToString(e.ID),
		WorkflowID: uuidToString(e.WorkflowID),
		FromNodeID: uuidToString(e.FromNodeID),
		ToNodeID:   uuidToString(e.ToNodeID),
		CreatedAt:  timestampToString(e.CreatedAt),
	}
}

func transitionToResponse(t db.WorkflowTransition) WorkflowTransitionResponse {
	return WorkflowTransitionResponse{
		ID:         uuidToString(t.ID),
		IssueID:    uuidToString(t.IssueID),
		WorkflowID: uuidToString(t.WorkflowID),
		FromNodeID: uuidToPtr(t.FromNodeID),
		ToNodeID:   uuidToPtr(t.ToNodeID),
		ActorType:  t.ActorType,
		ActorID:    uuidToPtr(t.ActorID),
		Reason:     textToPtr(t.Reason),
		CreatedAt:  timestampToString(t.CreatedAt),
	}
}

func autoBindToResponse(r db.WorkflowAutoBind) WorkflowAutoBindResponse {
	return WorkflowAutoBindResponse{
		ID:          uuidToString(r.ID),
		WorkspaceID: uuidToString(r.WorkspaceID),
		WorkflowID:  uuidToString(r.WorkflowID),
		Kind:        r.Kind,
		TargetID:    uuidToString(r.TargetID),
		CreatedAt:   timestampToString(r.CreatedAt),
	}
}

// ---------------------------------------------------------------------------
// DAG validation — Kahn's algorithm (topological sort).
// ---------------------------------------------------------------------------

// validateDAG checks that the nodes + edges form a DAG (no cycles). nodeKeys is
// the set of valid keys; edgeFroms/edgeTos are the per-edge key references.
// Returns nil if the graph is acyclic.
func validateDAG(nodeKeys []string, edgeFroms, edgeTos []string) error {
	if len(edgeFroms) != len(edgeTos) {
		return errors.New("internal: edge from/to mismatch")
	}
	keySet := make(map[string]struct{}, len(nodeKeys))
	for _, k := range nodeKeys {
		keySet[k] = struct{}{}
	}
	indeg := make(map[string]int, len(nodeKeys))
	adj := make(map[string][]string, len(nodeKeys))
	for _, k := range nodeKeys {
		indeg[k] = 0
	}
	for i, from := range edgeFroms {
		to := edgeTos[i]
		if _, ok := keySet[from]; !ok {
			return fmt.Errorf("edge references unknown node %q", from)
		}
		if _, ok := keySet[to]; !ok {
			return fmt.Errorf("edge references unknown node %q", to)
		}
		adj[from] = append(adj[from], to)
		indeg[to]++
	}
	queue := make([]string, 0, len(nodeKeys))
	for _, k := range nodeKeys {
		if indeg[k] == 0 {
			queue = append(queue, k)
		}
	}
	visited := 0
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		visited++
		for _, next := range adj[k] {
			indeg[next]--
			if indeg[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	if visited != len(nodeKeys) {
		return errors.New("workflow contains a cycle")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Handlers — workflow CRUD
// ---------------------------------------------------------------------------

func (h *Handler) ListWorkflows(w http.ResponseWriter, r *http.Request) {
	workspaceID := h.resolveWorkspaceID(r)
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	workflows, err := h.Queries.ListWorkflows(r.Context(), wsUUID)
	if err != nil {
		slog.Warn("ListWorkflows failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to list workflows")
		return
	}
	// Return shallow rows (no nodes/edges). Detail endpoint loads the full DAG.
	out := make([]WorkflowResponse, len(workflows))
	for i, wf := range workflows {
		out[i] = workflowToResponse(wf, nil, nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": out, "total": len(out)})
}

func (h *Handler) GetWorkflow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	workspaceID := h.resolveWorkspaceID(r)
	idUUID, ok := parseUUIDOrBadRequest(w, id, "workflow id")
	if !ok {
		return
	}
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	wf, err := h.Queries.GetWorkflow(r.Context(), db.GetWorkflowParams{ID: idUUID, WorkspaceID: wsUUID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		slog.Warn("GetWorkflow failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to get workflow")
		return
	}
	nodes, err := h.Queries.ListWorkflowNodes(r.Context(), db.ListWorkflowNodesParams{
		WorkflowID:  idUUID,
		WorkspaceID: wsUUID,
	})
	if err != nil {
		slog.Warn("ListWorkflowNodes failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to load workflow nodes")
		return
	}
	edges, err := h.Queries.ListWorkflowEdges(r.Context(), db.ListWorkflowEdgesParams{
		WorkflowID:  idUUID,
		WorkspaceID: wsUUID,
	})
	if err != nil {
		slog.Warn("ListWorkflowEdges failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to load workflow edges")
		return
	}
	writeJSON(w, http.StatusOK, workflowToResponse(wf, nodes, edges))
}

func (h *Handler) CreateWorkflow(w http.ResponseWriter, r *http.Request) {
	var req CreateWorkflowRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	workspaceID := h.resolveWorkspaceID(r)
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	name, err := validateWorkflowName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Nodes) == 0 {
		writeError(w, http.StatusBadRequest, "workflow must have at least one node")
		return
	}

	// Validate every node and assemble key set + DAG inputs.
	nodes, keyByNode, err := validateWorkflowNodesPayload(req.Nodes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	froms, tos, err := normalizeEdges(req.Edges, keyByNode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateDAG(collectKeys(nodes), froms, tos); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	entryKey := strings.TrimSpace(req.EntryNodeKey)
	if entryKey != "" {
		if _, ok := keyByNode[entryKey]; !ok {
			writeError(w, http.StatusBadRequest, "entry_node_key does not match any node key")
			return
		}
	} else {
		// Default to the first 'start' node, or first node if none typed.
		entryKey = pickDefaultEntryKey(nodes)
	}

	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to begin tx")
		return
	}
	defer tx.Rollback(r.Context()) //nolint:errcheck

	qtx := h.Queries.WithTx(tx)

	wf, err := qtx.CreateWorkflow(r.Context(), db.CreateWorkflowParams{
		WorkspaceID: wsUUID,
		Name:        name,
		Description: ptrToText(req.Description),
		Column4:     pgBool(req.IsActive, true), // sqlc named the COALESCE arg column4
	})
	if err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "a workflow with that name already exists")
			return
		}
		slog.Warn("CreateWorkflow failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to create workflow")
		return
	}

	nodeIDByKey, err := h.persistNodes(r.Context(), qtx, wf.ID, wsUUID, nodes, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	for i := range froms {
		fromID := nodeIDByKey[froms[i]]
		toID := nodeIDByKey[tos[i]]
		if _, err := qtx.CreateWorkflowEdge(r.Context(), db.CreateWorkflowEdgeParams{
			WorkflowID: wf.ID,
			FromNodeID: fromID,
			ToNodeID:   toID,
		}); err != nil {
			slog.Warn("CreateWorkflowEdge failed", append(logger.RequestAttrs(r), "error", err)...)
			writeError(w, http.StatusInternalServerError, "failed to create edges")
			return
		}
	}

	entryID := nodeIDByKey[entryKey]
	if _, err := qtx.SetWorkflowEntryNode(r.Context(), db.SetWorkflowEntryNodeParams{
		ID:          wf.ID,
		WorkspaceID: wsUUID,
		EntryNodeID: entryID,
	}); err != nil {
		slog.Warn("SetWorkflowEntryNode failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to set entry node")
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit workflow")
		return
	}

	resp, err := h.loadWorkflowResponse(r.Context(), wf.ID, wsUUID)
	if err != nil {
		// Already committed — return a minimal response and let the client refetch.
		writeJSON(w, http.StatusCreated, workflowToResponse(wf, nil, nil))
		return
	}
	h.publish(protocol.EventWorkflowCreated, workspaceID, "member", userID, map[string]any{"workflow": resp})
	writeJSON(w, http.StatusCreated, resp)
}

func (h *Handler) UpdateWorkflow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	workspaceID := h.resolveWorkspaceID(r)
	idUUID, ok := parseUUIDOrBadRequest(w, id, "workflow id")
	if !ok {
		return
	}
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}

	var req UpdateWorkflowRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if _, err := h.Queries.GetWorkflow(r.Context(), db.GetWorkflowParams{ID: idUUID, WorkspaceID: wsUUID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load workflow")
		return
	}

	// Validate node + edge payload upfront if present.
	var nodes []workflowNodeInput
	var keyByNode map[string]workflowNodeInput
	var froms, tos []string
	var err error
	hasGraphChange := req.Nodes != nil || req.Edges != nil
	if hasGraphChange {
		nodes, keyByNode, err = validateWorkflowNodesPayload(req.Nodes)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		froms, tos, err = normalizeEdges(req.Edges, keyByNode)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateDAG(collectKeys(nodes), froms, tos); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	var nameParam pgtype.Text
	if req.Name != nil {
		n, err := validateWorkflowName(*req.Name)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		nameParam = pgtype.Text{String: n, Valid: true}
	}

	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to begin tx")
		return
	}
	defer tx.Rollback(r.Context()) //nolint:errcheck

	qtx := h.Queries.WithTx(tx)

	descParam := pgtype.Text{}
	if req.Description != nil {
		descParam = pgtype.Text{String: *req.Description, Valid: true}
	}
	activeParam := pgtype.Bool{}
	if req.IsActive != nil {
		activeParam = pgtype.Bool{Bool: *req.IsActive, Valid: true}
	}
	if _, err := qtx.UpdateWorkflow(r.Context(), db.UpdateWorkflowParams{
		ID:          idUUID,
		WorkspaceID: wsUUID,
		Name:        nameParam,
		Description: descParam,
		IsActive:    activeParam,
	}); err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "a workflow with that name already exists")
			return
		}
		slog.Warn("UpdateWorkflow failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to update workflow")
		return
	}

	if hasGraphChange {
		// Load existing nodes so we can diff create/update/delete.
		existing, err := qtx.ListWorkflowNodes(r.Context(), db.ListWorkflowNodesParams{
			WorkflowID: idUUID, WorkspaceID: wsUUID,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load existing nodes")
			return
		}

		existingByID := map[string]db.WorkflowNode{}
		for _, n := range existing {
			existingByID[uuidToString(n.ID)] = n
		}

		// Recompute nodes (create/update). Track which existing IDs survive.
		survivors := map[string]struct{}{}
		nodeIDByKey, err := h.persistNodes(r.Context(), qtx, idUUID, wsUUID, nodes, existingByID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		for _, in := range nodes {
			if in.ID != "" {
				survivors[in.ID] = struct{}{}
			}
		}
		// Delete dropped nodes (mirror labels cascade via FK).
		for idStr := range existingByID {
			if _, kept := survivors[idStr]; !kept {
				if _, err := qtx.DeleteWorkflowNode(r.Context(), parseUUID(idStr)); err != nil {
					slog.Warn("DeleteWorkflowNode failed", append(logger.RequestAttrs(r), "error", err)...)
				}
			}
		}

		// Replace edges wholesale (V1 simplification; later we can diff).
		if err := qtx.DeleteWorkflowEdgesForWorkflow(r.Context(), idUUID); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to reset edges")
			return
		}
		for i := range froms {
			if _, err := qtx.CreateWorkflowEdge(r.Context(), db.CreateWorkflowEdgeParams{
				WorkflowID: idUUID,
				FromNodeID: nodeIDByKey[froms[i]],
				ToNodeID:   nodeIDByKey[tos[i]],
			}); err != nil {
				slog.Warn("CreateWorkflowEdge failed", append(logger.RequestAttrs(r), "error", err)...)
				writeError(w, http.StatusInternalServerError, "failed to create edges")
				return
			}
		}

		if req.EntryNodeKey != nil {
			key := strings.TrimSpace(*req.EntryNodeKey)
			if key != "" {
				if _, ok := nodeIDByKey[key]; !ok {
					writeError(w, http.StatusBadRequest, "entry_node_key does not match any node key")
					return
				}
				entryID := nodeIDByKey[key]
				if _, err := qtx.SetWorkflowEntryNode(r.Context(), db.SetWorkflowEntryNodeParams{
					ID: idUUID, WorkspaceID: wsUUID, EntryNodeID: entryID,
				}); err != nil {
					writeError(w, http.StatusInternalServerError, "failed to set entry node")
					return
				}
			}
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit workflow")
		return
	}

	resp, err := h.loadWorkflowResponse(r.Context(), idUUID, wsUUID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load updated workflow")
		return
	}
	h.publish(protocol.EventWorkflowUpdated, workspaceID, "member", userID, map[string]any{"workflow": resp})
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) DeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	workspaceID := h.resolveWorkspaceID(r)
	idUUID, ok := parseUUIDOrBadRequest(w, id, "workflow id")
	if !ok {
		return
	}
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if _, err := h.Queries.DeleteWorkflow(r.Context(), db.DeleteWorkflowParams{
		ID: idUUID, WorkspaceID: wsUUID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		slog.Warn("DeleteWorkflow failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to delete workflow")
		return
	}
	h.publish(protocol.EventWorkflowDeleted, workspaceID, "member", userID, map[string]any{"workflow_id": id})
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Handlers — issue ↔ workflow
// ---------------------------------------------------------------------------

func (h *Handler) BindIssueWorkflow(w http.ResponseWriter, r *http.Request) {
	issueID := chi.URLParam(r, "id")
	issue, ok := h.loadIssueForUser(w, r, issueID)
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var req BindIssueWorkflowRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	wfUUID, ok := parseUUIDOrBadRequest(w, req.WorkflowID, "workflow_id")
	if !ok {
		return
	}
	wf, err := h.Queries.GetWorkflow(r.Context(), db.GetWorkflowParams{
		ID: wfUUID, WorkspaceID: issue.WorkspaceID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load workflow")
		return
	}
	if !wf.IsActive {
		writeError(w, http.StatusConflict, "workflow is inactive")
		return
	}

	// Pick the target node: explicit > workflow entry.
	var nodeUUID pgtype.UUID
	if req.NodeID != nil && *req.NodeID != "" {
		nUUID, ok := parseUUIDOrBadRequest(w, *req.NodeID, "node_id")
		if !ok {
			return
		}
		// Validate node belongs to workflow.
		if _, err := h.Queries.GetWorkflowNode(r.Context(), db.GetWorkflowNodeParams{
			ID: nUUID, WorkspaceID: issue.WorkspaceID,
		}); err != nil {
			writeError(w, http.StatusBadRequest, "node does not belong to workflow")
			return
		}
		nodeUUID = nUUID
	} else if wf.EntryNodeID.Valid {
		nodeUUID = wf.EntryNodeID
	} else {
		writeError(w, http.StatusBadRequest, "workflow has no entry node configured")
		return
	}

	if err := h.bindIssueToNode(r.Context(), issue, wfUUID, nodeUUID, "member", userID, req.Reason); err != nil {
		slog.Warn("bindIssueToNode failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to bind workflow")
		return
	}

	resp, _ := h.loadIssueWorkflowSummary(r.Context(), issue.ID, issue.WorkspaceID)
	h.publish(protocol.EventIssueWorkflowChanged, uuidToString(issue.WorkspaceID), "member", userID, map[string]any{
		"issue_id": uuidToString(issue.ID),
		"summary":  resp,
	})
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) TransitionIssueWorkflowNode(w http.ResponseWriter, r *http.Request) {
	issueID := chi.URLParam(r, "id")
	issue, ok := h.loadIssueForUser(w, r, issueID)
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var req TransitionIssueWorkflowRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	toUUID, ok := parseUUIDOrBadRequest(w, req.ToNodeID, "to_node_id")
	if !ok {
		return
	}
	state, err := h.Queries.GetIssueWorkflowState(r.Context(), db.GetIssueWorkflowStateParams{
		ID: issue.ID, WorkspaceID: issue.WorkspaceID,
	})
	if err != nil || !state.WorkflowID.Valid || !state.WorkflowNodeID.Valid {
		writeError(w, http.StatusConflict, "issue is not bound to a workflow")
		return
	}
	// Validate that an edge exists from current node to target node.
	if _, err := h.Queries.GetEdge(r.Context(), db.GetEdgeParams{
		WorkflowID: state.WorkflowID,
		FromNodeID: state.WorkflowNodeID,
		ToNodeID:   toUUID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusBadRequest, "no edge from current node to target node")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to validate edge")
		return
	}
	if err := h.bindIssueToNode(r.Context(), issue, state.WorkflowID, toUUID, "member", userID, req.Reason); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to transition")
		return
	}
	resp, _ := h.loadIssueWorkflowSummary(r.Context(), issue.ID, issue.WorkspaceID)
	h.publish(protocol.EventIssueWorkflowChanged, uuidToString(issue.WorkspaceID), "member", userID, map[string]any{
		"issue_id": uuidToString(issue.ID),
		"summary":  resp,
	})
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) UnbindIssueWorkflow(w http.ResponseWriter, r *http.Request) {
	issueID := chi.URLParam(r, "id")
	issue, ok := h.loadIssueForUser(w, r, issueID)
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	state, err := h.Queries.GetIssueWorkflowState(r.Context(), db.GetIssueWorkflowStateParams{
		ID: issue.ID, WorkspaceID: issue.WorkspaceID,
	})
	if err != nil || !state.WorkflowID.Valid {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to begin tx")
		return
	}
	defer tx.Rollback(r.Context()) //nolint:errcheck
	qtx := h.Queries.WithTx(tx)

	if err := qtx.DetachMirrorLabelsForWorkflow(r.Context(), db.DetachMirrorLabelsForWorkflowParams{
		IssueID:    issue.ID,
		WorkflowID: state.WorkflowID,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to detach mirror labels")
		return
	}
	if err := qtx.SetIssueWorkflowState(r.Context(), db.SetIssueWorkflowStateParams{
		ID:             issue.ID,
		WorkspaceID:    issue.WorkspaceID,
		WorkflowID:     pgtype.UUID{},
		WorkflowNodeID: pgtype.UUID{},
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to clear workflow state")
		return
	}
	if _, err := qtx.CreateWorkflowTransition(r.Context(), db.CreateWorkflowTransitionParams{
		IssueID:    issue.ID,
		WorkflowID: state.WorkflowID,
		FromNodeID: state.WorkflowNodeID,
		ToNodeID:   pgtype.UUID{},
		ActorType:  "member",
		ActorID:    parseUUID(userID),
		Reason:     pgtype.Text{String: "unbind", Valid: true},
	}); err != nil {
		slog.Warn("CreateWorkflowTransition (unbind) failed", append(logger.RequestAttrs(r), "error", err)...)
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit unbind")
		return
	}
	h.publish(protocol.EventIssueWorkflowChanged, uuidToString(issue.WorkspaceID), "member", userID, map[string]any{
		"issue_id": uuidToString(issue.ID),
		"summary":  nil,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) GetIssueWorkflowSummary(w http.ResponseWriter, r *http.Request) {
	issueID := chi.URLParam(r, "id")
	issue, ok := h.loadIssueForUser(w, r, issueID)
	if !ok {
		return
	}
	resp, err := h.loadIssueWorkflowSummary(r.Context(), issue.ID, issue.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load workflow summary")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---------------------------------------------------------------------------
// Auto-bind rule handlers
// ---------------------------------------------------------------------------

func (h *Handler) ListWorkflowAutoBindRules(w http.ResponseWriter, r *http.Request) {
	workspaceID := h.resolveWorkspaceID(r)
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	rules, err := h.Queries.ListAutoBindRules(r.Context(), wsUUID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list auto-bind rules")
		return
	}
	out := make([]WorkflowAutoBindResponse, len(rules))
	for i, ru := range rules {
		out[i] = autoBindToResponse(ru)
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": out, "total": len(out)})
}

func (h *Handler) CreateWorkflowAutoBindRule(w http.ResponseWriter, r *http.Request) {
	workspaceID := h.resolveWorkspaceID(r)
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	var req CreateAutoBindRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Kind != "project" && req.Kind != "label" {
		writeError(w, http.StatusBadRequest, "kind must be 'project' or 'label'")
		return
	}
	wfUUID, ok := parseUUIDOrBadRequest(w, req.WorkflowID, "workflow_id")
	if !ok {
		return
	}
	tgtUUID, ok := parseUUIDOrBadRequest(w, req.TargetID, "target_id")
	if !ok {
		return
	}
	rule, err := h.Queries.CreateAutoBindRule(r.Context(), db.CreateAutoBindRuleParams{
		WorkspaceID: wsUUID,
		WorkflowID:  wfUUID,
		Kind:        req.Kind,
		TargetID:    tgtUUID,
	})
	if err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "a rule already exists for this trigger")
			return
		}
		slog.Warn("CreateAutoBindRule failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to create rule")
		return
	}
	resp := autoBindToResponse(rule)
	h.publish(protocol.EventWorkflowAutoBindChanged, workspaceID, "member", userID, map[string]any{"rule": resp})
	writeJSON(w, http.StatusCreated, resp)
}

func (h *Handler) DeleteWorkflowAutoBindRule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	workspaceID := h.resolveWorkspaceID(r)
	idUUID, ok := parseUUIDOrBadRequest(w, id, "rule id")
	if !ok {
		return
	}
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceID, "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	if _, err := h.Queries.DeleteAutoBindRule(r.Context(), db.DeleteAutoBindRuleParams{
		ID: idUUID, WorkspaceID: wsUUID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete rule")
		return
	}
	h.publish(protocol.EventWorkflowAutoBindChanged, workspaceID, "member", userID, map[string]any{"rule_id": id})
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Internals
// ---------------------------------------------------------------------------

// IssueWorkflowSummary is the per-issue payload returned by bind/transition/get.
// It includes the workflow shell, the current node, and the set of allowed
// next nodes (outgoing edges from the current node) so the UI can render
// transition buttons without a second round-trip.
type IssueWorkflowSummary struct {
	WorkflowID    string                 `json:"workflow_id"`
	WorkflowName  string                 `json:"workflow_name"`
	CurrentNode   *WorkflowNodeResponse  `json:"current_node"`
	AllowedNext   []WorkflowNodeResponse `json:"allowed_next"`
	IsTerminal    bool                   `json:"is_terminal"`
}

func (h *Handler) loadIssueWorkflowSummary(ctx context.Context, issueID, wsID pgtype.UUID) (*IssueWorkflowSummary, error) {
	state, err := h.Queries.GetIssueWorkflowState(ctx, db.GetIssueWorkflowStateParams{
		ID: issueID, WorkspaceID: wsID,
	})
	if err != nil {
		return nil, err
	}
	if !state.WorkflowID.Valid {
		return nil, nil //nolint:nilnil
	}
	wf, err := h.Queries.GetWorkflow(ctx, db.GetWorkflowParams{ID: state.WorkflowID, WorkspaceID: wsID})
	if err != nil {
		return nil, err
	}
	summary := &IssueWorkflowSummary{
		WorkflowID:   uuidToString(wf.ID),
		WorkflowName: wf.Name,
	}
	if !state.WorkflowNodeID.Valid {
		return summary, nil
	}
	node, err := h.Queries.GetWorkflowNode(ctx, db.GetWorkflowNodeParams{ID: state.WorkflowNodeID, WorkspaceID: wsID})
	if err != nil {
		return summary, nil
	}
	nresp := nodeToResponse(node)
	summary.CurrentNode = &nresp

	// Fetch all edges + nodes once to compute allowed_next.
	edges, err := h.Queries.ListWorkflowEdges(ctx, db.ListWorkflowEdgesParams{WorkflowID: wf.ID, WorkspaceID: wsID})
	if err == nil {
		var nextIDs []pgtype.UUID
		for _, e := range edges {
			if uuidToString(e.FromNodeID) == nresp.ID {
				nextIDs = append(nextIDs, e.ToNodeID)
			}
		}
		nodes, err := h.Queries.ListWorkflowNodes(ctx, db.ListWorkflowNodesParams{WorkflowID: wf.ID, WorkspaceID: wsID})
		if err == nil {
			byID := map[string]db.WorkflowNode{}
			for _, n := range nodes {
				byID[uuidToString(n.ID)] = n
			}
			for _, nid := range nextIDs {
				if n, ok := byID[uuidToString(nid)]; ok {
					summary.AllowedNext = append(summary.AllowedNext, nodeToResponse(n))
				}
			}
		}
	}
	summary.IsTerminal = node.NodeType == "end" || len(summary.AllowedNext) == 0
	return summary, nil
}

// bindIssueToNode is the shared write path for bind + transition. It updates
// issue.workflow_id/workflow_node_id, swaps mirror labels, writes a transition
// row, all inside a single transaction.
func (h *Handler) bindIssueToNode(ctx context.Context, issue db.Issue, workflowID, nodeID pgtype.UUID, actorType, actorID string, reason *string) error {
	tx, err := h.TxStarter.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := h.Queries.WithTx(tx)

	// Read prior state for transition row.
	prior, _ := qtx.GetIssueWorkflowState(ctx, db.GetIssueWorkflowStateParams{
		ID: issue.ID, WorkspaceID: issue.WorkspaceID,
	})

	// Detach any prior mirror labels for this workflow (covers same-workflow
	// transitions and re-bind-to-different-workflow).
	if prior.WorkflowID.Valid {
		if err := qtx.DetachMirrorLabelsForWorkflow(ctx, db.DetachMirrorLabelsForWorkflowParams{
			IssueID:    issue.ID,
			WorkflowID: prior.WorkflowID,
		}); err != nil {
			return err
		}
	}
	if prior.WorkflowID.Valid && uuidToString(prior.WorkflowID) != uuidToString(workflowID) {
		if err := qtx.DetachMirrorLabelsForWorkflow(ctx, db.DetachMirrorLabelsForWorkflowParams{
			IssueID:    issue.ID,
			WorkflowID: workflowID,
		}); err != nil {
			return err
		}
	}

	if err := qtx.SetIssueWorkflowState(ctx, db.SetIssueWorkflowStateParams{
		ID:             issue.ID,
		WorkspaceID:    issue.WorkspaceID,
		WorkflowID:     workflowID,
		WorkflowNodeID: nodeID,
	}); err != nil {
		return err
	}
	if err := qtx.AttachMirrorLabelToIssue(ctx, db.AttachMirrorLabelToIssueParams{
		IssueID:        issue.ID,
		WorkflowNodeID: nodeID,
	}); err != nil {
		return err
	}

	actorUUID := pgtype.UUID{}
	if actorID != "" {
		if u, err := util.ParseUUID(actorID); err == nil {
			actorUUID = u
		}
	}
	reasonText := pgtype.Text{}
	if reason != nil {
		reasonText = pgtype.Text{String: *reason, Valid: true}
	}
	if _, err := qtx.CreateWorkflowTransition(ctx, db.CreateWorkflowTransitionParams{
		IssueID:    issue.ID,
		WorkflowID: workflowID,
		FromNodeID: prior.WorkflowNodeID,
		ToNodeID:   nodeID,
		ActorType:  actorType,
		ActorID:    actorUUID,
		Reason:     reasonText,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MaybeAutoBindIssue is called from CreateIssue after the issue is committed.
// It looks up an auto-bind rule matching the issue's project or labels and,
// if found, binds the issue to the workflow's entry node. Errors are logged
// only — auto-bind failure should never block issue creation.
func (h *Handler) MaybeAutoBindIssue(ctx context.Context, issue db.Issue, labelIDs []pgtype.UUID, actorType, actorID string) {
	// Project trigger takes priority over label triggers.
	if issue.ProjectID.Valid {
		if rule, err := h.Queries.FindAutoBindForProject(ctx, db.FindAutoBindForProjectParams{
			WorkspaceID: issue.WorkspaceID, ProjectID: issue.ProjectID,
		}); err == nil {
			h.autoBindToWorkflow(ctx, issue, rule.WorkflowID, actorType, actorID)
			return
		}
	}
	if len(labelIDs) > 0 {
		if rule, err := h.Queries.FindAutoBindForLabels(ctx, db.FindAutoBindForLabelsParams{
			WorkspaceID: issue.WorkspaceID, LabelIds: labelIDs,
		}); err == nil {
			h.autoBindToWorkflow(ctx, issue, rule.WorkflowID, actorType, actorID)
			return
		}
	}
}

func (h *Handler) autoBindToWorkflow(ctx context.Context, issue db.Issue, workflowID pgtype.UUID, actorType, actorID string) {
	wf, err := h.Queries.GetWorkflow(ctx, db.GetWorkflowParams{ID: workflowID, WorkspaceID: issue.WorkspaceID})
	if err != nil || !wf.IsActive || !wf.EntryNodeID.Valid {
		return
	}
	reason := "auto-bind"
	if err := h.bindIssueToNode(ctx, issue, wf.ID, wf.EntryNodeID, actorType, actorID, &reason); err != nil {
		slog.Warn("autoBindToWorkflow failed", "error", err, "issue_id", uuidToString(issue.ID), "workflow_id", uuidToString(workflowID))
	}
}

// persistNodes creates / updates each node from the payload and ensures a
// matching mirror label exists. existingByID is the map of nodes that exist
// today (used during UpdateWorkflow); nil for create.
func (h *Handler) persistNodes(ctx context.Context, qtx *db.Queries, workflowID, wsID pgtype.UUID, nodes []workflowNodeInput, existingByID map[string]db.WorkflowNode) (map[string]pgtype.UUID, error) {
	out := make(map[string]pgtype.UUID, len(nodes))
	for _, in := range nodes {
		color, err := normalizeColor(in.Color)
		if err != nil {
			return nil, fmt.Errorf("node %s: %w", in.Key, err)
		}
		labelName, err := mirrorLabelName(in.Name)
		if err != nil {
			return nil, fmt.Errorf("node %s: %w", in.Key, err)
		}
		var nodeID pgtype.UUID
		if in.ID != "" {
			// Update existing.
			nUUID, err := util.ParseUUID(in.ID)
			if err != nil {
				return nil, fmt.Errorf("node %s: invalid id", in.Key)
			}
			if _, ok := existingByID[in.ID]; !ok {
				return nil, fmt.Errorf("node %s: id does not belong to workflow", in.Key)
			}
			cfgJSON, _ := json.Marshal(in.Config)
			updated, err := qtx.UpdateWorkflowNode(ctx, db.UpdateWorkflowNodeParams{
				ID:        nUUID,
				Key:       pgtype.Text{String: in.Key, Valid: true},
				Name:      pgtype.Text{String: in.Name, Valid: true},
				Color:     pgtype.Text{String: color, Valid: true},
				NodeType:  pgtype.Text{String: in.NodeType, Valid: true},
				Config:    cfgJSON,
				PositionX: pgtype.Int4{Int32: in.PositionX, Valid: true},
				PositionY: pgtype.Int4{Int32: in.PositionY, Valid: true},
			})
			if err != nil {
				return nil, err
			}
			nodeID = updated.ID
			// Sync mirror label name/color.
			if _, err := qtx.UpdateMirrorLabel(ctx, db.UpdateMirrorLabelParams{
				WorkflowNodeID: nodeID,
				Name:           pgtype.Text{String: labelName, Valid: true},
				Color:          pgtype.Text{String: color, Valid: true},
			}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		} else {
			cfgJSON, _ := json.Marshal(in.Config)
			created, err := qtx.CreateWorkflowNode(ctx, db.CreateWorkflowNodeParams{
				WorkflowID: workflowID,
				Key:        in.Key,
				Name:       in.Name,
				Color:      color,
				NodeType:   in.NodeType,
				Column6:    cfgJSON,
				Column7:    pgtype.Int4{Int32: in.PositionX, Valid: true},
				Column8:    pgtype.Int4{Int32: in.PositionY, Valid: true},
			})
			if err != nil {
				return nil, err
			}
			nodeID = created.ID
			// Create mirror label. Name collisions are possible if a user-defined
			// label already uses the same name in this workspace; fall back to
			// suffixing with the workflow node key.
			label, err := qtx.CreateMirrorLabel(ctx, db.CreateMirrorLabelParams{
				WorkspaceID:    wsID,
				Name:           labelName,
				Color:          color,
				WorkflowNodeID: nodeID,
			})
			if err != nil {
				if isUniqueViolation(err) {
					fallback := labelName + " (" + in.Key + ")"
					if _, err2 := qtx.CreateMirrorLabel(ctx, db.CreateMirrorLabelParams{
						WorkspaceID:    wsID,
						Name:           fallback,
						Color:          color,
						WorkflowNodeID: nodeID,
					}); err2 != nil {
						return nil, err2
					}
				} else {
					return nil, err
				}
			}
			_ = label
		}
		out[in.Key] = nodeID
	}
	return out, nil
}

func (h *Handler) loadWorkflowResponse(ctx context.Context, id, wsID pgtype.UUID) (WorkflowResponse, error) {
	wf, err := h.Queries.GetWorkflow(ctx, db.GetWorkflowParams{ID: id, WorkspaceID: wsID})
	if err != nil {
		return WorkflowResponse{}, err
	}
	nodes, err := h.Queries.ListWorkflowNodes(ctx, db.ListWorkflowNodesParams{WorkflowID: id, WorkspaceID: wsID})
	if err != nil {
		return WorkflowResponse{}, err
	}
	edges, err := h.Queries.ListWorkflowEdges(ctx, db.ListWorkflowEdgesParams{WorkflowID: id, WorkspaceID: wsID})
	if err != nil {
		return WorkflowResponse{}, err
	}
	return workflowToResponse(wf, nodes, edges), nil
}

// ---------------------------------------------------------------------------
// Helpers shared between Create/Update
// ---------------------------------------------------------------------------

// validateWorkflowNodesPayload validates each node and returns:
//   - the normalized inputs (with trimmed keys/names)
//   - a key→input map (for edge resolution)
func validateWorkflowNodesPayload(in []workflowNodeInput) ([]workflowNodeInput, map[string]workflowNodeInput, error) {
	out := make([]workflowNodeInput, 0, len(in))
	byKey := make(map[string]workflowNodeInput, len(in))
	for i := range in {
		k, err := validateNodeKey(in[i].Key)
		if err != nil {
			return nil, nil, err
		}
		if _, dup := byKey[k]; dup {
			return nil, nil, fmt.Errorf("duplicate node key %q", k)
		}
		name := strings.TrimSpace(in[i].Name)
		if name == "" {
			return nil, nil, fmt.Errorf("node %s: name is required", k)
		}
		if len(name) > maxNodeNameLen {
			return nil, nil, fmt.Errorf("node %s: name must be %d characters or fewer", k, maxNodeNameLen)
		}
		nt, err := validateNodeType(in[i].NodeType)
		if err != nil {
			return nil, nil, fmt.Errorf("node %s: %w", k, err)
		}
		in[i].Key = k
		in[i].Name = name
		in[i].NodeType = nt
		out = append(out, in[i])
		byKey[k] = in[i]
	}
	return out, byKey, nil
}

func normalizeEdges(edges []workflowEdgeInput, keyByNode map[string]workflowNodeInput) (froms, tos []string, err error) {
	froms = make([]string, 0, len(edges))
	tos = make([]string, 0, len(edges))
	seen := make(map[string]struct{}, len(edges))
	for _, e := range edges {
		from := strings.TrimSpace(e.From)
		to := strings.TrimSpace(e.To)
		if from == "" || to == "" {
			return nil, nil, errors.New("edge from/to are required")
		}
		if from == to {
			return nil, nil, fmt.Errorf("edge %s→%s: cannot self-loop", from, to)
		}
		if _, ok := keyByNode[from]; !ok {
			return nil, nil, fmt.Errorf("edge references unknown node %q", from)
		}
		if _, ok := keyByNode[to]; !ok {
			return nil, nil, fmt.Errorf("edge references unknown node %q", to)
		}
		dedupKey := from + "→" + to
		if _, dup := seen[dedupKey]; dup {
			continue
		}
		seen[dedupKey] = struct{}{}
		froms = append(froms, from)
		tos = append(tos, to)
	}
	return froms, tos, nil
}

func collectKeys(nodes []workflowNodeInput) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Key
	}
	return out
}

func pickDefaultEntryKey(nodes []workflowNodeInput) string {
	for _, n := range nodes {
		if n.NodeType == "start" {
			return n.Key
		}
	}
	if len(nodes) > 0 {
		return nodes[0].Key
	}
	return ""
}

// mirrorLabelName returns the label name for a workflow node — prefixed with
// "▸ " (U+25B8) so it visually distinguishes from user labels in the picker.
func mirrorLabelName(nodeName string) (string, error) {
	n := strings.TrimSpace(nodeName)
	if n == "" {
		return "", errors.New("node name is required")
	}
	const prefix = "▸ "
	if strings.HasPrefix(n, prefix) {
		return n, nil
	}
	return prefix + n, nil
}

// pgBool wraps an optional bool. fallback is unused at the DB layer (sqlc-
// generated COALESCE handles it) but kept for readability at call sites.
func pgBool(p *bool, _ bool) pgtype.Bool {
	if p == nil {
		return pgtype.Bool{}
	}
	return pgtype.Bool{Bool: *p, Valid: true}
}
