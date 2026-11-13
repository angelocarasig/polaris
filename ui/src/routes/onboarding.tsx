import { createFileRoute, Link } from "@tanstack/react-router";
import { Check } from "lucide-react";
import { pageHead } from "~/lib/page-title";

function OnboardingPage() {
  return (
    // The document never scrolls (app.css), so the page scrolls itself; m-auto
    // centres the content without clipping its top when it is taller.
    <div className="surface-chrome h-full overflow-y-auto overscroll-contain bg-surface text-fg flex p-8">
      <div className="max-w-2xl w-full m-auto space-y-12 animate-fade-in">
        {/* Header */}
        <header>
          <div className="flex items-center gap-3 mb-6">
            <div className="logo-mark" />
            <h1 className="font-display text-3xl font-extrabold tracking-[-0.04em] text-fg">
              POLARIS
            </h1>
          </div>
        </header>

        {/* What is Polaris */}
        <section>
          <h2 className="eyebrow mb-3">What is Polaris</h2>
          <p className="text-fg-muted text-[17px] leading-relaxed text-pretty">
            Polaris is an open-source AI coding framework built on the kitchen brigade model. It
            orchestrates multiple AI agents through skills — the single extension point — using an
            LLM-powered scheduler to coordinate work across your codebase.
          </p>
        </section>

        {/* How the loop works */}
        <section>
          <h2 className="eyebrow mb-4">How the loop works</h2>
          <ol className="space-y-0">
            {LOOP_STEPS.map((step, i) => (
              <li key={step.label} className="flex items-stretch">
                <div className="flex flex-col items-center mr-4">
                  <div className="w-7 h-7 rounded-full bg-accent-soft flex items-center justify-center font-mono text-xs font-bold text-accent shrink-0">
                    {i + 1}
                  </div>
                  {i < LOOP_STEPS.length - 1 && <div className="w-px flex-1 bg-line" />}
                </div>
                <div className="pb-5">
                  <div className="text-[15px] font-semibold text-fg">{step.label}</div>
                  <div className="text-sm text-fg-subtle mt-0.5">{step.desc}</div>
                </div>
              </li>
            ))}
          </ol>
        </section>

        {/* What you need */}
        <section>
          <h2 className="eyebrow mb-4">What you need</h2>
          <ul className="space-y-3">
            {REQUIREMENTS.map((req) => (
              <li key={req} className="flex items-start gap-3">
                <Check size={14} className="text-accent mt-1 shrink-0" />
                <span className="text-[15px] text-fg-muted">{req}</span>
              </li>
            ))}
          </ul>
        </section>

        {/* Next steps */}
        <section>
          <h2 className="eyebrow mb-4">Next steps</h2>
          <div className="flex gap-3">
            <Link
              to="/dashboard"
              className="inline-block rounded-full px-5 py-2.5 bg-accent-solid text-on-accent text-sm font-semibold transition-[background-color,scale] duration-150 hover:bg-[var(--accent-solid-hover)] active:scale-[0.96]"
            >
              Go to dashboard
            </Link>
            <Link
              to="/feed"
              className="inline-block rounded-full px-5 py-2.5 shadow-[inset_0_0_0_1px_var(--line-strong)] text-fg text-sm font-semibold transition-[background-color,scale] duration-150 hover:bg-surface-hover active:scale-[0.96]"
            >
              View the live feed
            </Link>
          </div>
        </section>
      </div>
    </div>
  );
}

const LOOP_STEPS = [
  { label: "Schedule", desc: "The scheduler reads your backlog and writes orders" },
  { label: "Execute", desc: "Agents implement changes in isolated worktrees" },
];

const REQUIREMENTS = [
  "Skills — at minimum a schedule skill and an execute skill",
  "A backlog — a todos.md file with tasks for agents to pick up",
  "At least one agent CLI — Claude Code or OpenAI Codex",
];

export const Route = createFileRoute("/onboarding")({
  head: () => pageHead("Welcome"),
  component: OnboardingPage,
});
