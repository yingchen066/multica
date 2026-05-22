"use client";

import { cn } from "@multica/ui/lib/utils";
import type {
  AutopilotPrecheckKind,
  PrecheckRequest,
  ShellPrecheckConfig,
} from "@multica/core/types";
import { useT } from "../../i18n";

// ----------------------------------------------------------------------------
// Local editor state — a normalised, never-undefined shape so the UI doesn't
// need to handle partial config / missing fields. Mirrors PrecheckRequest +
// ShellPrecheckConfig from @multica/core/types.
// ----------------------------------------------------------------------------

export interface PrecheckEditorValue {
  kind: AutopilotPrecheckKind;
  shell: ShellPrecheckConfig;
}

const DEFAULT_TIMEOUT_MS = 5_000;
const DEFAULT_MAX_OUTPUT_BYTES = 64 * 1024;

export function emptyPrecheckEditorValue(): PrecheckEditorValue {
  return {
    kind: "none",
    shell: {
      script: "",
      timeout_ms: DEFAULT_TIMEOUT_MS,
      max_output_bytes: DEFAULT_MAX_OUTPUT_BYTES,
    },
  };
}

// fromTrigger seeds the editor from the server's existing trigger state.
// Tolerates missing precheck fields (older servers) by falling back to
// "none" — matches the API drift rules in CLAUDE.md.
export function precheckEditorValueFromTrigger(t: {
  precheck_kind?: AutopilotPrecheckKind;
  precheck_config?: ShellPrecheckConfig | Record<string, unknown> | null;
}): PrecheckEditorValue {
  const base = emptyPrecheckEditorValue();
  const kind = t.precheck_kind ?? "none";
  if (kind === "shell") {
    const cfg = (t.precheck_config ?? {}) as Partial<ShellPrecheckConfig>;
    return {
      kind: "shell",
      shell: {
        script: typeof cfg.script === "string" ? cfg.script : "",
        timeout_ms:
          typeof cfg.timeout_ms === "number" && cfg.timeout_ms > 0
            ? cfg.timeout_ms
            : DEFAULT_TIMEOUT_MS,
        max_output_bytes:
          typeof cfg.max_output_bytes === "number" && cfg.max_output_bytes > 0
            ? cfg.max_output_bytes
            : DEFAULT_MAX_OUTPUT_BYTES,
      },
    };
  }
  return base;
}

// toRequest builds the wire shape the server's CreateAutopilotTriggerRequest
// expects. Returns null when the editor is in its "no change" state (kind=none
// AND an empty editor) so callers can omit the precheck field entirely instead
// of explicitly sending kind=none (which the server treats as "clear back to
// default"). On edit, callers should always send the value — null only makes
// sense when the user never opened the precheck section.
export function precheckEditorValueToRequest(
  value: PrecheckEditorValue,
): PrecheckRequest | null {
  if (value.kind === "none") {
    return { kind: "none" };
  }
  return {
    kind: "shell",
    config: {
      script: value.shell.script,
      timeout_ms: value.shell.timeout_ms,
      max_output_bytes: value.shell.max_output_bytes,
    },
  };
}

// Validation that mirrors the server-side check, used to surface inline errors
// before the create / update request is sent. The server is still the source
// of truth — this just avoids a roundtrip for the obvious case.
export function validatePrecheckEditorValue(value: PrecheckEditorValue): string | null {
  if (value.kind === "shell" && value.shell.script.trim() === "") {
    return "script_required";
  }
  return null;
}

// ----------------------------------------------------------------------------
// UI component
// ----------------------------------------------------------------------------

