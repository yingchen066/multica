package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Outcome is the verdict a single precheck evaluation returns to the
// AutopilotService. The contract is intentionally narrow so the service
// layer can act on it without re-parsing precheck internals.
//
//	┌──────────────────┬────────────────────────────────────────────┐
//	│ Field            │ Meaning                                    │
//	├──────────────────┼────────────────────────────────────────────┤
//	│ Pass             │ true → service should call DispatchAutopilot │
//	│                  │ false → service should record a skipped run │
//	│ DispatchPayload  │ JSON envelope to set on autopilot_run.trigger_payload │
//	│                  │ when Pass=true. Replaces the caller's stdin │
//	│                  │ — for shell prechecks it wraps stdout so   │
//	│                  │ the agent sees the script's findings.      │
//	│ SkipReason       │ human-readable failure_reason for skipped  │
//	│                  │ runs. Already prefixed with kind hint      │
//	│                  │ ("precheck shell exit 1: …") so the run    │
//	│                  │ list shows the cause at a glance.          │
//	│ AuditPayload     │ JSON envelope to record on autopilot_run.  │
//	│                  │ trigger_payload even when Pass=false, so   │
//	│                  │ the run-detail UI can show what the        │
//	│                  │ precheck returned. nil when there's nothing│
//	│                  │ to show (kind=none).                       │
//	└──────────────────┴────────────────────────────────────────────┘
//
// The split between DispatchPayload and AuditPayload exists because
// Pass=true and Pass=false store payloads in semantically different
// places (the agent's prompt vs. the run-history dialog), but they
// share the same JSONB column. Callers pick the right one based on
// Pass.
type Outcome struct {
	Pass            bool
	DispatchPayload []byte
	SkipReason      string
	AuditPayload    []byte
}

// Evaluator runs precheck logic for a single trigger. Constructed once
// at startup with a server Config and reused across all triggers; per-
// trigger config is passed in to each Evaluate call.
type Evaluator struct {
	Config Config
}

// NewEvaluator returns an Evaluator that uses cfg for all executions.
// Pass DefaultConfig() merged with env overrides from the router.
func NewEvaluator(cfg Config) *Evaluator {
	return &Evaluator{Config: cfg}
}

// Evaluate decides whether a trigger should fire. kind is the
// precheck_kind column value; configJSON is the precheck_config JSONB
// bytes. stdin is the upstream payload (for webhook sources, the
// normalised envelope bytes; for schedule sources, nil).
//
// kind='none' is the no-op happy path: Pass=true with the stdin
// passed through unchanged so the dispatch chain stays uniform. This
// is the case for every trigger that hasn't opted in.
//
// kind='shell' is the only other v1 value. Anything else returns an
// error rather than skipping — an unknown kind in the DB is a config
// drift, not a runtime condition, and should be loud.
func (e *Evaluator) Evaluate(ctx context.Context, kind string, configJSON []byte, stdin []byte) (Outcome, error) {
	switch kind {
	case "", "none":
		return Outcome{
			Pass:            true,
			DispatchPayload: stdin,
		}, nil
	case "shell":
		return e.evaluateShell(ctx, configJSON, stdin)
	default:
		return Outcome{}, fmt.Errorf("unknown precheck kind %q", kind)
	}
}

func (e *Evaluator) evaluateShell(ctx context.Context, configJSON []byte, stdin []byte) (Outcome, error) {
	if !e.Config.AllowServerShell {
		// Don't error — the trigger row exists from a previous policy
		// state, and erroring would surface as "failed" instead of
		// "skipped", which would feed the failure-monitor and possibly
		// auto-pause an autopilot whose only crime is being on the wrong
		// server. Skip with a clear reason; ops can re-enable when ready.
		return Outcome{
			Pass:       false,
			SkipReason: "precheck skipped: shell prechecks disabled by server policy (MULTICA_ALLOW_SERVER_SHELL_PRECHECK=0)",
		}, nil
	}

	var req ShellRequest
	if len(configJSON) == 0 || string(configJSON) == "null" {
		return Outcome{}, errors.New("shell precheck has no config")
	}
	if err := json.Unmarshal(configJSON, &req); err != nil {
		return Outcome{}, fmt.Errorf("shell precheck config: %w", err)
	}

	res, err := ExecuteShell(ctx, e.Config, req, stdin)
	if err != nil {
		// Hard execution error (binary missing, fork failed). Surface
		// as a skip with the underlying error so the run-detail UI can
		// show the operator what went wrong.
		return Outcome{
			Pass:         false,
			SkipReason:   fmt.Sprintf("precheck shell error: %v", err),
			AuditPayload: shellAuditPayload(req, res, err.Error()),
		}, nil
	}

	if res.TimedOut {
		return Outcome{
			Pass:         false,
			SkipReason:   fmt.Sprintf("precheck shell timed out after %s", res.Duration.Truncate(time.Millisecond)),
			AuditPayload: shellAuditPayload(req, res, ""),
		}, nil
	}

	if !res.Passed {
		return Outcome{
			Pass:         false,
			SkipReason:   fmt.Sprintf("precheck shell exit %d: %s", res.ExitCode, truncForReason(res.Stderr)),
			AuditPayload: shellAuditPayload(req, res, ""),
		}, nil
	}

	// Pass: wrap stdout into a WebhookEnvelope-shaped payload so the
	// downstream dispatch path (which already knows how to render
	// webhook envelopes in issue descriptions / task prompts) treats
	// precheck output the same way it treats webhook input. Parse the
	// stdout as JSON first; if it doesn't parse, embed the raw string
	// under eventPayload so non-JSON precheck outputs still flow.
	payload := shellDispatchPayload(req, res)
	return Outcome{
		Pass:            true,
		DispatchPayload: payload,
		AuditPayload:    payload,
	}, nil
}

