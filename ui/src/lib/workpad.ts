import type { Order, ProofKind, ProofView, Stage, StageKind } from "~/client";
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
  if (stage.completed_at) {
    end = Date.parse(stage.completed_at);
  } else if (isLiveStageStatus(stage.status)) {
    end = now;
  }
  if (!Number.isFinite(start) || !Number.isFinite(end)) {
    return null;
  }
  return Math.max(0, Math.round((end - start) / 1000));
}

// proofByStage groups the order's current proof by the stage that
// registered it. Proof names its stage by task key, and a task that runs
// again in a later round supersedes its earlier proof, so the items belong
// to the last stage with that key.
function proofByStage(stages: Stage[], proof: ProofView[]): Map<number, ProofChip[]> {
  const lastIndex = new Map<string, number>();
  for (const [index, stage] of stages.entries()) {
    if (stage.task_key) {
      lastIndex.set(stage.task_key, index);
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
// stage, with a round separator before each revise stage, as the tracker
// workpad comment does.
export function workpadRows(order: Order, now: number): WorkpadRow[] {
  const proof = proofByStage(order.stages, order.delivery?.proof ?? []);
  const rows: WorkpadRow[] = [];
  for (const { key, stage, index } of keyedStages(order.stages)) {
    const kind = stage.kind ?? "work";
    if (kind === "revise") {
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
    });
  }
  return rows;
}
