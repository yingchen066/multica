/**
 * Workflow / DAG types.
 *
 * A Workflow is a workspace-scoped DAG of nodes connected by directed edges.
 * Each node has a mirror Label so an issue's current node appears in the
 * standard label chips/board grouping without bespoke rendering.
 *
 * V1 (kanban-style): nodes are stages, edges are allowed transitions, no
 * fork/join/gateway conditions. The server enforces the DAG (no cycles) and
 * rejects any transition that doesn't follow an existing edge.
 */

export type WorkflowNodeType = "start" | "task" | "end";

export interface WorkflowNode {
  id: string;
  workflow_id: string;
  /** Stable per-workflow identifier (lowercase, e.g. "review"). */
  key: string;
  name: string;
  /** Normalized lowercase hex (mirrored onto the system label). */
  color: string;
  node_type: WorkflowNodeType;
  /** Free-form per-node config: auto_assignee_*, due_offset_days, etc. */
  config: Record<string, unknown>;
  position_x: number;
  position_y: number;
  created_at: string;
  updated_at: string;
}

export interface WorkflowEdge {
  id: string;
  workflow_id: string;
  from_node_id: string;
  to_node_id: string;
  created_at: string;
}

export interface Workflow {
  id: string;
  workspace_id: string;
  name: string;
  description: string | null;
  /** UUID of the node new issues land on when bound. May be null until set. */
  entry_node_id: string | null;
  is_active: boolean;
  created_at: string;
  updated_at: string;
  nodes: WorkflowNode[];
  edges: WorkflowEdge[];
}

export type WorkflowAutoBindKind = "project" | "label";

export interface WorkflowAutoBindRule {
  id: string;
  workspace_id: string;
  workflow_id: string;
  kind: WorkflowAutoBindKind;
  target_id: string;
  created_at: string;
}

export interface WorkflowTransition {
  id: string;
  issue_id: string;
  workflow_id: string;
  from_node_id: string | null;
  to_node_id: string | null;
  actor_type: "member" | "agent" | "system";
  actor_id: string | null;
  reason: string | null;
  created_at: string;
}

/**
 * Summary attached to an issue: which workflow it follows, the current node,
 * and the set of transition targets (outgoing edges from the current node).
 * Returned by the per-issue workflow endpoint.
 */
export interface IssueWorkflowSummary {
  workflow_id: string;
  workflow_name: string;
  current_node: WorkflowNode | null;
  allowed_next: WorkflowNode[];
  is_terminal: boolean;
}

// ---------------------------------------------------------------------------
// Request payloads
// ---------------------------------------------------------------------------

export interface WorkflowNodeInput {
  /** Present on update for an existing node; absent on create. */
  id?: string;
  key: string;
  name: string;
  color: string;
  node_type: WorkflowNodeType;
  config?: Record<string, unknown>;
  position_x?: number;
  position_y?: number;
}

export interface WorkflowEdgeInput {
  /** Node key (NOT id). Lets the client reference a node created in the same payload. */
  from: string;
  to: string;
}

export interface CreateWorkflowRequest {
  name: string;
  description?: string | null;
  is_active?: boolean;
  nodes: WorkflowNodeInput[];
  edges: WorkflowEdgeInput[];
  /** Defaults to the first start-typed node, or the first node. */
  entry_node_key?: string;
}

export interface UpdateWorkflowRequest {
  name?: string;
  description?: string | null;
  is_active?: boolean;
  nodes?: WorkflowNodeInput[];
  edges?: WorkflowEdgeInput[];
  entry_node_key?: string;
}

export interface BindIssueWorkflowRequest {
  workflow_id: string;
  node_id?: string;
  reason?: string;
}

export interface TransitionIssueWorkflowRequest {
  to_node_id: string;
  reason?: string;
}

export interface CreateAutoBindRuleRequest {
  workflow_id: string;
  kind: WorkflowAutoBindKind;
  target_id: string;
}

export interface ListWorkflowsResponse {
  workflows: Workflow[];
  total: number;
}

export interface ListAutoBindRulesResponse {
  rules: WorkflowAutoBindRule[];
  total: number;
}
