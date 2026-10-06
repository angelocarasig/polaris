import type { Stage } from "~/client";

// stageName is what the UI calls a stage: its task key, else its skill.
export function stageName(stage: Stage): string {
  return stage.task_key || stage.skill || "stage";
}

export interface KeyedStage {
  key: string;
  stage: Stage;
  // The stage's position in its order.
  index: number;
}

// keyedStages gives each of an order's stages a React key built from its
// own data. Stages carry no ID, and the same task can run again in a later
// review round, so the key is the name, the round and how many stages with
// both came before it.
export function keyedStages(stages: Stage[]): KeyedStage[] {
  const seen = new Map<string, number>();
  return stages.map((stage, index) => {
    const base = `${stageName(stage)}:${stage.review_round ?? 0}`;
    const count = (seen.get(base) ?? 0) + 1;
    seen.set(base, count);
    return { key: `${base}:${count}`, stage, index };
  });
}

// shownStages are the keyed stages every view lists: a stage a later stage
// re-ran is folded into that stage's row, so it has none of its own.
export function shownStages(stages: Stage[]): KeyedStage[] {
  return keyedStages(stages).filter(({ stage }) => stage.superseded_by === undefined);
}
