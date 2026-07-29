// pageTitle builds the document title for a page: "Polaris", then each part
// joined with a middle dot, e.g. "Polaris · Board" or "Polaris · Reviews · ENG-38".
export function pageTitle(...parts: (string | undefined)[]): string {
  return ["Polaris", ...parts.filter((part) => part !== undefined && part !== "")].join(" · ");
}

// pageHead is a route's head option: the page's title as a title meta tag.
export function pageHead(...parts: (string | undefined)[]) {
  return { meta: [{ title: pageTitle(...parts) }] };
}
