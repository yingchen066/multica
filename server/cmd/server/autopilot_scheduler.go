package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

const schedulerInterval = 30 * time.Second

// runAutopilotScheduler polls for due schedule triggers and dispatches them.
func runAutopilotScheduler(ctx context.Context, queries *db.Queries, svc *service.AutopilotService) {
	// Recover triggers that were claimed but never advanced (e.g. after a crash).
	recoverLostTriggers(ctx, queries)

	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tickScheduledAutopilots(ctx, queries, svc)
		}
	}
}

// recoverLostTriggers finds schedule triggers whose next_run_at is NULL
// (claimed but never advanced, typically after a crash) and recomputes it.
func recoverLostTriggers(ctx context.Context, queries *db.Queries) {
	triggers, err := queries.RecoverLostTriggers(ctx)
	if err != nil {
		slog.Warn("autopilot scheduler: failed to recover lost triggers", "error", err)
		return
	}
	if len(triggers) == 0 {
		return
	}

	slog.Info("autopilot scheduler: recovering lost triggers", "count", len(triggers))
	for _, t := range triggers {
		if !t.CronExpression.Valid || t.CronExpression.String == "" {
			continue
		}
		tz := "UTC"
		if t.Timezone.Valid && t.Timezone.String != "" {
			tz = t.Timezone.String
		}
		next, err := service.ComputeNextRun(t.CronExpression.String, tz)
		if err != nil {
			slog.Warn("autopilot scheduler: failed to compute next run for recovery",
				"trigger_id", util.UUIDToString(t.ID), "error", err)
			continue
		}
		if err := queries.AdvanceTriggerNextRun(ctx, db.AdvanceTriggerNextRunParams{
			ID:        t.ID,
			NextRunAt: pgtype.Timestamptz{Time: next, Valid: true},
		}); err != nil {
			slog.Warn("autopilot scheduler: failed to recover trigger",
				"trigger_id", util.UUIDToString(t.ID), "error", err)
		}
	}
}

// tickScheduledAutopilots claims all due triggers and dispatches each one.
func tickScheduledAutopilots(ctx context.Context, queries *db.Queries, svc *service.AutopilotService) {
	triggers, err := queries.ClaimDueScheduleTriggers(ctx)
	if err != nil {
		slog.Warn("autopilot scheduler: failed to claim due triggers", "error", err)
		return
	}
	if len(triggers) == 0 {
		return
	}

	slog.Info("autopilot scheduler: claimed due triggers", "count", len(triggers))

	for _, t := range triggers {
		autopilot, err := queries.GetAutopilot(ctx, t.AutopilotID)
		if err != nil {
			slog.Warn("autopilot scheduler: failed to load autopilot",
				"trigger_id", util.UUIDToString(t.ID),
				"autopilot_id", util.UUIDToString(t.AutopilotID),
				"error", err,
			)
			continue
		}

		// Run the trigger-level precheck (if any) before reaching the
		// agent. Schedule triggers pass nil stdin — there is no
		// upstream payload to feed in (the trigger fires on a cron
		// clock, not in response to an event). When precheck rejects,
		// we record a skipped run and move on; the trigger's
		// next_run_at still advances below so the next tick fires on
		// schedule.
		outcome := svc.EvaluatePrecheck(ctx, t.PrecheckKind, t.PrecheckConfig, nil)
		if !outcome.Pass {
			if _, err := svc.RecordPrecheckSkippedRun(ctx, autopilot, t.ID, "schedule", outcome.SkipReason, outcome.AuditPayload); err != nil {
				slog.Warn("autopilot scheduler: failed to record precheck skip",
					"autopilot_id", util.UUIDToString(autopilot.ID),
					"trigger_id", util.UUIDToString(t.ID),
					"error", err,
				)
			}
			advanceNextRun(ctx, queries, t)
			continue
		}

		// Precheck passed (or there was none). Dispatch the run,
		// passing the precheck's DispatchPayload as the upstream
		// payload — for kind=shell this is the wrapped stdout, for
		// kind=none it is the nil we sent in.
		if _, err := svc.DispatchAutopilot(ctx, autopilot, t.ID, "schedule", outcome.DispatchPayload); err != nil {
			slog.Warn("autopilot scheduler: dispatch failed",
				"autopilot_id", util.UUIDToString(autopilot.ID),
				"trigger_id", util.UUIDToString(t.ID),
				"error", err,
			)
		}

		// Advance next_run_at for this trigger.
		advanceNextRun(ctx, queries, t)
	}
}

// advanceNextRun computes the next fire time and updates the trigger.
func advanceNextRun(ctx context.Context, queries *db.Queries, t db.ClaimDueScheduleTriggersRow) {
	if !t.CronExpression.Valid || t.CronExpression.String == "" {
		return
	}

	tz := "UTC"
	if t.Timezone.Valid && t.Timezone.String != "" {
		tz = t.Timezone.String
	}

	next, err := service.ComputeNextRun(t.CronExpression.String, tz)
	if err != nil {
		slog.Warn("autopilot scheduler: failed to compute next run",
			"trigger_id", util.UUIDToString(t.ID),
			"cron", t.CronExpression.String,
			"error", err,
		)
		return
	}

	if err := queries.AdvanceTriggerNextRun(ctx, db.AdvanceTriggerNextRunParams{
		ID:        t.ID,
		NextRunAt: pgtype.Timestamptz{Time: next, Valid: true},
	}); err != nil {
		slog.Warn("autopilot scheduler: failed to advance next_run_at",
			"trigger_id", util.UUIDToString(t.ID),
			"error", err,
		)
	}
}
