import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";
import { workflowKeys } from "./queries";
import { labelKeys } from "../labels/queries";
import { issueKeys } from "../issues/queries";
import { useWorkspaceId } from "../hooks";
import type {
  CreateWorkflowRequest,
  UpdateWorkflowRequest,
  BindIssueWorkflowRequest,
  TransitionIssueWorkflowRequest,
  CreateAutoBindRuleRequest,
} from "../types";

export function useCreateWorkflow() {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (data: CreateWorkflowRequest) => api.createWorkflow(data),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.list(wsId) });
      // New workflow → new mirror labels in the label list.
      qc.invalidateQueries({ queryKey: labelKeys.list(wsId) });
    },
  });
}

export function useUpdateWorkflow() {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: ({ id, ...data }: { id: string } & UpdateWorkflowRequest) =>
      api.updateWorkflow(id, data),
    onSettled: (_data, _err, vars) => {
      qc.invalidateQueries({ queryKey: workflowKeys.list(wsId) });
      qc.invalidateQueries({ queryKey: workflowKeys.detail(wsId, vars.id) });
      // Node rename/recolor changed mirror label → label list + all issue
      // caches that snapshot labels need a refetch.
      qc.invalidateQueries({ queryKey: labelKeys.all(wsId) });
      qc.invalidateQueries({ queryKey: issueKeys.all(wsId) });
    },
  });
}

export function useDeleteWorkflow() {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (id: string) => api.deleteWorkflow(id),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.list(wsId) });
      qc.invalidateQueries({ queryKey: labelKeys.all(wsId) });
      qc.invalidateQueries({ queryKey: issueKeys.all(wsId) });
    },
  });
}

export function useBindIssueWorkflow(issueId: string) {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (data: BindIssueWorkflowRequest) =>
      api.bindIssueWorkflow(issueId, data),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.byIssue(wsId, issueId) });
      qc.invalidateQueries({ queryKey: labelKeys.byIssue(wsId, issueId) });
      qc.invalidateQueries({ queryKey: issueKeys.all(wsId) });
    },
  });
}

export function useTransitionIssueWorkflow(issueId: string) {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (data: TransitionIssueWorkflowRequest) =>
      api.transitionIssueWorkflowNode(issueId, data),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.byIssue(wsId, issueId) });
      qc.invalidateQueries({ queryKey: labelKeys.byIssue(wsId, issueId) });
      qc.invalidateQueries({ queryKey: issueKeys.all(wsId) });
    },
  });
}

export function useUnbindIssueWorkflow(issueId: string) {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: () => api.unbindIssueWorkflow(issueId),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.byIssue(wsId, issueId) });
      qc.invalidateQueries({ queryKey: labelKeys.byIssue(wsId, issueId) });
      qc.invalidateQueries({ queryKey: issueKeys.all(wsId) });
    },
  });
}

export function useCreateWorkflowAutoBindRule() {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (data: CreateAutoBindRuleRequest) =>
      api.createWorkflowAutoBindRule(data),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.autoBindRules(wsId) });
    },
  });
}

export function useDeleteWorkflowAutoBindRule() {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (id: string) => api.deleteWorkflowAutoBindRule(id),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workflowKeys.autoBindRules(wsId) });
    },
  });
}