// shellDispatchPayload wraps the precheck's stdout into the envelope
// shape the dispatch path expects. event = "precheck.shell" lets the
// agent prompt distinguish it from real webhook events. The `precheck`
// sub-object surfaces the audit fields (exit_code, duration_ms, capped
// flags) so they show up in the run-detail UI without a separate query.
func shellDispatchPayload(req ShellRequest, res ShellResult) []byte {
	var eventPayload any
	stdout := res.Stdout
	if len(stdout) > 0 {
		var parsed any
		if err := json.Unmarshal(stdout, &parsed); err == nil {
			eventPayload = parsed
		} else {
			// Trim trailing newline so the run-detail UI doesn't render
			// a stray empty line under the payload. Other whitespace is
			// preserved — script authors sometimes care.
			eventPayload = string(stdout[:trimTrailingNewline(stdout)])
		}
	}
	envelope := map[string]any{
		"event":        "precheck.shell",
		"eventPayload": eventPayload,
		"request":      nil,
		"precheck": map[string]any{
			"exit_code":     res.ExitCode,
			"duration_ms":   res.Duration.Milliseconds(),
			"stdout_capped": res.OutputCapped,
			"stderr_capped": res.ErrCapped,
		},
	}
	b, err := json.Marshal(envelope)
	if err != nil {
		// json.Marshal on a map[string]any with primitive values won't
		// realistically fail. Fall back to an empty envelope rather
		// than panicking the dispatch.
		return []byte(`{"event":"precheck.shell","eventPayload":null,"request":null}`)
	}
	return b
}

// shellAuditPayload is the same shape as shellDispatchPayload but
// includes stderr (useful for debugging a failing precheck) and any
// hard-error message. Used when Pass=false; the run-detail UI shows
// it so operators can see why the precheck rejected the trigger.
func shellAuditPayload(req ShellRequest, res ShellResult, hardError string) []byte {
	envelope := map[string]any{
		"event":   "precheck.shell",
		"request": nil,
		"precheck": map[string]any{
			"exit_code":     res.ExitCode,
			"duration_ms":   res.Duration.Milliseconds(),
			"timed_out":     res.TimedOut,
			"stdout_capped": res.OutputCapped,
			"stderr_capped": res.ErrCapped,
			"stdout":        string(res.Stdout),
			"stderr":        string(res.Stderr),
		},
	}
	if hardError != "" {
		envelope["error"] = hardError
	}
	b, err := json.Marshal(envelope)
	if err != nil {
		return nil
	}
	return b
}

func trimTrailingNewline(b []byte) int {
	n := len(b)
	for n > 0 && (b[n-1] == '\n' || b[n-1] == '\r') {
		n--
	}
	return n
}

// truncForReason limits the stderr fragment embedded in failure_reason.
// The run list shows failure_reason inline; a 4 KiB stderr would push
// every row out of frame. 256 chars is enough for a useful preview.
func truncForReason(b []byte) string {
	const max = 256
	s := string(b)
	// Stderr is multi-line by convention; flatten newlines so the
	// preview reads as a single line in the run list.
	s = compactWhitespace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func compactWhitespace(s string) string {
	out := make([]byte, 0, len(s))
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\n' || c == '\r' || c == '\t' || c == ' ' {
			if !prevSpace {
				out = append(out, ' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		out = append(out, c)
	}
	// Trim leading/trailing single space we may have introduced.
	if len(out) > 0 && out[0] == ' ' {
		out = out[1:]
	}
	if len(out) > 0 && out[len(out)-1] == ' ' {
		out = out[:len(out)-1]
	}
	return string(out)
}
