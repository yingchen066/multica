package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"time"

	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// recordAgentMemoryOnIssueDone appends a memory entry to the assigned
// agent when an issue transitions into `done`. The function is the auto-
// memory hook for "agent finished a subscribed task" — the issue's agent
// assignee is the entity that "owns" the work, so the entry is what they
// remember about it.
//
// Guards (all silently skip — this is a best-effort side effect; a memory
// write must never roll back the user's status change):
//   - prev.Status must not already be "done" — only the transition fires,
//     so repeat saves of `done` are idempotent.
//   - issue.Status must be "done".
//   - issue.AssigneeType must be "agent" with a valid assignee_id. Member
//     and squad assignees don't have a single-agent memory destination.
//   - The agent row must still be loadable (not archived away while the
//     issue was open).
//
// Errors are logged at warn level and swallowed. The function publishes
// `EventAgentMemoryUpdated` on success so connected clients can refresh
// the agent's memory tab without waiting for the next list refetch.
func (h *Handler) recordAgentMemoryOnIssueDone(ctx context.Context, prev, issue db.Issue) {
	if prev.Status == "done" || issue.Status != "done" {
		return
	}
	if !issue.AssigneeType.Valid || issue.AssigneeType.String != "agent" || !issue.AssigneeID.Valid {
		return
	}

	prefix := h.getIssuePrefix(ctx, issue.WorkspaceID)
	identifier := prefix + "-" + strconv.Itoa(int(issue.Number))

	entry := AgentMemoryEntry{
		IssueID:         uuidToString(issue.ID),
		IssueIdentifier: identifier,
		Title:           issue.Title,
		// `now()` matches what UpdateIssue just stamped on the row; using
		// our own timestamp here avoids round-tripping issue.UpdatedAt
		// through pgtype.Timestamptz formatting and keeps the entry shape
		// independent of the issue row's columns.
		CompletedAt: time.Now().UTC().Format(time.RFC3339),
		Summary:     summarizeIssueForMemory(issue),
	}

	entryJSON, err := json.Marshal(entry)
	if err != nil {
		slog.Warn("agent memory: marshal entry failed",
			"error", err,
			"issue_id", uuidToString(issue.ID),
			"agent_id", uuidToString(issue.AssigneeID))
		return
	}

	updated, err := h.Queries.AppendAgentMemory(ctx, db.AppendAgentMemoryParams{
		ID:    issue.AssigneeID,
		Entry: entryJSON,
	})
	if err != nil {
		slog.Warn("agent memory: append failed",
			"error", err,
			"issue_id", uuidToString(issue.ID),
			"agent_id", uuidToString(issue.AssigneeID))
		return
	}

	h.publish(protocol.EventAgentMemoryUpdated, uuidToString(issue.WorkspaceID), "system", "", map[string]any{
		"agent": agentToResponse(updated),
		"entry": entry,
	})
}

// summarizeIssueForMemory returns a short, human-readable description for
// a memory entry. We use the issue's description when present (truncated
// to keep memory rows light) and fall back to the empty string — the UI
// can render the title alone in that case.
//
// Length cap keeps the JSONB column small even after many completions:
// 280 chars is roughly one tweet, enough for a meaningful one-liner
// without bloating the agent list payload.
func summarizeIssueForMemory(issue db.Issue) string {
	const maxLen = 280
	if !issue.Description.Valid {
		return ""
	}
	s := issue.Description.String
	// Collapse leading/trailing whitespace so the summary doesn't start
	// with a stray newline from a markdown body.
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\n' || s[0] == '\r' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	if len(s) <= maxLen {
		return s
	}
	// Truncate on a rune boundary so we don't slice through a multi-byte
	// UTF-8 character (Chinese / emoji issue descriptions would otherwise
	// produce invalid UTF-8 in the JSONB column).
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "…"
}
