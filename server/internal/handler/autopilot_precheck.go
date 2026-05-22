package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/multica-ai/multica/server/internal/precheck"
)

// PrecheckRequest is the optional sub-object on autopilot_trigger
// create / update bodies. Nil ↔ "do not change precheck"; { kind:
// "none" } explicitly clears any existing precheck. Splitting kind /
// config keeps the request schema flat enough for the frontend's
// zod parser while still letting the server validate the per-kind
// shape inside Config.
type PrecheckRequest struct {
	Kind   string          `json:"kind"`
	Config json.RawMessage `json:"config"`
}

// precheckKindAvailable reflects the server policy gate. Used by
// triggerToResponse so the UI can show a "disabled by server" warning
// instead of silently failing on dispatch. kind=none is always
// available (it doesn't run anything).
func (h *Handler) precheckKindAvailable(kind string) bool {
	switch kind {
	case "", "none":
		return true
	case "shell":
		return h.cfg.Precheck.AllowServerShell
	default:
		// Unknown kind in the DB shouldn't be marked "available" — the
		// dispatcher would reject it anyway with an unknown-kind error.
		return false
	}
}

// resolveTriggerPrecheck normalises a PrecheckRequest into the
// (kind, configJSON) pair the sqlc params take. Returns ("none",
// []byte("{}"), nil) when req is nil (caller didn't touch the field)
// or when kind is explicitly "none". Returns an error with a stable
// HTTP-400 message when:
//   - kind is unknown
//   - kind=shell but Config.AllowServerShell is false
//   - kind=shell but the config shape is invalid (empty script,
//     timeout out of range, etc.)
//   - kind=shell but the script trips ShellScriptBlacklisted
//
// The error strings are stable across the create + update handlers so
// the UI can show identical wording in both contexts.
func resolveTriggerPrecheck(cfg precheck.Config, req *PrecheckRequest) (kind string, configJSON []byte, err error) {
	if req == nil || req.Kind == "" || req.Kind == "none" {
		return "none", []byte("{}"), nil
	}
	switch req.Kind {
	case "shell":
		if !cfg.AllowServerShell {
			return "", nil, errors.New("shell prechecks are disabled by server policy (MULTICA_ALLOW_SERVER_SHELL_PRECHECK is not set); contact the workspace admin to enable it")
		}
		shellCfg, err := normaliseShellPrecheckConfig(cfg, req.Config)
		if err != nil {
			return "", nil, err
		}
		if err := precheck.ShellScriptBlacklisted(shellCfg.Script); err != nil {
			return "", nil, err
		}
		out, err := json.Marshal(shellCfg)
		if err != nil {
			return "", nil, fmt.Errorf("encode precheck config: %w", err)
		}
		return "shell", out, nil
	default:
		return "", nil, fmt.Errorf("unknown precheck kind %q (allowed: none, shell)", req.Kind)
	}
}

// normaliseShellPrecheckConfig parses + validates the raw JSON config
// the user sent in and clamps it against the server caps. Returns a
// canonical struct so the stored config has predictable defaults
// filled in — the evaluator already clamps, but storing the
// post-clamp values means run-detail UI shows what will actually run.
func normaliseShellPrecheckConfig(cfg precheck.Config, raw json.RawMessage) (precheck.ShellRequest, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return precheck.ShellRequest{}, errors.New("shell precheck config is required")
	}
	var sr precheck.ShellRequest
	if err := json.Unmarshal(raw, &sr); err != nil {
		return precheck.ShellRequest{}, fmt.Errorf("precheck config: %w", err)
	}
	sr.Script = strings.TrimRight(sr.Script, " \n\r\t")
	if strings.TrimSpace(sr.Script) == "" {
		return precheck.ShellRequest{}, errors.New("shell precheck script is required")
	}
	// Clamp timeout. Negative / zero falls back to default; over-cap
	// clamps to the server max. Both are stored so the UI shows what
	// will actually run, not what the user typed.
	if sr.TimeoutMs <= 0 {
		sr.TimeoutMs = int64(cfg.DefaultTimeout.Milliseconds())
	}
	if maxMs := int64(cfg.MaxTimeout.Milliseconds()); sr.TimeoutMs > maxMs {
		sr.TimeoutMs = maxMs
	}
	// Same treatment for output cap.
	if sr.MaxOutputBytes <= 0 {
		sr.MaxOutputBytes = cfg.MaxOutputBytes
	}
	if sr.MaxOutputBytes > cfg.MaxOutputBytes {
		sr.MaxOutputBytes = cfg.MaxOutputBytes
	}
	return sr, nil
}
