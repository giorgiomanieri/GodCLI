import { For } from 'solid-js';

const OPEN = String.fromCharCode(0xe000);
const CLOSE = String.fromCharCode(0xe001);

export type SnippetPart = { text: string; hit: boolean };

/** Splits a search snippet at the private-use marks the server puts around the matched words. */
export function snippetParts(snippet: string): SnippetPart[] {
  const parts: SnippetPart[] = [];
  let hit = false;
  let buffer = '';
  const flush = () => {
    if (buffer) parts.push({ text: buffer, hit });
    buffer = '';
  };
  for (const ch of snippet.replace(/\s+/g, ' ')) {
    if (ch === OPEN) {
      flush();
      hit = true;
    } else if (ch === CLOSE) {
      flush();
      hit = false;
    } else buffer += ch;
  }
  flush();
  return parts;
}

/** A snippet as plain text. */
export const plainSnippet = (snippet: string): string => snippetParts(snippet).map((p) => p.text).join('');

/** A snippet with the matched words marked; built from nodes, never from the server's text as HTML. */
export function Snippet(props: { text: string }) {
  return <For each={snippetParts(props.text)}>{(p) => (p.hit ? <mark>{p.text}</mark> : <>{p.text}</>)}</For>;
}
