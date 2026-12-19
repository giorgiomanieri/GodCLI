const BOUNDARY = /[\s/\\._\-:]/;

/**
 * How well query matches text, or null when it does not: a substring scores
 * highest (more at a word start), else the query's letters in order, with
 * bonuses for runs and word starts.
 */
export function fuzzy(query: string, text: string): number | null {
  const q = query.trim().toLowerCase();
  if (!q) return 0;
  const t = text.toLowerCase();
  const at = t.indexOf(q);
  if (at >= 0) return 1000 - at + (at === 0 || BOUNDARY.test(t[at - 1]) ? 200 : 0);
  let score = 0;
  let from = 0;
  let prev = -2;
  for (const ch of q.replace(/\s+/g, '')) {
    const found = t.indexOf(ch, from);
    if (found < 0) return null;
    score += found === prev + 1 ? 8 : 1;
    if (found === 0 || BOUNDARY.test(t[found - 1])) score += 5;
    prev = found;
    from = found + 1;
  }
  return score - t.length * 0.01;
}
