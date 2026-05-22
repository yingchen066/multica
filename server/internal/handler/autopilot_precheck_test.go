package handler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/precheck"
)

func testPrecheckCfg(allow bool) precheck.Config {
	cfg := precheck.DefaultConfig()
	cfg.AllowServerShell = allow
	cfg.DefaultTimeout = 5 * time.Second
	cfg.MaxTimeout = 60 * time.Second
	cfg.MaxOutputBytes = 64 * 1024
	return cfg
}

func TestResolveTriggerPrecheckNilIsNone(t *testing.T) {
	kind, configJSON, err := resolveTriggerPrecheck(testPrecheckCfg(true), nil)
	if err != nil {
		t.Fatalf("nil precheck must succeed, got %v", err)
	}
	if kind != "none" {
		t.Fatalf("want kind=none, got %s", kind)
	}
	if string(configJSON) != "{}" {
		t.Fatalf("want config={}, got %s", configJSON)
	}
}

func TestResolveTriggerPrecheckExplicitNoneClears(t *testing.T) {
	kind, _, err := resolveTriggerPrecheck(testPrecheckCfg(true), &PrecheckRequest{Kind: "none"})
	if err != nil {
		t.Fatalf("explicit none must succeed, got %v", err)
	}
	if kind != "none" {
		t.Fatalf("want kind=none, got %s", kind)
	}
}

func TestResolveTriggerPrecheckShellRejectedWhenPolicyOff(t *testing.T) {
	_, _, err := resolveTriggerPrecheck(testPrecheckCfg(false), &PrecheckRequest{
		Kind:   "shell",
		Config: json.RawMessage(`{"script":"exit 0"}`),
	})
	if err == nil {
		t.Fatalf("shell kind must be rejected when AllowServerShell=false")
	}
	if !strings.Contains(err.Error(), "disabled by server policy") {
		t.Fatalf("error should explain the policy gate, got %q", err)
	}
}

func TestResolveTriggerPrecheckShellHappyPath(t *testing.T) {
	kind, configJSON, err := resolveTriggerPrecheck(testPrecheckCfg(true), &PrecheckRequest{
		Kind:   "shell",
		Config: json.RawMessage(`{"script":"echo ok"}`),
	})
	if err != nil {
		t.Fatalf("happy path must succeed, got %v", err)
	}
	if kind != "shell" {
		t.Fatalf("want kind=shell, got %s", kind)
	}
	var sr precheck.ShellRequest
	if err := json.Unmarshal(configJSON, &sr); err != nil {
		t.Fatalf("stored config must parse: %v", err)
	}
	if sr.Script != "echo ok" {
		t.Fatalf("want script preserved, got %q", sr.Script)
	}
	// Defaults must be filled in so the stored config reflects what
	// will actually run.
	if sr.TimeoutMs != 5000 {
		t.Fatalf("want TimeoutMs filled from DefaultTimeout, got %d", sr.TimeoutMs)
	}
	if sr.MaxOutputBytes != 64*1024 {
		t.Fatalf("want MaxOutputBytes filled, got %d", sr.MaxOutputBytes)
	}
}

func TestResolveTriggerPrecheckShellEmptyScriptIsRejected(t *testing.T) {
	for _, body := range []string{
		`{"script":""}`,
		`{"script":"   \n\t"}`,
		`{}`,
		`null`,
		``,
	} {
		_, _, err := resolveTriggerPrecheck(testPrecheckCfg(true), &PrecheckRequest{
			Kind:   "shell",
			Config: json.RawMessage(body),
		})
		if err == nil {
			t.Fatalf("empty/missing script must be rejected (body=%q)", body)
		}
	}
}

func TestResolveTriggerPrecheckShellTimeoutClampedAgainstMax(t *testing.T) {
	_, configJSON, err := resolveTriggerPrecheck(testPrecheckCfg(true), &PrecheckRequest{
		Kind:   "shell",
		Config: json.RawMessage(`{"script":"echo ok","timeout_ms":999999}`),
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	var sr precheck.ShellRequest
	json.Unmarshal(configJSON, &sr)
	if sr.TimeoutMs != 60_000 {
		t.Fatalf("want TimeoutMs clamped to MaxTimeout(60s), got %d", sr.TimeoutMs)
	}
}

func TestResolveTriggerPrecheckShellBlacklistRefusesObviousFootGun(t *testing.T) {
	_, _, err := resolveTriggerPrecheck(testPrecheckCfg(true), &PrecheckRequest{
		Kind:   "shell",
		Config: json.RawMessage(`{"script":"rm -rf /"}`),
	})
	if err == nil {
		t.Fatalf("blacklist must reject rm -rf /")
	}
	if !strings.Contains(err.Error(), "blacklist") {
		t.Fatalf("error must explain blacklist hit, got %q", err)
	}
}

func TestResolveTriggerPrecheckUnknownKindIsRejected(t *testing.T) {
	_, _, err := resolveTriggerPrecheck(testPrecheckCfg(true), &PrecheckRequest{Kind: "magic"})
	if err == nil {
		t.Fatalf("unknown kind must be rejected so frontend bugs surface")
	}
	if !strings.Contains(err.Error(), "allowed: none, shell") {
		t.Fatalf("error should list allowed kinds, got %q", err)
	}
}
