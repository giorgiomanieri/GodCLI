/**
 * The pictures and videos a question card shows: only those the question names. The agent
 * decides whether to attach any (internal/server/question_images_routes.go).
 */

const MAX_IMAGES = 6;

/** What a question card question carries: its text and its options. */
export type QuestionLike = { question: string; options: { label: string; description: string }[] };

const IMAGE_EXTENSION = String.raw`\.(?:png|jpe?g|gif|webp|mp4|webm|mov)`;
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

/** The pictures and videos the agent attached to the question at `index`; none when they repeat the question above. */
export function selectQuestionImages(questions: QuestionLike[], index: number): string[] {
  const own = namedImages(questions[index]);
  const key = (paths: string[]) => paths.map(comparisonKey).join('\n');
  return index > 0 && key(own) === key(namedImages(questions[index - 1])) ? [] : own;
}

/** The file name of a path. */
export const fileName = (path: string): string => path.split(/[\\/]/).filter(Boolean).pop() ?? path;

/** Whether a named path is a video, shown with a player. */
export const isVideoPath = (path: string): boolean => /\.(?:mp4|webm|mov)$/i.test(path);

/** A question's text with each image path cut to its file name: the image itself is shown below it. */
export function questionDisplayText(text: string): string {
  return extractImagePaths(text).reduce((shown, path) => {
    const name = fileName(path);
    return shown.split('`' + path + '`').join(name).split(path).join(name);
  }, text);
}
