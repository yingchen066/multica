-- Trigger-level precheck: allow a trigger to gate dispatch behind a script
-- whose exit code decides whether the autopilot actually fires. Motivation:
-- scheduled / webhook-driven autopilots today always reach the agent, even
-- when there is nothing to do — burning tokens on a model call whose only
-- output is "nothing changed, no action needed". A precheck lets the trigger
-- short-circuit cheaply (curl + jq, a SQL count, an `is it Monday?` test)
-- and, when it does pass, feed its stdout to the agent as the run's
-- trigger_payload so the model gets the precheck's findings inline without
-- re-fetching them via a tool call.
--
-- v1 ships only `shell` as a precheck_kind, executed inside the multica
-- server process behind a hard env-var opt-in
-- (MULTICA_ALLOW_SERVER_SHELL_PRECHECK). This is NOT a sandbox — anyone
-- with workspace-admin rights who has the env flag flipped on can run
-- arbitrary commands as the server user. The opt-in defaults off and is
-- documented in .env.example. A future migration may add a `runtime` kind
-- routed through the daemon WS once that channel grows a sync RPC layer.
--
-- precheck_config is JSONB to keep the per-kind shape flexible. For `shell`
-- the shape is {script, timeout_ms, max_output_bytes}; for `none` (default)
-- it is an empty object. The handler validates the per-kind shape at
-- create/update time — no DB CHECK constraint here because the validation
-- depends on env state and applies a syntactic blacklist that has no
-- meaningful expression in SQL.

ALTER TABLE autopilot_trigger
    ADD COLUMN precheck_kind TEXT NOT NULL DEFAULT 'none'
        CHECK (precheck_kind IN ('none', 'shell')),
    ADD COLUMN precheck_config JSONB NOT NULL DEFAULT '{}'::jsonb;
