import { describe, expect, it } from "vitest";
import {
  EMPTY_DRAFT,
  TITLE_MAX,
  createCommand,
  labelError,
  oneLine,
  optInLabel,
  validateDraft,
} from "./new-issue";

const LINEAR = { provider: "linear", label: "polaris" };
const LOCAL = { provider: "local", label: "" };

describe("oneLine", () => {
  it("collapses every line break and run of spaces", () => {
    expect(oneLine("  Fix\nlogin\r\n2. [x]  item\tend ")).toBe("Fix login 2. [x] item end");
  });

  it("collapses a Unicode line separator", () => {
    const lineSeparator = String.fromCodePoint(0x20_28);
    expect(oneLine(`a${lineSeparator}b`)).toBe("a b");
  });
});

describe("validateDraft", () => {
  it("needs a title", () => {
    expect(validateDraft({ ...EMPTY_DRAFT, title: " \n " }).title).toBe("Give the issue a title");
  });

  it("counts characters, not UTF-16 units, against the limit", () => {
    // Each emoji is two UTF-16 units but one character, as Go counts runes.
    expect(validateDraft({ ...EMPTY_DRAFT, title: "😀".repeat(TITLE_MAX) })).toEqual({});
    expect(validateDraft({ ...EMPTY_DRAFT, title: "😀".repeat(TITLE_MAX + 1) }).title).toMatch(
      /at most 256/,
    );
  });

  it("caps the description", () => {
    const errors = validateDraft({ ...EMPTY_DRAFT, title: "t", description: "x".repeat(10_001) });
    expect(errors.description).toMatch(/at most 10,000/);
  });
});

describe("labelError", () => {
  it("refuses the locked opt-in label and duplicates, case-insensitively", () => {
    expect(labelError("Polaris", [], LINEAR)).toMatch(/already on the issue/);
    expect(labelError("UI", ["ui"], LINEAR)).toMatch(/already on the issue/);
  });

  it("allows spaces in Linear labels but not in local #tags", () => {
    expect(labelError("needs design", [], LINEAR)).toBeNull();
    expect(labelError("needs design", [], LOCAL)).toMatch(/letters, digits/);
    expect(labelError("needs-design", [], LOCAL)).toBeNull();
  });

  it("caps the count", () => {
    const ten = Array.from({ length: 10 }, (_, i) => `l${i}`);
    expect(labelError("more", ten, LINEAR)).toMatch(/At most 10/);
  });
});

describe("createCommand", () => {
  const draft = {
    title: " Add\ndark mode ",
    description: "  Follow the system.\n",
    labels: ["ui"],
    priority: 2 as const,
    raisePR: true,
  };

  it("sends a one-line title and leaves the opt-in label to the tracker", () => {
    expect(createCommand("issue-1", draft, LINEAR)).toEqual({
      id: "issue-1",
      action: "issue-create",
      title: "Add dark mode",
      description: "Follow the system.",
      labels: ["ui"],
      priority: 2,
    });
  });

  it("adds the hold label when the PR is not raised, once", () => {
    expect(createCommand("issue-1", { ...draft, raisePR: false }, LINEAR).labels).toEqual([
      "ui",
      "no-pr",
    ]);
    expect(
      createCommand("issue-1", { ...draft, labels: ["no-pr"], raisePR: false }, LINEAR).labels,
    ).toEqual(["no-pr"]);
  });

  it("drops the priority for the local tracker and empty fields", () => {
    expect(createCommand("issue-1", { ...EMPTY_DRAFT, title: "t", priority: 3 }, LOCAL)).toEqual({
      id: "issue-1",
      action: "issue-create",
      title: "t",
    });
  });
});

describe("optInLabel", () => {
  it("is the Linear label and nothing for local", () => {
    expect(optInLabel(LINEAR)).toBe("polaris");
    expect(optInLabel(LOCAL)).toBeNull();
  });
});
