-- Workflow / DAG support.
--
-- An issue can be bound to a workflow (DAG of nodes with directed edges).
-- The issue's current node is mirrored onto a system label (is_system=true,
-- workflow_node_id FK) so existing label-aware UI (board grouping, filters,
-- chip rendering) reflects workflow position without bespoke code paths.
--
-- V1 (kanban-style): nodes are linear stages, edges are allowed transitions,
-- no fork/join/gateway conditions. The application enforces DAG (no cycles)
-- on workflow save via Kahn's algorithm.
--
-- Auto-binding: rows in workflow_auto_bind associate a workflow with a
-- trigger (project or label). On issue create, the server picks the first
-- matching trigger and binds the new issue to the workflow's entry_node.

CREATE TABLE workflow (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT,
    -- entry_node_id is set after the workflow's nodes are created (chicken/egg
    -- with FK). NULL means the workflow has no executable entry point yet.
    entry_node_id UUID,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Workspace-scoped, case-insensitive name uniqueness (mirrors issue_label).
CREATE UNIQUE INDEX workflow_workspace_name_lower_idx
    ON workflow (workspace_id, LOWER(name));

CREATE INDEX workflow_workspace_id_idx ON workflow (workspace_id);

CREATE TABLE workflow_node (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_id UUID NOT NULL REFERENCES workflow(id) ON DELETE CASCADE,
    -- Stable key per workflow (e.g., "design", "review"). Used by API payloads
    -- and as a join target for templated automations. Display name is name.
    key TEXT NOT NULL,
    name TEXT NOT NULL,
    -- Mirror label color (validated hex by the application layer).
    color TEXT NOT NULL,
    -- 'start' | 'task' | 'end'. 'start' nodes have no inbound edges; 'end'
    -- nodes have no outbound edges. Enforced by application validation.
    node_type TEXT NOT NULL DEFAULT 'task',
    -- Free-form config: auto_assignee_type, auto_assignee_id, due_offset_days, etc.
    config JSONB NOT NULL DEFAULT '{}',
    position_x INTEGER NOT NULL DEFAULT 0,
    position_y INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT workflow_node_type_check
        CHECK (node_type IN ('start', 'task', 'end')),
    CONSTRAINT workflow_node_config_object
        CHECK (jsonb_typeof(config) = 'object')
);

CREATE UNIQUE INDEX workflow_node_workflow_key_idx
    ON workflow_node (workflow_id, key);
CREATE INDEX workflow_node_workflow_id_idx ON workflow_node (workflow_id);

-- Now that workflow_node exists, add the deferred FK for workflow.entry_node_id.
ALTER TABLE workflow
    ADD CONSTRAINT workflow_entry_node_fk
    FOREIGN KEY (entry_node_id) REFERENCES workflow_node(id) ON DELETE SET NULL;

CREATE TABLE workflow_edge (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow_id UUID NOT NULL REFERENCES workflow(id) ON DELETE CASCADE,
    from_node_id UUID NOT NULL REFERENCES workflow_node(id) ON DELETE CASCADE,
    to_node_id UUID NOT NULL REFERENCES workflow_node(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- An edge cannot point at itself (cheap cycle guard; deeper cycle detection
    -- runs in the application layer on workflow save).
    CONSTRAINT workflow_edge_no_self_loop CHECK (from_node_id <> to_node_id)
);

CREATE UNIQUE INDEX workflow_edge_unique_idx
    ON workflow_edge (workflow_id, from_node_id, to_node_id);
CREATE INDEX workflow_edge_from_idx ON workflow_edge (from_node_id);
CREATE INDEX workflow_edge_to_idx ON workflow_edge (to_node_id);

CREATE TABLE workflow_transition (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    issue_id UUID NOT NULL REFERENCES issue(id) ON DELETE CASCADE,
    workflow_id UUID NOT NULL REFERENCES workflow(id) ON DELETE CASCADE,
    -- from_node_id is NULL on bind (no previous node); to_node_id is NULL on unbind.
    from_node_id UUID REFERENCES workflow_node(id) ON DELETE SET NULL,
    to_node_id UUID REFERENCES workflow_node(id) ON DELETE SET NULL,
    actor_type TEXT NOT NULL,
    actor_id UUID,
    reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT workflow_transition_actor_type_check
        CHECK (actor_type IN ('member', 'agent', 'system'))
);

CREATE INDEX workflow_transition_issue_idx
    ON workflow_transition (issue_id, created_at DESC);
CREATE INDEX workflow_transition_workflow_idx
    ON workflow_transition (workflow_id, created_at DESC);

-- Auto-bind rules. On issue create, the server scans matching rows here.
-- Unique (workspace_id, kind, target_id) ensures at most one workflow per
-- trigger; ordering ties are deterministic by created_at.
CREATE TABLE workflow_auto_bind (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
    workflow_id UUID NOT NULL REFERENCES workflow(id) ON DELETE CASCADE,
    -- 'project' → target_id is a project.id; 'label' → target_id is an issue_label.id.
    kind TEXT NOT NULL,
    target_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT workflow_auto_bind_kind_check CHECK (kind IN ('project', 'label'))
);

CREATE UNIQUE INDEX workflow_auto_bind_unique_idx
    ON workflow_auto_bind (workspace_id, kind, target_id);
CREATE INDEX workflow_auto_bind_workflow_idx
    ON workflow_auto_bind (workflow_id);

-- Issue extension: which workflow this issue follows, and where it sits in
-- the DAG. Both nullable; an issue without a workflow looks identical to today.
ALTER TABLE issue
    ADD COLUMN workflow_id UUID REFERENCES workflow(id) ON DELETE SET NULL,
    ADD COLUMN workflow_node_id UUID REFERENCES workflow_node(id) ON DELETE SET NULL;

CREATE INDEX issue_workflow_id_idx ON issue (workflow_id) WHERE workflow_id IS NOT NULL;
CREATE INDEX issue_workflow_node_id_idx ON issue (workflow_node_id) WHERE workflow_node_id IS NOT NULL;

-- Label extension: mark labels owned by the workflow system so they can be
-- excluded from user picker writes and rendered with a workflow chip in the UI.
-- A label with workflow_node_id set is the mirror label for that node; its
-- name/color is kept in sync by application code on node updates.
ALTER TABLE issue_label
    ADD COLUMN workflow_node_id UUID REFERENCES workflow_node(id) ON DELETE CASCADE,
    ADD COLUMN is_system BOOLEAN NOT NULL DEFAULT FALSE;

-- A node has at most one mirror label (one-to-one via the FK).
CREATE UNIQUE INDEX issue_label_workflow_node_idx
    ON issue_label (workflow_node_id) WHERE workflow_node_id IS NOT NULL;
