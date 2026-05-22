-- ============================================================================
-- workflow CRUD
-- ============================================================================

-- name: ListWorkflows :many
SELECT * FROM workflow
WHERE workspace_id = $1
ORDER BY LOWER(name) ASC;

-- name: GetWorkflow :one
SELECT * FROM workflow
WHERE id = $1 AND workspace_id = $2;

-- name: CreateWorkflow :one
INSERT INTO workflow (workspace_id, name, description, is_active)
VALUES ($1, $2, $3, COALESCE($4, TRUE))
RETURNING *;

-- name: UpdateWorkflow :one
UPDATE workflow SET
    name = COALESCE(sqlc.narg('name'), name),
    description = COALESCE(sqlc.narg('description'), description),
    is_active = COALESCE(sqlc.narg('is_active'), is_active),
    updated_at = now()
WHERE id = $1 AND workspace_id = $2
RETURNING *;

-- name: SetWorkflowEntryNode :one
UPDATE workflow SET
    entry_node_id = sqlc.narg('entry_node_id'),
    updated_at = now()
WHERE id = $1 AND workspace_id = $2
RETURNING *;

-- name: DeleteWorkflow :one
DELETE FROM workflow
WHERE id = $1 AND workspace_id = $2
RETURNING id;

-- ============================================================================
-- workflow_node CRUD
-- ============================================================================

-- name: ListWorkflowNodes :many
SELECT n.*
FROM workflow_node n
JOIN workflow w ON w.id = n.workflow_id
WHERE n.workflow_id = sqlc.arg('workflow_id')::uuid
  AND w.workspace_id = sqlc.arg('workspace_id')::uuid
ORDER BY n.position_y ASC, n.position_x ASC, LOWER(n.name) ASC;

-- name: GetWorkflowNode :one
SELECT n.*
FROM workflow_node n
JOIN workflow w ON w.id = n.workflow_id
WHERE n.id = sqlc.arg('id')::uuid
  AND w.workspace_id = sqlc.arg('workspace_id')::uuid;

-- name: CreateWorkflowNode :one
INSERT INTO workflow_node (workflow_id, key, name, color, node_type, config, position_x, position_y)
VALUES ($1, $2, $3, $4, $5, COALESCE($6, '{}'::jsonb), COALESCE($7, 0), COALESCE($8, 0))
RETURNING *;

-- name: UpdateWorkflowNode :one
UPDATE workflow_node SET
    key = COALESCE(sqlc.narg('key'), key),
    name = COALESCE(sqlc.narg('name'), name),
    color = COALESCE(sqlc.narg('color'), color),
    node_type = COALESCE(sqlc.narg('node_type'), node_type),
    config = COALESCE(sqlc.narg('config'), config),
    position_x = COALESCE(sqlc.narg('position_x'), position_x),
    position_y = COALESCE(sqlc.narg('position_y'), position_y),
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteWorkflowNode :one
DELETE FROM workflow_node
WHERE id = $1
RETURNING id;

-- ============================================================================
-- workflow_edge CRUD
-- ============================================================================

-- name: ListWorkflowEdges :many
SELECT e.*
FROM workflow_edge e
JOIN workflow w ON w.id = e.workflow_id
WHERE e.workflow_id = sqlc.arg('workflow_id')::uuid
  AND w.workspace_id = sqlc.arg('workspace_id')::uuid
ORDER BY e.created_at ASC;

-- name: CreateWorkflowEdge :one
INSERT INTO workflow_edge (workflow_id, from_node_id, to_node_id)
VALUES ($1, $2, $3)
ON CONFLICT (workflow_id, from_node_id, to_node_id) DO UPDATE
    SET workflow_id = EXCLUDED.workflow_id
RETURNING *;

-- name: DeleteWorkflowEdge :exec
DELETE FROM workflow_edge WHERE id = $1;

-- name: DeleteWorkflowEdgesForWorkflow :exec
DELETE FROM workflow_edge WHERE workflow_id = $1;

-- name: CountIncomingEdges :one
SELECT COUNT(*)::int AS incoming
FROM workflow_edge
WHERE to_node_id = $1;

-- name: CountOutgoingEdges :one
SELECT COUNT(*)::int AS outgoing
FROM workflow_edge
WHERE from_node_id = $1;

-- name: GetEdge :one
SELECT * FROM workflow_edge
WHERE workflow_id = $1 AND from_node_id = $2 AND to_node_id = $3;

-- ============================================================================
-- Mirror labels: per-node system labels in issue_label.
-- ============================================================================

