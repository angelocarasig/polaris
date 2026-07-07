import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vitepress";
import { buildEndGenerateOpenGraphImages } from "./plugins/og-image.mjs";

const vitepressDir = dirname(fileURLToPath(import.meta.url));
const POLARIS_VERSION = readFileSync(resolve(vitepressDir, "..", "..", "VERSION"), "utf8").trim();
// SITE_URL is where docs.yml deploys the site: this repo's GitHub Pages.
const SITE_URL = "https://angelocarasig.github.io/polaris";

export default defineConfig({
  vite: {
    define: {
      __POLARIS_VERSION__: JSON.stringify(POLARIS_VERSION),
    },
  },
  base: "/polaris/",
  title: "Polaris",
  description:
    "Polaris is an open-source AI coding framework that orchestrates agents using skills — reusable, self-scheduling units of work. Built with Go, it uses LLM-powered scheduling and a kitchen brigade model to automate code review, testing, planning, and more.",

  markdown: {
    theme: "min-dark",
  },
  head: [
    ["link", { rel: "icon", type: "image/svg+xml", href: "/polaris/favicon.svg" }],
    [
      "link",
      {
        rel: "stylesheet",
        href: "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600;700&display=swap",
      },
    ],
  ],

  transformHead({ pageData, siteData }) {
    // Add OG tags for pages the plugin doesn't cover (homepage, 404, cookbook index)
    if (pageData.relativePath === "index.md") {
      return [
        ["meta", { property: "og:title", content: siteData.title }],
        ["meta", { property: "og:description", content: siteData.description }],
        ["meta", { property: "og:url", content: `${SITE_URL}/` }],
        ["meta", { property: "og:site_name", content: siteData.title }],
        ["meta", { property: "og:type", content: "website" }],
        ["meta", { property: "og:image", content: `${SITE_URL}/og-introduction.png` }],
        ["meta", { property: "og:image:width", content: "1200" }],
        ["meta", { property: "og:image:height", content: "630" }],
        ["meta", { name: "twitter:card", content: "summary_large_image" }],
        ["meta", { name: "twitter:image", content: `${SITE_URL}/og-introduction.png` }],
      ];
    }
  },

  appearance: false,

  buildEnd: buildEndGenerateOpenGraphImages({
    baseUrl: SITE_URL,
    category: {
      byCustomGetter: (page) => {
        const dir = page.sourceFilePath.split("/")[1];
        if (dir === "concepts") return "Concepts";
        if (dir === "reference") return "Reference";
        if (dir === "cookbook") return "Cookbook";
        return "Guide";
      },
      fallbackWithFrontmatter: false,
    },
    maxCharactersPerLine: 15,
  }),

  themeConfig: {
    nav: [
      { text: POLARIS_VERSION, link: `https://github.com/angelocarasig/polaris/releases/tag/${POLARIS_VERSION}` },
      { text: "GitHub", link: "https://github.com/angelocarasig/polaris" },
    ],

    sidebar: [
      {
        text: "Introduction",
        link: "/introduction",
      },
      {
        text: "Getting Started",
        link: "/getting-started",
      },
      {
        text: "Thinking in Polaris",
        link: "/thinking-in-polaris",
      },
      {
        text: "Concepts",
        items: [
          { text: "Skills", link: "/concepts/skills" },
          { text: "Scheduling", link: "/concepts/scheduling" },
          { text: "Events", link: "/concepts/events" },
          { text: "Tracker", link: "/concepts/tracker" },
          { text: "Modes", link: "/concepts/modes" },
          { text: "Runtimes", link: "/concepts/runtimes" },
          { text: "Brain", link: "/concepts/brain" },
        ],
      },
      {
        text: "Reference",
        items: [
          { text: "CLI", link: "/reference/cli" },
          { text: "Configuration", link: "/reference/configuration" },
          { text: "Glossary", link: "/reference/glossary" },
          { text: "FAQ", link: "/reference/faq" },
        ],
      },
      {
        text: "Cookbook",
        items: [
          {
            text: "Minimal Polaris Loop",
            link: "/cookbook/minimal-polaris-loop",
          },
          {
            text: "Multi-Stage Pipeline",
            link: "/cookbook/multi-stage-pipeline",
          },
          { text: "Self-Learning", link: "/cookbook/self-learning" },
          { text: "Model Routing", link: "/cookbook/model-routing" },
        ],
      },
      {
        text: "Community",
        items: [
          {
            text: "Discord",
            link: "https://discord.gg/RmJqTgkMz9",
          },
          {
            text: "File an Issue",
            link: "https://github.com/angelocarasig/polaris/issues",
          },
        ],
      },
    ],

    outline: {
      level: [2, 3],
      label: "On this page",
    },

    search: {
      provider: "local",
    },
  },
});
