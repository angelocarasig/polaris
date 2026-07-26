import { useEffect, useState } from "react";
import type { createStarryNight } from "@wooorm/starry-night";

type StarryNight = Awaited<ReturnType<typeof createStarryNight>>;

let starryNightPromise: Promise<StarryNight> | undefined;

function getStarryNight(): Promise<StarryNight> {
  if (!starryNightPromise) {
    starryNightPromise = import("@wooorm/starry-night").then(({ common, createStarryNight }) =>
      createStarryNight(common),
    );
  }

  return starryNightPromise;
}

function escapeHtml(value: string): string {
  return value.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}

export function getScopeFromLang(lang: string): string | undefined {
  const normalized = lang.trim().toLowerCase();

  switch (normalized) {
    case "js":
    case "javascript": {
      return "source.js";
    }
    case "ts":
    case "typescript": {
      return "source.ts";
    }
    case "go": {
      return "source.go";
    }
    case "python":
    case "py": {
      return "source.python";
    }
    case "bash":
    case "sh":
    case "shell": {
      return "source.shell";
    }
    case "json": {
      return "source.json";
    }
    case "css": {
      return "source.css";
    }
    case "html": {
      return "text.html.basic";
    }
    case "rust": {
      return "source.rust";
    }
    case "ruby":
    case "rb": {
      return "source.ruby";
    }
    case "diff": {
      return "source.diff";
    }
    default: {
      return undefined;
    }
  }
}

export async function highlightCode(code: string, lang?: string): Promise<string> {
  const scope = lang ? getScopeFromLang(lang) : undefined;
  if (!scope) {
    return escapeHtml(code);
  }

  try {
    const [starryNight, { toHtml }] = await Promise.all([
      getStarryNight(),
      import("hast-util-to-html"),
    ]);
    return toHtml(starryNight.highlight(code, scope));
  } catch {
    return escapeHtml(code);
  }
}

type HastRoot = ReturnType<StarryNight["highlight"]>;
type HastElement = Extract<HastRoot["children"][number], { type: "element" }>;
type HastContent = HastElement["children"][number];

function splitNode(node: HastContent): HastContent[][] {
  if (node.type === "text") {
    return node.value.split("\n").map((value) => (value ? [{ type: "text", value }] : []));
  }
  if (node.type === "element") {
    // A token spanning lines (a block comment) is cut into one copy per line.
    return splitNodes(node.children).map((children) =>
      children.length > 0 ? [{ ...node, children }] : [],
    );
  }
  return [[node]];
}

function splitNodes(nodes: readonly HastContent[]): HastContent[][] {
  const lines: HastContent[][] = [[]];
  for (const node of nodes) {
    const [first, ...rest] = splitNode(node);
    lines.at(-1)?.push(...first);
    lines.push(...rest);
  }
  return lines;
}

// highlightLines highlights code as one block, so tokens spanning lines keep
// their scope, then returns the HTML of each line. Null means the language
// is not highlighted (or highlighting failed): render the plain text.
export async function highlightLines(code: string, lang?: string): Promise<string[] | null> {
  const scope = lang ? getScopeFromLang(lang) : undefined;
  if (!scope) {
    return null;
  }
  try {
    const [starryNight, { toHtml }] = await Promise.all([
      getStarryNight(),
      import("hast-util-to-html"),
    ]);
    const tree = starryNight.highlight(code, scope);
    const content = tree.children.filter(
      (node): node is HastContent => node.type === "element" || node.type === "text",
    );
    return splitNodes(content).map((children) => toHtml({ type: "root", children }));
  } catch {
    return null;
  }
}

export function HighlightedCode({ code, lang }: { code: string; lang?: string }) {
  const [html, setHtml] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setHtml(null);

    async function run() {
      const next = await highlightCode(code, lang);
      if (!cancelled) {
        setHtml(next);
      }
    }
    void run();

    return () => {
      cancelled = true;
    };
  }, [code, lang]);

  if (html === null) {
    return (
      <pre className="my-2 px-4 py-3 rounded-xl bg-surface-sunken shadow-[inset_0_0_0_1px_var(--line)] overflow-x-auto text-xs font-mono leading-relaxed">
        {code}
      </pre>
    );
  }

  return (
    <pre
      className="my-2 px-4 py-3 rounded-xl bg-surface-sunken shadow-[inset_0_0_0_1px_var(--line)] overflow-x-auto text-xs font-mono leading-relaxed"
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
}
