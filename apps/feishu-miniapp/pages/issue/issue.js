const api = require("../../utils/api.js");
const status = require("../../utils/issue-status.js");

const PRIORITY_LABELS = {
  urgent: "Urgent",
  high: "High",
  medium: "Medium",
  low: "Low",
  none: "No priority",
};

function priorityLabel(p) {
  if (!p) return "";
  return PRIORITY_LABELS[p] || p;
}

// Render a "x minutes ago"-style label. Falls back to the original ISO
// string if parsing fails — better to show a raw timestamp than crash on
// an unexpected backend value (see CLAUDE.md "API Response Compatibility").
function formatTime(iso) {
  if (!iso) return "";
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return iso;
  const diff = (Date.now() - t) / 1000;
  if (diff < 60) return "just now";
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  if (diff < 86400 * 30) return `${Math.floor(diff / 86400)}d ago`;
  return new Date(t).toLocaleDateString();
}

function decorate(issue) {
  if (!issue) return null;
  return Object.assign({}, issue, {
    statusLabel: status.labelFor(issue.status),
    statusColor: status.colorFor(issue.status),
    priorityLabel: priorityLabel(issue.priority),
    createdLabel: formatTime(issue.created_at),
    updatedLabel:
      issue.updated_at && issue.updated_at !== issue.created_at
        ? formatTime(issue.updated_at)
        : "",
  });
}

Page({
  data: {
    issue: null,
    loading: false,
    error: "",
  },

  onLoad(query) {
    const id = query && query.id;
    if (!id) {
      this.setData({ error: "Missing issue id." });
      return;
    }
    this.load(id);
  },

  async load(id) {
    this.setData({ loading: true, error: "" });
    try {
      const raw = await api.getIssue(id);
      this.setData({ issue: decorate(raw), loading: false });
    } catch (err) {
      this.setData({
        loading: false,
        error: err.message || "Couldn't load this issue.",
      });
    }
  },
});
