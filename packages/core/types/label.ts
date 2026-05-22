/**
 * Issue labels — workspace-scoped, applied as many-to-many to issues.
 *
 * Labels are lightweight metadata (name + color) distinct from projects:
 * projects group related work, labels are cross-cutting tags (bug, feature,
 * performance, …). Colors are normalized to lowercase `#RRGGBB`.
 */
export interface Label {
  id: string;
  workspace_id: string;
  name: string;
  /** Normalized lowercase hex color, e.g. `#3b82f6`. */
  color: string;
  created_at: string;
  updated_at: string;
  /**
   * Workflow node this label mirrors, if any. Set by the server when a
   * workflow node is created; the user-facing label API rejects edits to
   * these rows. UI uses this to render a workflow chip variant.
   */
  workflow_node_id?: string | null;
  is_system?: boolean;
}

export interface CreateLabelRequest {
  name: string;
  color: string;
}

export interface UpdateLabelRequest {
  name?: string;
  color?: string;
}

export interface ListLabelsResponse {
  labels: Label[];
  total: number;
}

export interface IssueLabelsResponse {
  labels: Label[];
}
