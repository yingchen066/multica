package precheck

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	cfg := DefaultConfig()
	cfg.AllowServerShell = true
	cfg.DefaultTimeout = 3 * time.Second
	cfg.MaxTimeout = 5 * time.Second
	return cfg
}

func skipIfNotPOSIX(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell precheck unit tests assume POSIX shell at /bin/sh")
	}
}

func TestExecuteShellExitZeroReturnsPassedTrue(t *testing.T) {
	skipIfNotPOSIX(t)
	res, err := ExecuteShell(context.Background(), testConfig(), ShellRequest{Script: "echo hello"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Passed {
		t.Fatalf("want Passed=true, got %+v", res)
	}
	if res.ExitCode != 0 {
		t.Fatalf("want ExitCode=0, got %d", res.ExitCode)
	}
	if !bytes.Contains(res.Stdout, []byte("hello")) {
		t.Fatalf("want stdout to contain hello, got %q", res.Stdout)
	}
}

func TestExecuteShellExitNonZeroReturnsPassedFalse(t *testing.T) {
	skipIfNotPOSIX(t)
	res, err := ExecuteShell(context.Background(), testConfig(), ShellRequest{Script: "echo nope >&2; exit 7"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Passed {
		t.Fatalf("want Passed=false, got %+v", res)
	}
	if res.ExitCode != 7 {
		t.Fatalf("want ExitCode=7, got %d", res.ExitCode)
	}
	if !bytes.Contains(res.Stderr, []byte("nope")) {
		t.Fatalf("want stderr to contain nope, got %q", res.Stderr)
	}
}

func TestExecuteShellTimeoutKillsRunaway(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := testConfig()
	cfg.DefaultTimeout = 200 * time.Millisecond
	start := time.Now()
	res, err := ExecuteShell(context.Background(), cfg, ShellRequest{Script: "sleep 10"}, nil)
	dur := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("want TimedOut=true, got %+v", res)
	}
	if res.Passed {
		t.Fatalf("want Passed=false on timeout, got %+v", res)
	}
	// WaitDelay is 2s, so we shouldn't be anywhere near 10s. Allow 4s
	// of slack for slow CI.
	if dur > 4*time.Second {
		t.Fatalf("timeout did not kill the script promptly: took %s", dur)
	}
}

func TestExecuteShellHonoursPerRequestTimeoutClamp(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := testConfig()
	cfg.MaxTimeout = 200 * time.Millisecond
	// Request 60s — should be clamped to MaxTimeout (200ms) before the
	// `sleep 10` blows past it.
	start := time.Now()
	res, _ := ExecuteShell(context.Background(), cfg, ShellRequest{Script: "sleep 10", TimeoutMs: 60_000}, nil)
	dur := time.Since(start)
	if !res.TimedOut {
		t.Fatalf("expected TimedOut=true with MaxTimeout clamp, got %+v", res)
	}
	if dur > 4*time.Second {
		t.Fatalf("MaxTimeout clamp not applied: took %s", dur)
	}
}

func TestExecuteShellStdinIsPipedToScript(t *testing.T) {
	skipIfNotPOSIX(t)
	res, err := ExecuteShell(context.Background(), testConfig(), ShellRequest{Script: "cat"}, []byte("payload-from-webhook"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Passed {
		t.Fatalf("want Passed=true, got %+v", res)
	}
	if !bytes.Contains(res.Stdout, []byte("payload-from-webhook")) {
		t.Fatalf("want stdin echoed in stdout, got %q", res.Stdout)
	}
}

func TestExecuteShellEnvIsScrubbed(t *testing.T) {
	skipIfNotPOSIX(t)
	// DATABASE_URL is the sentinel — set it in the test process and
	// confirm the script can't see it. If this passes, the scrubbing
	// is working at the os/exec level.
	t.Setenv("DATABASE_URL", "postgres://leak-canary")
	res, _ := ExecuteShell(context.Background(), testConfig(), ShellRequest{Script: "echo db=\"$DATABASE_URL\""}, nil)
	if bytes.Contains(res.Stdout, []byte("leak-canary")) {
		t.Fatalf("DATABASE_URL leaked into precheck env: %q", res.Stdout)
	}
}

func TestExecuteShellStdoutTruncatedAtCap(t *testing.T) {
	skipIfNotPOSIX(t)
	cfg := testConfig()
	cfg.MaxOutputBytes = 64
	res, err := ExecuteShell(context.Background(), cfg, ShellRequest{Script: `printf 'X%.0s' $(seq 1 4096)`}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.OutputCapped {
		t.Fatalf("expected OutputCapped=true, got %+v", res)
	}
	// Output should be at most cap + marker length.
	if int64(len(res.Stdout)) > cfg.MaxOutputBytes+int64(len(truncatedMarker))+1 {
		t.Fatalf("stdout exceeded cap: len=%d cap=%d", len(res.Stdout), cfg.MaxOutputBytes)
	}
	if !strings.Contains(string(res.Stdout), "precheck output truncated") {
		t.Fatalf("expected truncation marker in stdout, got %q", res.Stdout)
	}
}

func TestExecuteShellRejectsWhenServerPolicyOff(t *testing.T) {
	cfg := testConfig()
	cfg.AllowServerShell = false
	_, err := ExecuteShell(context.Background(), cfg, ShellRequest{Script: "echo hi"}, nil)
	if err == nil {
		t.Fatalf("expected error when AllowServerShell=false")
	}
	if !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected 'disabled' in error, got %q", err)
	}
}

func TestExecuteShellRejectsEmptyScript(t *testing.T) {
	_, err := ExecuteShell(context.Background(), testConfig(), ShellRequest{Script: "   "}, nil)
	if err == nil {
		t.Fatalf("expected error for empty script")
	}
}

func TestExecuteShellHomeRewrittenToTempDir(t *testing.T) {
	skipIfNotPOSIX(t)
	res, err := ExecuteShell(context.Background(), testConfig(), ShellRequest{Script: "echo home=$HOME"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Contains(res.Stdout, []byte("multica-precheck-")) {
		t.Fatalf("expected $HOME to be a multica-precheck-* temp dir, got %q", res.Stdout)
	}
}
