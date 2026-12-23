import { createElement, type ReactNode } from "react";
import type { TextStyle } from "./api";

const TAGS: Record<string, string> = { bold: "strong", italic: "em", underline: "u", strike: "s", code: "code" };

/**
 * Text with the server's styled ranges. The elements come from the fixed list
 * above and every piece of text is a React text child, so a message can make a
 * word bold and can never add markup or a link.
 */
export function StyledText({ text, styles }: { text: string; styles?: TextStyle[] }): ReactNode {
  const known = (styles ?? []).filter((s) => Object.hasOwn(TAGS, s.style) && s.start >= 0 && s.start < s.end && s.end <= text.length);
  if (known.length === 0) return text;
  const cuts = [...new Set([0, text.length, ...known.flatMap((s) => [s.start, s.end])])].sort((a, b) => a - b);
  return cuts.slice(0, -1).map((from, i) => {
    const to = cuts[i + 1];
    const tags = new Set(known.filter((s) => s.start <= from && s.end >= to).map((s) => TAGS[s.style]));
    let node: ReactNode = text.slice(from, to);
    for (const tag of tags) node = createElement(tag, { key: from }, node);
    return node;
  });
}
