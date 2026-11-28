import { diffArrays } from "diff";

export function changedLines(original, draft) {
  if (original === draft) return [];
  const a = original.split("\n"),
    b = draft.split("\n");
  let prefix = 0,
    endA = a.length,
    endB = b.length;
  while (prefix < endA && prefix < endB && a[prefix] === b[prefix]) prefix++;
  while (endA > prefix && endB > prefix && a[endA - 1] === b[endB - 1]) {
    endA--;
    endB--;
  }
  const before = a.slice(prefix, endA),
    after = b.slice(prefix, endB);
  const parts = diffArrays(before, after, {
    timeout: 45,
    maxEditLength: 800,
  }) ?? [
    { removed: true, value: before },
    { added: true, value: after },
  ];
  const hunks = [];
  let oldAt = prefix,
    newAt = prefix,
    hunk;
  for (const part of parts) {
    if (!part.value.length) continue;
    if (!part.removed && !part.added) {
      oldAt += part.value.length;
      newAt += part.value.length;
      hunk = null;
      continue;
    }
    if (!hunk) {
      hunk = { oldAt, newAt, removed: [], added: [] };
      hunks.push(hunk);
    }
    if (part.removed) {
      hunk.removed = hunk.removed.concat(part.value);
      oldAt += part.value.length;
    } else {
      hunk.added = hunk.added.concat(part.value);
      newAt += part.value.length;
    }
  }
  return hunks;
}

export function restoreHunk(draft, hunk) {
  const rows = draft.split("\n");
  return rows
    .slice(0, hunk.newAt)
    .concat(hunk.removed, rows.slice(hunk.newAt + hunk.added.length))
    .join("\n");
}

export function compactEdit(oldText, newText) {
  let from = 0,
    a = oldText.length,
    b = newText.length;
  while (from < a && from < b && oldText[from] === newText[from]) from++;
  while (a > from && b > from && oldText[a - 1] === newText[b - 1]) {
    a--;
    b--;
  }
  return { from, to: a, insert: newText.slice(from, b) };
}

export function tokenAt(line, column) {
  const parts = line.matchAll(/[\p{L}\p{N}\p{M}_'!?]+|[^\s]/gu);
  let left = null;
  for (const m of parts) {
    const end = m.index + m[0].length;
    if (column >= m.index && column < end) return { word: m[0], col: m.index };
    if (column === end) left = { word: m[0], col: m.index };
    if (m.index > column) break;
  }
  return left;
}

export const rangeLabel = (first, last) =>
  first === last ? "Line " + first : "Lines " + first + "–" + last;
