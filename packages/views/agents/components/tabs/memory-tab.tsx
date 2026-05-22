"use client";

import { Brain } from "lucide-react";
import type { Agent, AgentMemoryEntry } from "@multica/core/types";
import { useWorkspacePaths } from "@multica/core/paths";
import { AppLink } from "../../../navigation";
import { useT, useTimeAgo } from "../../../i18n";

/**
 * Agent memory tab — read-only stream of "what this agent has finished".
 *
 * Each entry is appended by the backend when an issue assigned to the
 * agent transitions into `done`
 * (`server/internal/handler/issue_agent_memory.go`). The list is rendered
 * newest-first because the most recent completion is what callers usually
 * look for; the agent's own oldest-first append order is reversed in the
 * component so we don't have to touch the JSONB column on the server.
 *
 * The tab is intentionally view-only — memory is system-managed, not a
 * notes surface. If users start asking for an "edit memory" affordance,
 * that's a separate product call (it implies trust + an audit story
 * neither of which exists today).
 */
export function MemoryTab({ agent }: { agent: Agent }) {
  const { t } = useT("agents");
  const entries = agent.memory ?? [];

  if (entries.length === 0) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 px-6 py-16 text-center">
        <div className="flex h-10 w-10 items-center justify-center rounded-full bg-muted">
          <Brain className="h-5 w-5 text-muted-foreground" />
        </div>
        <div>
          <p className="text-sm font-medium">{t(($) => $.memory.empty_title)}</p>
          <p className="mt-1 text-xs text-muted-foreground">
            {t(($) => $.memory.empty_hint)}
          </p>
        </div>
      </div>
    );
  }

  // Newest-first. The backend appends in chronological order; reversing a
  // shallow copy keeps the source array untouched and avoids paying for a
  // re-sort by completed_at (which would also misbehave if two entries
  // share a timestamp).
  const sorted = [...entries].reverse();

  return (
    <div className="flex h-full flex-col gap-4">
      <div className="flex items-center justify-between">
        <p className="text-xs text-muted-foreground">
          {t(($) => $.memory.intro)}
        </p>
        <span className="rounded-md border bg-muted/40 px-2 py-0.5 text-xs text-muted-foreground">
          {t(($) => $.memory.count, { count: entries.length })}
        </span>
      </div>

      <ul className="flex flex-col gap-2">
        {sorted.map((entry) => (
          <MemoryRow key={entryKey(entry)} entry={entry} />
        ))}
      </ul>
    </div>
  );
}

function entryKey(entry: AgentMemoryEntry): string {
  // Issue + completion timestamp is unique even when the same issue is
  // reopened and closed again. completed_at alone would collide for the
  // pathological "two issues closed in the same millisecond" case.
  return `${entry.issue_id}:${entry.completed_at}`;
}

function MemoryRow({ entry }: { entry: AgentMemoryEntry }) {
  const { t } = useT("agents");
  const timeAgo = useTimeAgo();
  const paths = useWorkspacePaths();

  return (
    <li className="rounded-md border p-3 transition-colors hover:bg-muted/30">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <AppLink
              href={paths.issueDetail(entry.issue_id)}
              className="text-xs font-medium text-muted-foreground hover:text-foreground"
            >
              {entry.issue_identifier}
            </AppLink>
            <span className="text-muted-foreground/40">·</span>
            <span className="text-xs text-muted-foreground">
              {t(($) => $.memory.completed_prefix)} {timeAgo(entry.completed_at)}
            </span>
          </div>
          <p className="mt-1 truncate text-sm font-medium text-foreground">
            {entry.title}
          </p>
          {entry.summary && (
            <p className="mt-1 line-clamp-3 text-xs text-muted-foreground whitespace-pre-wrap">
              {entry.summary}
            </p>
          )}
        </div>
      </div>
    </li>
  );
}
