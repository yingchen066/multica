ALTER TABLE autopilot_trigger
    DROP COLUMN IF EXISTS precheck_kind,
    DROP COLUMN IF EXISTS precheck_config;
