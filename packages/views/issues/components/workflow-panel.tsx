"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Workflow as WorkflowIcon, Check, X } from "lucide-react";
import { toast } from "sonner";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@multica/ui/components/ui/popover";
import { useWorkspaceId } from "@multica/core/hooks";
import {
  issueWorkflowSummaryOptions,
  workflowListOptions,
  useBindIssueWorkflow,
  useTransitionIssueWorkflow,
  useUnbindIssueWorkflow,
} from "@multica/core/workflows";
import type { IssueWorkflowSummary, WorkflowNode } from "@multica/core/types";

/**
 * Workflow card on the issue detail sidebar.
 *
 * Behavior:
 *  - Issue not bound → "Attach workflow" button opens a popover of workspace
 *    workflows; binding lands the issue on the workflow's entry node.
 *  - Issue bound → shows the current node chip + the set of nodes reachable
 *    in one edge (allowed_next). Clicking a next-node button transitions the
 *    issue. End-typed nodes show "Completed".
 *  - Detach link removes the workflow binding (and the mirror label).
 */
export function WorkflowPanel({ issueId }: { issueId: string }) {
  const wsId = useWorkspaceId();
  const { data: summary, isLoading } = useQuery(
    issueWorkflowSummaryOptions(wsId, issueId),
  );

  if (isLoading) {
    return (
      <div className="pl-2 text-xs text-muted-foreground">Loading…</div>
    );
  }

  if (!summary) {
    return <UnboundState issueId={issueId} />;
  }
  return <BoundState issueId={issueId} summary={summary} />;
}

function UnboundState({ issueId }: { issueId: string }) {
  const wsId = useWorkspaceId();
  const { data: workflows = [] } = useQuery(workflowListOptions(wsId));
  const bind = useBindIssueWorkflow(issueId);
  const [open, setOpen] = useState(false);

  const activeWorkflows = workflows.filter((w) => w.is_active && w.entry_node_id);

  return (
    <div className="pl-2">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger className="flex items-center gap-1.5 rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-accent/50 hover:text-foreground transition-colors">
          <WorkflowIcon className="!size-3.5" />
          Attach workflow
        </PopoverTrigger>
        <PopoverContent align="start" className="w-64 p-1">
          {activeWorkflows.length === 0 ? (
            <div className="px-2 py-2 text-xs text-muted-foreground">
              No active workflows in this workspace.
            </div>
          ) : (
            activeWorkflows.map((wf) => (
              <button
                key={wf.id}
                type="button"
                disabled={bind.isPending}
                onClick={() => {
                  bind.mutate(
                    { workflow_id: wf.id },
                    {
                      onSuccess: () => setOpen(false),
                      onError: (err: unknown) =>
                        toast.error(err instanceof Error ? err.message : "Failed to attach workflow"),
                    },
                  );
                }}
                className="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-xs hover:bg-accent focus-visible:bg-accent focus-visible:outline-none"
              >
                <span className="truncate">{wf.name}</span>
                <span className="text-[10px] text-muted-foreground shrink-0 ml-2">
                  {wf.nodes.length} nodes
                </span>
              </button>
            ))
          )}
        </PopoverContent>
      </Popover>
    </div>
  );
}

function BoundState({
  issueId,
  summary,
}: {
  issueId: string;
  summary: IssueWorkflowSummary;
}) {
  const transition = useTransitionIssueWorkflow(issueId);
  const unbind = useUnbindIssueWorkflow(issueId);

  return (
    <div className="pl-2 space-y-2">
      <div className="flex items-center gap-1.5 text-xs">
        <WorkflowIcon className="!size-3.5 text-muted-foreground" />
        <span className="text-muted-foreground">{summary.workflow_name}</span>
      </div>
      {summary.current_node && (
        <NodeChip node={summary.current_node} variant="current" />
      )}
      {summary.is_terminal ? (
        <div className="flex items-center gap-1 text-xs text-muted-foreground">
          <Check className="!size-3.5" />
          Workflow complete
        </div>
      ) : (
        <div className="space-y-1">
          <div className="text-[10px] uppercase tracking-wide text-muted-foreground">
            Move to
          </div>
          <div className="flex flex-wrap gap-1.5">
            {summary.allowed_next.map((next) => (
              <button
                key={next.id}
                type="button"
                disabled={transition.isPending}
                onClick={() => {
                  transition.mutate(
                    { to_node_id: next.id },
                    {
                      onError: (err: unknown) =>
                        toast.error(err instanceof Error ? err.message : "Failed to transition"),
                    },
                  );
                }}
                className="rounded-md border px-2 py-0.5 text-xs hover:bg-accent disabled:opacity-50 flex items-center gap-1.5"
              >
                <span
                  className="inline-block size-2 rounded-full"
                  style={{ backgroundColor: next.color }}
                />
                {next.name}
              </button>
            ))}
          </div>
        </div>
      )}
      <button
        type="button"
        onClick={() => {
          if (!confirm("Detach this issue from the workflow?")) return;
          unbind.mutate(undefined, {
            onError: (err: unknown) =>
              toast.error(err instanceof Error ? err.message : "Failed to detach"),
          });
        }}
        className="flex items-center gap-1 text-[10px] text-muted-foreground hover:text-foreground"
      >
        <X className="!size-3" /> Detach
      </button>
    </div>
  );
}

function NodeChip({
  node,
  variant,
}: {
  node: WorkflowNode;
  variant: "current" | "next";
}) {
  return (
    <div
      className={
        "inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-xs " +
        (variant === "current"
          ? "border bg-accent/30 font-medium"
          : "border")
      }
    >
      <span
        className="inline-block size-2 rounded-full shrink-0"
        style={{ backgroundColor: node.color }}
      />
      <span className="truncate">{node.name}</span>
    </div>
  );
}

