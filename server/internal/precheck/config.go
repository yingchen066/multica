// Package precheck evaluates trigger-level prechecks that gate autopilot
// dispatch. A precheck is a script associated with an autopilot_trigger
// whose exit code decides whether the trigger should fire its parent
// autopilot. Its purpose is purely cost control: scheduled / webhook
// triggers today reach the model on every tick, even when there is
// nothing to do. A precheck lets the trigger short-circuit cheaply and,
// when it does pass, feed its stdout to the agent so the model receives
// the precheck's findings inline.
//
// The shell kind in v1 runs in-process on the multica server and is
// strictly opt-in via Config.AllowServerShell — flipping that flag on is
// effectively granting workspace admins arbitrary code execution as the
// server user. Layered defenses (env opt-in, syntactic command
// blacklist, environment scrubbing, timeout + output caps) bring the
// risk floor down but are NOT a sandbox; see the comment block on
// shellEvaluator.Execute for the full threat model.
package precheck

import "time"

// Config captures the server-wide precheck policy.
//
// Constructed once at startup from environment variables (see
// router.go) and threaded through to AutopilotService. The values are
// snapshotted at boot — flipping the env var on a running server only
// takes effect on the next restart. This is intentional: there is no
// safe way to live-revoke a script that may be mid-execution, and a
// startup-only switch keeps the failure mode well-defined ("the
// operator restarted the server with AllowServerShell off" is easier
// to reason about than "a config webhook flipped at exactly the wrong
// moment").
type Config struct {
	// AllowServerShell is the hard gate for the shell precheck kind.
	// Wired from MULTICA_ALLOW_SERVER_SHELL_PRECHECK. Defaults false:
	// shipping a feature whose default deployment is RCE-by-design
	// would be irresponsible. When false, both the handler's create /
	// update path and the evaluator's runtime path reject shell kind.
	AllowServerShell bool

	// DefaultTimeout is used when a trigger's precheck_config omits
	// timeout_ms. Picked to be short enough that a stuck precheck
	// can't queue-block the 30-second scheduler tick — a slower check
	// is almost always doing too much work (and should be a tool call
	// inside the agent, not a precheck).
	DefaultTimeout time.Duration

	// MaxTimeout caps the per-trigger timeout_ms. A user that sets
	// timeout_ms = 600000 cannot starve the scheduler.
	MaxTimeout time.Duration

	// MaxOutputBytes caps stdout / stderr collected from the precheck.
	// stdout above this is truncated with a marker; the agent gets the
	// truncated payload as trigger_payload (no point spending tokens
	// on a 1 MB chunk that gets clipped client-side anyway). Stderr
	// uses a smaller fraction (handlerStderrCap below) — it's only
	// used to build failure_reason and there is no benefit to showing
	// 64 KiB of stack-trace in the run list.
	MaxOutputBytes int64

	// Shell is the interpreter binary path. Defaults /bin/sh on POSIX
	// systems. Configurable so unit tests can point at /bin/bash or a
	// fake shell, and so future Windows support can swap to cmd / pwsh
	// without changing call sites.
	Shell string
}

// DefaultConfig returns the precheck defaults used when no env var is set.
// Returned config has AllowServerShell=false; callers must enable
// explicitly. Used by the router to lay down a baseline before applying
// env overrides, and by tests to construct a known-good baseline.
func DefaultConfig() Config {
	return Config{
		AllowServerShell: false,
		DefaultTimeout:   5 * time.Second,
		MaxTimeout:       60 * time.Second,
		MaxOutputBytes:   64 * 1024,
		Shell:            "/bin/sh",
	}
}
