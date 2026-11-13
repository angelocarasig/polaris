// Mermaid's stateDiagram grammar reads some characters in free text as
// syntax: `;` ends a statement, so a label with one splits into stray
// states; `"` ends a quoted state name; `<` and `>` turn a label into HTML.
// Mermaid decodes `#name;` and `#code;` entities after it parses, so these
// stand in for the characters in what it draws.
const ENTITIES: Record<string, string> = {
  ";": "#59;",
  '"': "#quot;",
  "<": "#lt;",
  ">": "#gt;",
};

// An entity the author already wrote is kept whole, its `;` included.
const UNSAFE = /#\w+;|[;"<>]/g;

function escapeLabel(text: string): string {
  return text.replace(UNSAFE, (match) => ENTITIES[match] ?? match);
}

// TRANSITION is `A --> B: label`; DESCRIPTION is `A: label`, a state's
// description; NOTE is a one-line `note left of A: text`; NAMED is
// `state "label" as A`. Accessibility lines share DESCRIPTION's shape.
const TRANSITION = /^(\s*[^\s:]+\s*-->\s*[^\s:]+\s*:)(.*)$/;
const DESCRIPTION = /^(\s*([^\s:"]+)\s*:)(.*)$/;
const NOTE = /^(\s*note\s+(?:left|right)\s+of\s+[^\s:]+\s*:)(.*)$/;
const NAMED = /^(\s*state\s+)"(.*)"(\s+as\s+.*)$/;
const NOT_STATES = new Set(["accTitle", "accDescr"]);

function sanitiseLine(line: string): string {
  if (line.trimStart().startsWith("%%")) {
    return line;
  }
  const transition = TRANSITION.exec(line) ?? NOTE.exec(line);
  if (transition) {
    return transition[1] + escapeLabel(transition[2]);
  }
  const named = NAMED.exec(line);
  if (named) {
    return `${named[1]}"${escapeLabel(named[2])}"${named[3]}`;
  }
  const description = DESCRIPTION.exec(line);
  if (description && !NOT_STATES.has(description[2])) {
    return description[1] + escapeLabel(description[3]);
  }
  return line;
}

// sanitiseStateChart makes an agent-written stateDiagram safe for mermaid's
// parser: the free text of each transition label, state description, note
// and quoted state name has the characters the grammar reads as syntax
// replaced by entities, which mermaid draws as the characters themselves.
// The structure of the chart is left as written.
export function sanitiseStateChart(source: string): string {
  return source
    .split("\n")
    .map((line) => sanitiseLine(line))
    .join("\n");
}
