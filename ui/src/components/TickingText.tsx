import { useEffect, useRef, useState } from "react";

// Glyph is one character of a ticking value. Whether it rolls in is fixed
// when it mounts, so only a character that changed animates.
function Glyph({ char, enter }: { char: string; enter: boolean }) {
  const [rolls] = useState(enter);
  return <span className={rolls ? "tick-glyph tick-glyph-enter" : "tick-glyph"}>{char}</span>;
}

// TickingText shows a value that changes as time passes, such as a running
// duration. Each character is keyed by its place from the right, where
// time moves, so a new character rolls in and the rest hold still. The
// first render does not animate.
export function TickingText({ text, className }: { text: string; className?: string }) {
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
  }, []);
  const chars = [...text];
  return (
    <span className={className ? `tick ${className}` : "tick"}>
      <span className="sr-only">{text}</span>
      <span aria-hidden="true">
        {chars.map((char, i) => (
          // oxlint-disable-next-line react/no-array-index-key -- a glyph is its place from the right and its character; a changed one remounts to animate
          <Glyph key={`${chars.length - i}:${char}`} char={char} enter={mounted.current} />
        ))}
      </span>
    </span>
  );
}
