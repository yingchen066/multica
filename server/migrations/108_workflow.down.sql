-- Reverse 108_workflow.up.sql.

ALTER TABLE issue_label DROP COLUMN IF EXISTS is_system;
ALTER TABLE issue_label DROP COLUMN IF EXISTS workflow_node_id;

ALTER TABLE issue DROP COLUMN IF EXISTS workflow_node_id;
ALTER TABLE issue DROP COLUMN IF EXISTS workflow_id;

DROP TABLE IF EXISTS workflow_auto_bind;
DROP TABLE IF EXISTS workflow_transition;
DROP TABLE IF EXISTS workflow_edge;
-- workflow.entry_node_id FK references workflow_node; drop the constraint
-- before workflow_node so the table drop doesn't fail.
ALTER TABLE workflow DROP CONSTRAINT IF EXISTS workflow_entry_node_fk;
DROP TABLE IF EXISTS workflow_node;
DROP TABLE IF EXISTS workflow;
