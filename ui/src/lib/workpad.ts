import type { Order, ProofKind, ProofView, Stage, StageAttempt, StageKind } from "~/client";
import { PROOF_KINDS, isLiveStageStatus } from "~/client/enums";
import { keyedStages, stageName } from "./stages";

// ProofChip sums up one kind of current proof a stage registered.
export interface ProofChip {
  kind: ProofKind;
  count: number;
  // Some of the items were made before the order's latest code change.
  stale: boolean;
  // The newest item, for when the order has no review page to link to.
  url: string;
}

export interface WorkpadStageRow {
  type: "stage";
  key: string;
  stage: Stage;
  name: string;
  kind: StageKind;
  // Whole seconds the last attempt took, or has taken so far; null when
  // there is nothing to time.
  durationSeconds: number | null;
  proof: ProofChip[];
  // Runs before the stage's last attempt, its own and those of the stages
  // it re-ran, oldest first.
  earlierAttempts: StageAttempt[];
}

export interface WorkpadRoundRow {
  type: "round";
  key: string;
  round: number;
}

export type WorkpadRow = WorkpadStageRow | WorkpadRoundRow;

// stageDurationSeconds times a stage's last attempt. A live stage runs up
// to `now`; a parked or pending one is not timed, since a park records no
// working time of its own.
export function stageDurationSeconds(stage: Stage, now: number): number | null {
  if (!stage.started_at || stage.status === "pending" || stage.status === "review") {
    return null;
  }
  const start = Date.parse(stage.started_at);
  let end = Number.NaN;
  // A live stage runs until now, even if it still carries an earlier run's
  // end.
  if (isLiveStageStatus(stage.status)) {
    end = now;
  } else if (stage.completed_at) {
    end = Date.parse(stage.completed_at);
  }
  if (!Number.isFinite(start) || !Number.isFinite(end)) {
    return null;
  }
  return Math.max(0, Math.round((end - start) / 1000));
}

// rowIndex is the index of the stage whose row shows stage: the stage that
// re-ran it, else itself.
function rowIndex(stage: Stage, index: number): number {
  return stage.superseded_by ?? index;
}

// attemptDurationSeconds times an earlier attempt; null when it has no
// start or no end.
export function attemptDurationSeconds(attempt: StageAttempt): number | null {
  if (!attempt.started_at || !attempt.completed_at) {
    return null;
  }
  const start = Date.parse(attempt.started_at);
  const end = Date.parse(attempt.completed_at);
  if (!Number.isFinite(start) || !Number.isFinite(end)) {
    return null;
  }
  return Math.max(0, Math.round((end - start) / 1000));
}

// earlierAttemptsSummary says how many earlier attempts a row folds in,
// and that they failed when every one did.
export function earlierAttemptsSummary(attempts: StageAttempt[]): string {
  const count = `${attempts.length} earlier attempt${attempts.length === 1 ? "" : "s"}`;
  return attempts.every((attempt) => attempt.status === "failed") ? `${count} failed` : count;
}

// proofByStage groups the order's current proof by the row of the stage
// that registered it. Proof names its stage by task key, and a task that
// runs again in a later round supersedes its earlier proof, so the items
// belong to the last stage with that key that started. A stage that never
// started made none of them.
function proofByStage(stages: Stage[], proof: ProofView[]): Map<number, ProofChip[]> {
  const lastIndex = new Map<string, number>();
  for (const [index, stage] of stages.entries()) {
    if (stage.task_key && stage.started_at) {
      lastIndex.set(stage.task_key, rowIndex(stage, index));
    }
  }

  const items = new Map<number, ProofView[]>();
  for (const item of proof) {
    const index = item.superseded || !item.stage ? undefined : lastIndex.get(item.stage);
    if (index !== undefined) {
      items.set(index, [...(items.get(index) ?? []), item]);
    }
  }

  const chips = new Map<number, ProofChip[]>();
  for (const [index, stageItems] of items) {
    const stageChips: ProofChip[] = [];
    for (const kind of PROOF_KINDS) {
      const ofKind = stageItems.filter((item) => item.kind === kind);
      const newest = ofKind.at(-1);
      if (newest) {
        stageChips.push({
          kind,
          count: ofKind.length,
          stale: ofKind.some((item) => item.stale),
          url: newest.url,
        });
      }
    }
    chips.set(index, stageChips);
  }
  return chips;
}

// workpadRows lays an order out as its workpad checklist: one row per
// current stage, with a round separator before each rework drive stage (one
// with a review round), as the tracker workpad comment does. A stage a later stage re-ran has no row of
// its own; its attempts are in the re-run's earlier attempts.
export function workpadRows(order: Order, now: number): WorkpadRow[] {
  const proof = proofByStage(order.stages, order.delivery?.proof ?? []);
  const rows: WorkpadRow[] = [];
  for (const { key, stage, index } of keyedStages(order.stages)) {
    if (stage.superseded_by !== undefined) {
      continue;
    }
    const kind = stage.kind ?? "work";
    if (kind === "drive" && (stage.review_round ?? 0) > 0) {
      rows.push({ type: "round", key: `round:${key}`, round: stage.review_round ?? 0 });
    }
    rows.push({
      type: "stage",
      key,
      stage,
      name: stageName(stage),
      kind,
      durationSeconds: stageDurationSeconds(stage, now),
      proof: proof.get(index) ?? [],
      earlierAttempts: stage.earlier_attempts ?? [],
    });
  }
  return rows;
}
