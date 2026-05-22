import { queryOptions } from "@tanstack/react-query";
import { api } from "../api";

/**
 * Query keys for the workflow domain. Keyed on wsId so workspace switching
 * triggers refetches without manual invalidation (see CLAUDE.md state rules).
 */
export const workflowKeys = {
  all: (wsId: string) => ["workflows", wsId] as const,
  list: (wsId: string) => [...workflowKeys.all(wsId), "list"] as const,
  detail: (wsId: string, id: string) =>
    [...workflowKeys.all(wsId), "detail", id] as const,
  byIssue: (wsId: string, issueId: string) =>
    [...workflowKeys.all(wsId), "issue", issueId] as const,
  autoBindRules: (wsId: string) =>
    [...workflowKeys.all(wsId), "auto-bind"] as const,
};

export function workflowListOptions(wsId: string) {
  return queryOptions({
    queryKey: workflowKeys.list(wsId),
    queryFn: () => api.listWorkflows(),
    select: (data) => data.workflows,
  });
}

export function workflowDetailOptions(wsId: string, id: string) {
  return queryOptions({
    queryKey: workflowKeys.detail(wsId, id),
    queryFn: () => api.getWorkflow(id),
    enabled: Boolean(id),
  });
}

export function issueWorkflowSummaryOptions(wsId: string, issueId: string) {
  return queryOptions({
    queryKey: workflowKeys.byIssue(wsId, issueId),
    queryFn: () => api.getIssueWorkflowSummary(issueId),
    enabled: Boolean(issueId),
  });
}

export function workflowAutoBindRulesOptions(wsId: string) {
  return queryOptions({
    queryKey: workflowKeys.autoBindRules(wsId),
    queryFn: () => api.listWorkflowAutoBindRules(),
    select: (data) => data.rules,
  });
}
