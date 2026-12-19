import { parseInput } from '@/tools';
import type { Message } from '@/types';

/**
 * Picks the images a question card shows (as CodeCLI's questionImages.ts).
 * Claude is asked to name the file in every question about an image
 * (internal/server/question_images_routes.go); when it does not, the images
 * the person was last shown are offered instead.
 */

const MAX_IMAGES = 6;

/** `recent`: the question named none, so these may have nothing to do with it and are labelled so. */
export type QuestionImages = { paths: string[]; source: 'question' | 'recent' };

/** What a question card question carries: its text and its options. */
export type QuestionLike = { question: string; options: { label: string; description: string }[] };

const IMAGE_EXTENSION = String.raw`\.(?:png|jpe?g|gif|webp)`;
/** One value that is a whole path (spaces allowed: backtick and link contents). */
const WHOLE = new RegExp(String.raw`^(?:[A-Za-z]:[\\/]|[\\/]|\.{1,2}[\\/])?[^\r\n\t<>"|*?]*${IMAGE_EXTENSION}$`, 'i');
/** A path inside running text: no spaces, not the tail of a longer word or path, ending at the extension. */
const INLINE = new RegExp(String.raw`(?<![\w\\/.:~%-])(?:[A-Za-z]:[\\/]|\.{1,2}[\\/])?[^\s"'\`<>|*?()[\]{}]*?${IMAGE_EXTENSION}(?![\w-]|\.\w)`, 'gi');
const BACKTICK_SPAN = /`([^`\r\n]+)`/g;
/** `[text](target)` and `[text](<target with spaces>)`. */
const MARKDOWN_LINK = /(!?)\[[^\]\r\n]*\]\(\s*(?:<([^>\r\n]+)>|([^)\s]+))(?:\s+"[^"]*")?\s*\)/g;
const URL_SCHEME = /^[a-z][a-z0-9+.-]*:\/\//i;

/** `file:///C:/x.png` and `file:///tmp/x.png` are the paths `C:/x.png` and `/tmp/x.png`. */
const stripFileScheme = (value: string): string => value.replace(/file:\/\/\/(?=[A-Za-z]:)/gi, '').replace(/file:\/\//gi, '');

/** One spelling per file: forward slashes, no leading `./`, case-insensitive. */
export const comparisonKey = (value: string): string => value.trim().replace(/\\+/g, '/').replace(/^(?:\.\/)+/, '').toLowerCase();

const isLocalPath = (value: string): boolean => !URL_SCHEME.test(value) && !value.startsWith('data:') && WHOLE.test(value);

/** The image paths a piece of text names, in order of appearance, each once. */
export function extractImagePaths(text: string): string[] {
  const found: { index: number; path: string }[] = [];
  let remaining = stripFileScheme(text);
  // Spans that may hold spaces are read whole first, then blanked out so the
  // inline scan does not find their pieces again.
  const takeWhole = (pattern: RegExp, pick: (match: string[]) => string | undefined) => {
    remaining = remaining.replace(pattern, (...args: unknown[]) => {
      const match = args.slice(0, -2) as string[];
      const index = args[args.length - 2] as number;
      const candidate = pick(match)?.trim();
      if (candidate && isLocalPath(candidate)) {
        found.push({ index, path: candidate });
        return ' '.repeat(match[0].length);
      }
      return match[0];
    });
  };
  takeWhole(MARKDOWN_LINK, (m) => m[2] ?? m[3]);
  takeWhole(BACKTICK_SPAN, (m) => m[1]);
  for (const match of remaining.matchAll(INLINE)) {
    if (!URL_SCHEME.test(match[0])) found.push({ index: match.index ?? 0, path: match[0] });
  }
  const seen = new Set<string>();
  return found
    .sort((a, b) => a.index - b.index)
    .map(({ path }) => path)
    .filter((path) => {
      const key = comparisonKey(path);
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    });
}

/** The images a question and its options name, each once. */
function namedImages(question: QuestionLike): string[] {
  const texts = [question.question, ...(question.options ?? []).flatMap((o) => [o.label, o.description ?? ''])];
  const byKey = new Map<string, string>();
  for (const path of texts.flatMap((text) => extractImagePaths(String(text ?? '')))) {
    if (!byKey.has(comparisonKey(path))) byKey.set(comparisonKey(path), path);
  }
  return [...byKey.values()].slice(0, MAX_IMAGES);
}

/** The images for the question at `index`: its own, else those of the nearest earlier question, else the recent ones. */
export function selectQuestionImages(questions: QuestionLike[], index: number, recentPaths: string[]): QuestionImages {
  for (let current = index; current >= 0; current -= 1) {
    const paths = namedImages(questions[current]);
    if (paths.length > 0) return { paths, source: 'question' };
  }
  return { paths: recentPaths, source: 'recent' };
}

/** An AskUserQuestion input's questions, loosely read. */
function inputQuestions(input: Record<string, unknown>): QuestionLike[] {
  if (!Array.isArray(input.questions)) return [];
  return input.questions.map((raw) => {
    const q = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
    const options = (Array.isArray(q.options) ? q.options : []).map((o) => {
      const r = (o && typeof o === 'object' ? o : {}) as Record<string, unknown>;
      return { label: String(r.label ?? ''), description: String(r.description ?? '') };
    });
    return { question: String(q.question ?? ''), options };
  });
}

/** The images a message put before the person; a file the agent only read for itself is not one. */
function shownImages(m: Message): string[] {
  if (m.kind === 'text') return m.role === 'user' ? [] : extractImagePaths(String(m.content || ''));
  if (m.kind !== 'tool_use') return [];
  const input = parseInput(m.toolInput);
  if (m.toolName === 'SendUserFile' && Array.isArray(input.files)) {
    return input.files.flatMap((file) => extractImagePaths('`' + String(file) + '`'));
  }
  if (m.toolName === 'AskUserQuestion') return inputQuestions(input).flatMap(namedImages);
  return [];
}

/** The images of the last message that showed the person any, within the current turn. */
export function findRecentImagePaths(messages: Message[]): string[] {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (m.kind === 'text' && m.role === 'user') return [];
    const paths = shownImages(m);
    if (paths.length > 0) return paths.slice(0, MAX_IMAGES);
  }
  return [];
}

/** The file name of a path. */
export const fileName = (path: string): string => path.split(/[\\/]/).filter(Boolean).pop() ?? path;

/** A question's text with each image path cut to its file name: the image itself is shown below it. */
export function questionDisplayText(text: string): string {
  return extractImagePaths(text).reduce((shown, path) => {
    const name = fileName(path);
    return shown.split('`' + path + '`').join(name).split(path).join(name);
  }, text);
}