export function PrecheckConfigSection({
  value,
  onChange,
  serverAllowsShell,
  // When the precheck was authored under a previous policy state but is now
  // unavailable (e.g. operator turned MULTICA_ALLOW_SERVER_SHELL_PRECHECK off),
  // we still render the editor so the user can see / clear it — but show the
  // "policy disabled now" banner.
  policyDisabledNow,
}: {
  value: PrecheckEditorValue;
  onChange: (next: PrecheckEditorValue) => void;
  serverAllowsShell: boolean;
  policyDisabledNow?: boolean;
}) {
  const { t } = useT("autopilots");

  const setKind = (kind: AutopilotPrecheckKind) => {
    if (kind === "shell" && !serverAllowsShell) return;
    onChange({ ...value, kind });
  };

  const setShell = (patch: Partial<ShellPrecheckConfig>) =>
    onChange({ ...value, shell: { ...value.shell, ...patch } });

  return (
    <div className="space-y-3 border-t pt-3">
      <div>
        <p className="text-sm font-medium">{t(($) => $.precheck.section_title)}</p>
        <p className="text-xs text-muted-foreground mt-1">
          {t(($) => $.precheck.section_hint)}
        </p>
      </div>

      {/* Kind toggle */}
      <div>
        <label className="text-xs text-muted-foreground">{t(($) => $.precheck.kind_label)}</label>
        <div className="flex gap-1 mt-1">
          <KindOption
            active={value.kind === "none"}
            label={t(($) => $.precheck.kind_none)}
            onClick={() => setKind("none")}
          />
          <KindOption
            active={value.kind === "shell"}
            label={t(($) => $.precheck.kind_shell)}
            onClick={() => setKind("shell")}
            disabled={!serverAllowsShell}
            title={
              !serverAllowsShell ? t(($) => $.precheck.unavailable_server) : undefined
            }
          />
        </div>
      </div>

      {value.kind === "shell" && (
        <div className="space-y-3">
          {policyDisabledNow && (
            <div className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
              {t(($) => $.precheck.unavailable_now)}
            </div>
          )}
          {!serverAllowsShell && (
            <div className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
              {t(($) => $.precheck.unavailable_server)}
            </div>
          )}

          <div>
            <label className="text-xs text-muted-foreground">
              {t(($) => $.precheck.shell.script_label)}
            </label>
            <textarea
              value={value.shell.script}
              onChange={(e) => setShell({ script: e.target.value })}
              placeholder={t(($) => $.precheck.shell.script_placeholder)}
              rows={8}
              spellCheck={false}
              className="mt-1 w-full rounded-md border bg-background px-3 py-2 text-xs font-mono outline-none focus:ring-1 focus:ring-ring resize-y"
            />
            <p className="text-xs text-muted-foreground mt-1">
              {t(($) => $.precheck.shell.script_hint)}
            </p>
          </div>

          <div className="flex gap-3">
            <div className="w-36">
              <label className="text-xs text-muted-foreground">
                {t(($) => $.precheck.shell.timeout_label)}
              </label>
              <input
                type="number"
                min={100}
                step={100}
                value={value.shell.timeout_ms ?? DEFAULT_TIMEOUT_MS}
                onChange={(e) =>
                  setShell({
                    timeout_ms: Math.max(100, parseInt(e.target.value, 10) || DEFAULT_TIMEOUT_MS),
                  })
                }
                className="mt-1 w-full rounded-md border bg-background px-3 py-2 text-sm font-mono outline-none focus:ring-1 focus:ring-ring"
              />
            </div>
            <div className="w-44">
              <label className="text-xs text-muted-foreground">
                {t(($) => $.precheck.shell.max_output_label)}
              </label>
              <input
                type="number"
                min={1024}
                step={1024}
                value={value.shell.max_output_bytes ?? DEFAULT_MAX_OUTPUT_BYTES}
                onChange={(e) =>
                  setShell({
                    max_output_bytes: Math.max(
                      1024,
                      parseInt(e.target.value, 10) || DEFAULT_MAX_OUTPUT_BYTES,
                    ),
                  })
                }
                className="mt-1 w-full rounded-md border bg-background px-3 py-2 text-sm font-mono outline-none focus:ring-1 focus:ring-ring"
              />
            </div>
          </div>

          {/* Standing security warning — non-dismissable on purpose. The
              comment block in precheck/shell.go spells out the threat model
              in detail; the UI surfaces the user-visible summary. */}
          <div className="rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2">
            <p className="text-xs font-medium text-destructive">
              {t(($) => $.precheck.shell.danger_title)}
            </p>
            <p className="text-xs text-muted-foreground mt-1">
              {t(($) => $.precheck.shell.danger_body)}
            </p>
          </div>
        </div>
      )}
    </div>
  );
}

function KindOption({
  active,
  label,
  onClick,
  disabled,
  title,
}: {
  active: boolean;
  label: string;
  onClick: () => void;
  disabled?: boolean;
  title?: string;
}) {
  return (
    <button
      type="button"
      onClick={disabled ? undefined : onClick}
      disabled={disabled}
      title={title}
      className={cn(
        "rounded-md px-3 py-1.5 text-xs font-medium transition-colors",
        active
          ? "bg-foreground text-background"
          : "bg-muted text-muted-foreground hover:text-foreground",
        disabled && "opacity-50 cursor-not-allowed hover:text-muted-foreground",
      )}
    >
      {label}
    </button>
  );
}
