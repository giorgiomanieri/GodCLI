import DOMPurify from 'dompurify';
import { marked } from 'marked';

marked.setOptions({ gfm: true, breaks: false });
// Task lists ("- [x]") as characters: inputs are not allowed in a message.
marked.use({ renderer: { checkbox: ({ checked }) => (checked ? '\u2611 ' : '\u2610 ') } });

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
