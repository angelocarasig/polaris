import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MarkdownBody, isSafeMarkdownUrl } from "./MarkdownBody";

function renderMarkdown(text: string) {
  const { container } = render(<MarkdownBody text={text} />);
  return container;
}

describe("MarkdownBody URL schemes", () => {
  it.each([
    ["script scheme", "[x](javascript:alert(1))"],
    ["data:", "[x](data:text/html;base64,PHNjcmlwdD4=)"],
    ["protocol-relative", "[x](//evil.example/a)"],
    ["tab-split javascript:", "[x](java\tscript:alert(1))"],
  ])("drops a %s link target", (_name, md) => {
    const link = renderMarkdown(md).querySelector("a");
    expect(link).not.toBeNull();
    expect(link).not.toHaveAttribute("href");
  });

  it.each([
    ["relative", "[x](docs/auth.md)", "docs/auth.md"],
    ["https:", "[x](https://github.com/o/r/pull/1)", "https://github.com/o/r/pull/1"],
    ["mailto:", "[x](mailto:a@b.c)", "mailto:a@b.c"],
  ])("keeps a %s link target", (_name, md, href) => {
    expect(renderMarkdown(md).querySelector("a")).toHaveAttribute("href", href);
  });

  it.each([
    ["external", "![x](https://evil.example/pixel.png)"],
    ["protocol-relative", "![x](//evil.example/pixel.png)"],
    ["data:", "![x](data:image/png;base64,AAAA)"],
    ["script scheme", "![x](javascript:alert(1))"],
  ])("drops an %s image source", (_name, md) => {
    const img = renderMarkdown(md).querySelector("img");
    expect(img).not.toBeNull();
    expect(img).not.toHaveAttribute("src");
  });

  it("keeps a relative image source", () => {
    expect(renderMarkdown("![x](/api/proof/o/shot.png)").querySelector("img")).toHaveAttribute(
      "src",
      "/api/proof/o/shot.png",
    );
  });

  it("keeps a same-origin absolute image source", () => {
    const src = `${globalThis.location.origin}/api/proof/o/shot.png`;
    expect(renderMarkdown(`![x](${src})`).querySelector("img")).toHaveAttribute("src", src);
  });

  it("drops https images and keeps https links", () => {
    expect(isSafeMarkdownUrl("image", "https://cdn.example/a.png")).toBe(false);
    expect(isSafeMarkdownUrl("link", "https://cdn.example/a.png")).toBe(true);
    expect(isSafeMarkdownUrl("link", "  JavaScript:alert(1)")).toBe(false);
    expect(isSafeMarkdownUrl("link", String.raw`\\evil.example`)).toBe(false);
  });
});
