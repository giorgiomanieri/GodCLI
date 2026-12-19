import DOMPurify from 'dompurify';
import { marked, type TokenizerAndRendererExtension } from 'marked';

/**
 * A path in running text, as CodeCLI's remarkFilePaths finds it: a drive path,
 * or a home or system path, up to a space or a character no Windows name has.
 * Not inside a word or an address, which the look-behind keeps out.
 */
const PATH_BODY = '(?:[A-Za-z]:[\\\\/](?![\\\\/])|~[\\\\/]|/(?:home|Users|tmp|mnt|opt|srv|root|var|etc)/)[^\\s<>"|?*\\x60]+';
const DRIVE_PATH = new RegExp('(?<![\\w/\\\\:.])' + PATH_BODY);
const PATH_AT_START = new RegExp('^' + PATH_BODY);

const escapeHtml = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** Paths in the text become inline code, which the chat makes clickable (links.ts chatPathHandlers). */
const filePaths: TokenizerAndRendererExtension = {
  name: 'filePath',
  level: 'inline',
  start: (src) => src.match(DRIVE_PATH)?.index,
  tokenizer(src) {
    const m = PATH_AT_START.exec(src);
    if (!m) return undefined;
    // The punctuation of the sentence is not part of the path.
    const raw = m[0].replace(/[.,;:!)\]}'’»]+$/, '');
    return raw ? { type: 'filePath', raw, text: raw } : undefined;
  },
  renderer: (token) => '<code>' + escapeHtml(String(token.text)) + '</code>',
};

marked.setOptions({ gfm: true, breaks: false });
// Task lists ("- [x]") as characters: inputs are not allowed in a message.
marked.use({ renderer: { checkbox: ({ checked }) => (checked ? '☑ ' : '☐ ') }, extensions: [filePaths] });

/**
 * What a message may never bring into the page: forms and their fields (a
 * fake sign-in box, a button that sends something), styles (a box laid over
 * the whole window) and frames. Event handlers ("on…") DOMPurify always removes.
 */
const FORBID_TAGS = ['form', 'input', 'button', 'select', 'option', 'optgroup', 'textarea', 'fieldset', 'datalist', 'output', 'style', 'iframe', 'frame', 'object', 'embed', 'base', 'meta', 'link'];
const FORBID_ATTR = ['style', 'form', 'formaction', 'formmethod', 'formtarget', 'action', 'srcset', 'ping'];

/** Markdown to HTML that is safe to put in the page: scripts, handlers, forms, styles and frames are removed. */
export function renderMarkdown(text: string): string {
  const html = marked.parse(text, { async: false }) as string;
  return DOMPurify.sanitize(html, { USE_PROFILES: { html: true }, FORBID_TAGS, FORBID_ATTR });
}
