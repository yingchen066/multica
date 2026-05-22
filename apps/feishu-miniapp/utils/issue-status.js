// Status label + color mapping for issues. Mirrors apps/mobile/lib/issue-status.ts
// for visual consistency across clients.
//
// The backend's status values are an open enum (see CLAUDE.md "API Response
// Compatibility" — Enum drift downgrades, not crashes). Anything we don't
// recognise renders as a neutral "Unknown" pill, not a runtime error.

const STATUS_LABELS = {
  backlog: "Backlog",
  todo: "Todo",
  in_progress: "In Progress",
  in_review: "In Review",
  done: "Done",
  canceled: "Canceled",
  duplicate: "Duplicate",
};

const STATUS_COLORS = {
  backlog: "#9ca3af",
  todo: "#6b7280",
  in_progress: "#f59e0b",
  in_review: "#a855f7",
  done: "#22c55e",
  canceled: "#9ca3af",
  duplicate: "#9ca3af",
};

function labelFor(status) {
  if (!status) return "Unknown";
  return STATUS_LABELS[status] || status;
}

function colorFor(status) {
  if (!status) return "#9ca3af";
  return STATUS_COLORS[status] || "#9ca3af";
}

module.exports = { labelFor, colorFor };