-- name: CreateMirrorLabel :one
-- Creates a system label tied to a workflow node. Mirror labels are never
-- editable by the user-facing label CRUD endpoints — the workflow layer owns
-- their lifecycle.
INSERT INTO issue_label (workspace_id, name, color, workflow_node_id, is_system)
VALUES ($1, $2, $3, $4, TRUE)
RETURNING *;

-- name: UpdateMirrorLabel :one
UPDATE issue_label SET
    name = COALESCE(sqlc.narg('name'), name),
    color = COALESCE(sqlc.narg('color'), color),
    updated_at = now()
WHERE workflow_node_id = $1 AND is_system = TRUE
RETURNING *;

-- name: GetMirrorLabelForNode :one
SELECT * FROM issue_label
WHERE workflow_node_id = $1 AND is_system = TRUE;

-- name: AttachMirrorLabelToIssue :exec
-- Attach without the workspace-guarded EXISTS check used in user attach —
-- the caller has already verified the issue and node share a workspace.
INSERT INTO issue_to_label (issue_id, label_id)
SELECT sqlc.arg('issue_id')::uuid, l.id
FROM issue_label l
WHERE l.workflow_node_id = sqlc.arg('workflow_node_id')::uuid
  AND l.is_system = TRUE
ON CONFLICT DO NOTHING;

-- name: DetachMirrorLabelsForWorkflow :exec
-- Removes all mirror-label attachments for a specific issue+workflow combo,
-- used during transitions and unbind. Scans mirror labels of every node in
-- the workflow, not just the current node — covers stale rows from edge cases.
DELETE FROM issue_to_label
WHERE issue_id = sqlc.arg('issue_id')::uuid
  AND label_id IN (
    SELECT l.id FROM issue_label l
    JOIN workflow_node n ON n.id = l.workflow_node_id
    WHERE n.workflow_id = sqlc.arg('workflow_id')::uuid
      AND l.is_system = TRUE
  );

-- ============================================================================
-- Auto-bind rules
-- ============================================================================

-- name: ListAutoBindRules :many
SELECT * FROM workflow_auto_bind
WHERE workspace_id = $1
ORDER BY created_at ASC;

-- name: ListAutoBindRulesForWorkflow :many
SELECT * FROM workflow_auto_bind
WHERE workspace_id = $1 AND workflow_id = $2
ORDER BY created_at ASC;

-- name: CreateAutoBindRule :one
INSERT INTO workflow_auto_bind (workspace_id, workflow_id, kind, target_id)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: DeleteAutoBindRule :one
DELETE FROM workflow_auto_bind
WHERE id = $1 AND workspace_id = $2
RETURNING id;

-- name: FindAutoBindForProject :one
SELECT ab.*
FROM workflow_auto_bind ab
JOIN workflow w ON w.id = ab.workflow_id
WHERE ab.workspace_id = sqlc.arg('workspace_id')::uuid
  AND ab.kind = 'project'
  AND ab.target_id = sqlc.arg('project_id')::uuid
  AND w.is_active = TRUE
LIMIT 1;

-- name: FindAutoBindForLabels :one
SELECT ab.*
FROM workflow_auto_bind ab
JOIN workflow w ON w.id = ab.workflow_id
WHERE ab.workspace_id = sqlc.arg('workspace_id')::uuid
  AND ab.kind = 'label'
  AND ab.target_id = ANY(sqlc.arg('label_ids')::uuid[])
  AND w.is_active = TRUE
ORDER BY ab.created_at ASC
LIMIT 1;

-- ============================================================================
-- Issue ↔ workflow binding state
-- ============================================================================

-- name: SetIssueWorkflowState :exec
-- Updates the issue's bound workflow_id and workflow_node_id atomically.
-- Workspace-guarded.
UPDATE issue SET
    workflow_id = sqlc.narg('workflow_id'),
    workflow_node_id = sqlc.narg('workflow_node_id'),
    updated_at = now()
WHERE id = sqlc.arg('id')::uuid
  AND workspace_id = sqlc.arg('workspace_id')::uuid;

-- name: GetIssueWorkflowState :one
SELECT workflow_id, workflow_node_id
FROM issue
WHERE id = $1 AND workspace_id = $2;

-- name: ListIssueIDsAtNode :many
SELECT id FROM issue
WHERE workspace_id = $1 AND workflow_node_id = $2;

-- name: CreateWorkflowTransition :one
INSERT INTO workflow_transition (
    issue_id, workflow_id, from_node_id, to_node_id, actor_type, actor_id, reason
) VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: ListWorkflowTransitionsForIssue :many
SELECT * FROM workflow_transition
WHERE issue_id = $1
ORDER BY created_at DESC;
