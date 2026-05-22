package precheck

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEvaluateNoneIsPassThrough(t *testing.T) {
	ev := NewEvaluator(DefaultConfig())
	stdin := []byte(`{"some":"payload"}`)
	out, err := ev.Evaluate(context.Background(), "none", nil, stdin)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Pass {
		t.Fatalf("none kind must always pass")
	}
	if string(out.DispatchPayload) != string(stdin) {
		t.Fatalf("none kind must pass stdin through unchanged, got %q", out.DispatchPayload)
	}
	if out.AuditPayload != nil {
		t.Fatalf("none kind must not emit an audit payload, got %q", out.AuditPayload)
	}
}

func TestEvaluateEmptyKindBehavesLikeNone(t *testing.T) {
	ev := NewEvaluator(DefaultConfig())
	out, err := ev.Evaluate(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Pass {
		t.Fatalf("empty kind must pass through")
	}
}

func TestEvaluateUnknownKindIsHardError(t *testing.T) {
	ev := NewEvaluator(DefaultConfig())
	_, err := ev.Evaluate(context.Background(), "magic-future-kind", nil, nil)
	if err == nil {
		t.Fatalf("unknown kind must error so the operator notices the drift")
	}
}

func TestEvaluateShellDisabledByServerPolicySkips(t *testing.T) {
	// Server policy off (AllowServerShell=false) — must produce a
	// SKIP, not an error. Skips don't feed the failure monitor;
	// errors do, and we don't want to auto-pause an autopilot just
	// because someone toggled the env flag off.
	cfg := DefaultConfig()
	cfg.AllowServerShell = false
	ev := NewEvaluator(cfg)
	cfgJSON, _ := json.Marshal(ShellRequest{Script: "exit 0"})
	out, err := ev.Evaluate(context.Background(), "shell", cfgJSON, nil)
	if err != nil {
		t.Fatalf("server-policy-off must not error, got %v", err)
	}
	if out.Pass {
		t.Fatalf("expected Pass=false when policy off, got %+v", out)
	}
	if !strings.Contains(out.SkipReason, "disabled") {
		t.Fatalf("expected skip reason to mention 'disabled', got %q", out.SkipReason)
	}
}

func TestEvaluateShellEmptyConfigIsHardError(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AllowServerShell = true
	ev := NewEvaluator(cfg)
	_, err := ev.Evaluate(context.Background(), "shell", nil, nil)
	if err == nil {
		t.Fatalf("nil config for shell kind must be a hard error (it indicates handler-level validation failed)")
	}
}

func TestEvaluateShellPassWrapsStdoutAsEnvelope(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := DefaultConfig()
	cfg.AllowServerShell = true
	cfg.DefaultTimeout = 3 * time.Second
	ev := NewEvaluator(cfg)
	req := MustMarshalShellRequest(ShellRequest{Script: `echo '{"new_prs":3}'`})
	out, err := ev.Evaluate(context.Background(), "shell", req, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Pass {
		t.Fatalf("want Pass=true, got %+v", out)
	}
	// DispatchPayload must be a valid envelope with the precheck stdout
	// parsed as JSON.
	var envelope map[string]any
	if err := json.Unmarshal(out.DispatchPayload, &envelope); err != nil {
		t.Fatalf("dispatch payload not valid JSON: %v", err)
	}
	if envelope["event"] != "precheck.shell" {
		t.Fatalf("expected event=precheck.shell, got %v", envelope["event"])
	}
	payload, ok := envelope["eventPayload"].(map[string]any)
	if !ok {
		t.Fatalf("expected eventPayload to be parsed JSON object, got %T", envelope["eventPayload"])
	}
	if payload["new_prs"].(float64) != 3 {
		t.Fatalf("expected eventPayload.new_prs=3, got %v", payload)
	}
	pre, ok := envelope["precheck"].(map[string]any)
	if !ok {
		t.Fatalf("expected precheck audit sub-object")
	}
	if pre["exit_code"].(float64) != 0 {
		t.Fatalf("expected exit_code=0, got %v", pre["exit_code"])
	}
}

func TestEvaluateShellPassPreservesNonJsonStdoutAsString(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := DefaultConfig()
	cfg.AllowServerShell = true
	ev := NewEvaluator(cfg)
	req := MustMarshalShellRequest(ShellRequest{Script: `echo "plain text findings"`})
	out, err := ev.Evaluate(context.Background(), "shell", req, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Pass {
		t.Fatalf("want Pass=true")
	}
	var envelope map[string]any
	json.Unmarshal(out.DispatchPayload, &envelope)
	if envelope["eventPayload"] != "plain text findings" {
		t.Fatalf("expected eventPayload to be string preserved, got %v", envelope["eventPayload"])
	}
}

func TestEvaluateShellFailIncludesStderrInReason(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := DefaultConfig()
	cfg.AllowServerShell = true
	ev := NewEvaluator(cfg)
	req := MustMarshalShellRequest(ShellRequest{Script: "echo something is wrong >&2; exit 2"})
	out, _ := ev.Evaluate(context.Background(), "shell", req, nil)
	if out.Pass {
		t.Fatalf("want Pass=false, got %+v", out)
	}
	if !strings.Contains(out.SkipReason, "exit 2") {
		t.Fatalf("expected skip reason to mention exit 2, got %q", out.SkipReason)
	}
	if !strings.Contains(out.SkipReason, "something is wrong") {
		t.Fatalf("expected stderr preview in skip reason, got %q", out.SkipReason)
	}
}

func TestEvaluateShellTimeoutSurfacedAsSkip(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := DefaultConfig()
	cfg.AllowServerShell = true
	cfg.DefaultTimeout = 100 * time.Millisecond
	cfg.MaxTimeout = 500 * time.Millisecond
	ev := NewEvaluator(cfg)
	req := MustMarshalShellRequest(ShellRequest{Script: "sleep 5"})
	out, err := ev.Evaluate(context.Background(), "shell", req, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Pass {
		t.Fatalf("want Pass=false on timeout")
	}
	if !strings.Contains(out.SkipReason, "timed out") {
		t.Fatalf("expected skip reason to mention timeout, got %q", out.SkipReason)
	}
}
