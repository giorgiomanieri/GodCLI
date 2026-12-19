/** Colours for the code blocks of the chat, with the parsers the editor already ships (loaded on first use). */
import { LanguageSupport, StreamLanguage, type Language, type StreamParser } from '@codemirror/language';
import { classHighlighter, highlightTree } from '@lezer/highlight';

const legacy = (p: Promise<StreamParser<unknown>>) => p.then((m) => StreamLanguage.define(m));
const modern = (p: Promise<LanguageSupport>) => p.then((s) => s.language);

/** The parser of a fence's language name ("ts", "python", "sh"…); undefined: left plain. */
function languageOf(lang: string): Promise<Language> | undefined {
  switch (lang.toLowerCase()) {
    case 'js': case 'javascript': case 'jsx': case 'mjs': case 'cjs':
      return modern(import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true })));
    case 'ts': case 'typescript': case 'tsx':
      return modern(import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true, jsx: true })));
    case 'json': case 'jsonc': case 'json5':
      return modern(import('@codemirror/lang-json').then((m) => m.json()));
    case 'css': case 'scss': case 'less':
      return modern(import('@codemirror/lang-css').then((m) => m.css()));
    case 'html': case 'htm': case 'vue': case 'svelte':
      return modern(import('@codemirror/lang-html').then((m) => m.html()));
    case 'md': case 'markdown':
      return modern(import('@codemirror/lang-markdown').then((m) => m.markdown()));
    case 'py': case 'python':
      return modern(import('@codemirror/lang-python').then((m) => m.python()));
    case 'go': case 'golang':
      return modern(import('@codemirror/lang-go').then((m) => m.go()));
    case 'rs': case 'rust':
      return modern(import('@codemirror/lang-rust').then((m) => m.rust()));
    case 'java': case 'kotlin': case 'kt':
      return modern(import('@codemirror/lang-java').then((m) => m.java()));
    case 'c': case 'h': case 'cpp': case 'c++': case 'cc': case 'hpp': case 'cs': case 'csharp':
      return modern(import('@codemirror/lang-cpp').then((m) => m.cpp()));
    case 'sql':
      return modern(import('@codemirror/lang-sql').then((m) => m.sql()));
    case 'yaml': case 'yml':
      return modern(import('@codemirror/lang-yaml').then((m) => m.yaml()));
    case 'xml': case 'svg': case 'xaml':
      return modern(import('@codemirror/lang-xml').then((m) => m.xml()));
    case 'php':
      return modern(import('@codemirror/lang-php').then((m) => m.php()));
    case 'sh': case 'bash': case 'shell': case 'zsh': case 'console':
      return legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell));
    case 'ps1': case 'powershell': case 'pwsh':
      return legacy(import('@codemirror/legacy-modes/mode/powershell').then((m) => m.powerShell));
    case 'toml':
      return legacy(import('@codemirror/legacy-modes/mode/toml').then((m) => m.toml));
    case 'ini': case 'properties': case 'env':
      return legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties));
    case 'rb': case 'ruby':
      return legacy(import('@codemirror/legacy-modes/mode/ruby').then((m) => m.ruby));
    case 'lua':
      return legacy(import('@codemirror/legacy-modes/mode/lua').then((m) => m.lua));
    case 'dockerfile': case 'docker':
      return legacy(import('@codemirror/legacy-modes/mode/dockerfile').then((m) => m.dockerFile));
  }
  return undefined;
}

/** Replaces the text of code with the same text in spans whose tok-* classes colour it (more.css). */
export async function highlightInto(code: HTMLElement, text: string, lang: string) {
  const language = await languageOf(lang);
  if (!language || code.textContent !== text) return;
  const tree = language.parser.parse(text);
  const out = document.createDocumentFragment();
  let at = 0;
  highlightTree(tree, classHighlighter, (from, to, classes) => {
    if (from > at) out.append(text.slice(at, from));
    const span = document.createElement('span');
    span.className = classes;
    span.textContent = text.slice(from, to);
    out.append(span);
    at = to;
  });
  if (at < text.length) out.append(text.slice(at));
  code.replaceChildren(out);
}
