import mermaid from "mermaid";
import { beforeAll, describe, expect, it } from "vitest";
import { sanitiseStateChart } from "./stateChart";

// The design review's chart that failed with "Parse error on line 7":
// line 7's label has a `;` inside its `[...]` condition.
const FAILING = `stateDiagram-v2
  [*] --> Opening: you open a chapter
  Opening --> Reading: the pages appear
  Opening --> ChapterFailed: the chapter does not load
  Reading --> Opening: you jump to another chapter or reload
  Reading --> Reading: you scroll [pages load as you reach them]
  ChapterFailed --> Opening: you tap retry [repeats the open, jump or reload; a cache-skipping reload retries from the cache]
  ChapterFailed --> [*]: you go back to the library
  Reading --> [*]: you close the reader`;

interface StateDb {
  getRelations: () => { id1: string; id2: string; relationTitle?: string }[];
  getStates: () => Map<string, { descriptions?: string[] }>;
}

// parsed is what mermaid's parser makes of a chart: its transitions as
// "from -> to: label" and its state ids, entities still encoded.
async function parsed(source: string) {
  const diagram = await mermaid.mermaidAPI.getDiagramFromText(source);
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- mermaid types the db as any diagram's
  const db = diagram.db as unknown as StateDb;
  return {
    transitions: db.getRelations().map((r) => `${r.id1} -> ${r.id2}: ${r.relationTitle ?? ""}`),
    states: [...db.getStates().keys()],
  };
}

describe("sanitiseStateChart", () => {
  beforeAll(() => {
    mermaid.initialize({ startOnLoad: false, suppressErrorRendering: true });
  });

  it("makes the design review's failing chart parse", async () => {
    await expect(mermaid.parse(FAILING)).rejects.toThrow(/Parse error on line 7/);
    const safe = sanitiseStateChart(FAILING);
    await expect(mermaid.parse(safe)).resolves.toBeTruthy();

    const { transitions, states } = await parsed(safe);
    expect(transitions).toHaveLength(8);
    expect(states.toSorted()).toEqual(
      ["ChapterFailed", "Opening", "Reading", "root_end", "root_start"].toSorted(),
    );
    expect(transitions).toContain(
      "ChapterFailed -> Opening: you tap retry [repeats the open, jump or reloadﬂ°°59¶ß a cache-skipping reload retries from the cache]",
    );
  });

  it("escapes only the free text, leaving the chart's structure", () => {
    expect(
      sanitiseStateChart(
        [
          "stateDiagram-v2",
          "  accTitle: Reader; chapters",
          '  state "Saving; then "done"" as Saving',
          "  Saving: writes <file>; then waits",
          "  note right of Saving: one; two",
          "  Saving --> Done: it ends [ok; #59; kept]",
          "  %% a comment; untouched",
          "  state Group {",
          "    A --> B",
          "  }",
        ].join("\n"),
      ).split("\n"),
    ).toEqual([
      "stateDiagram-v2",
      "  accTitle: Reader; chapters",
      '  state "Saving#59; then #quot;done#quot;" as Saving',
      "  Saving: writes #lt;file#gt;#59; then waits",
      "  note right of Saving: one#59; two",
      "  Saving --> Done: it ends [ok#59; #59; kept]",
      "  %% a comment; untouched",
      "  state Group {",
      "    A --> B",
      "  }",
    ]);
  });

  it.each([
    "a; b",
    'say "hi"',
    "a <b> c",
    "hash # and #59; entity",
    "braces {x} and: colon",
    "arrow --> in text",
  ])("keeps the label %j whole", async (label) => {
    const { transitions, states } = await parsed(
      sanitiseStateChart(
        `stateDiagram-v2\n  A --> B: ${label}\n  B: ${label}\n  state "${label}" as C`,
      ),
    );
    expect(transitions).toHaveLength(1);
    expect(states.toSorted()).toEqual(["A", "B", "C"]);
  });
});
