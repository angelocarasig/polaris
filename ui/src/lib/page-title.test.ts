import { describe, expect, it } from "vitest";
import { pageHead, pageTitle } from "./page-title";

describe("pageTitle", () => {
  it("is Polaris alone with no parts", () => {
    expect(pageTitle()).toBe("Polaris");
  });

  it("joins parts with a middle dot", () => {
    expect(pageTitle("Reviews", "ENG-38")).toBe("Polaris · Reviews · ENG-38");
  });

  it("skips missing parts", () => {
    const search: { order?: string } = {};
    expect(pageTitle("Reviews", search.order)).toBe("Polaris · Reviews");
    expect(pageTitle("Reviews", "")).toBe("Polaris · Reviews");
  });
});

describe("pageHead", () => {
  it("returns the title as a meta entry", () => {
    expect(pageHead("Board")).toEqual({ meta: [{ title: "Polaris · Board" }] });
  });
});
