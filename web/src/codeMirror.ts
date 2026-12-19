/** CodeMirror 6, loaded only when a file is opened (import('@/codeMirror')). */
import { HighlightStyle, LanguageSupport, StreamLanguage, bracketMatching, foldGutter, foldKeymap, indentOnInput, syntaxHighlighting, type StreamParser } from '@codemirror/language';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { highlightSelectionMatches, searchKeymap } from '@codemirror/search';
import { Compartment, EditorState, type Extension, type Text } from '@codemirror/state';
import { EditorView, crosshairCursor, drawSelection, dropCursor, highlightActiveLine, highlightActiveLineGutter, highlightSpecialChars, keymap, lineNumbers, rectangularSelection } from '@codemirror/view';
import { tags } from '@lezer/highlight';

const legacy = (p: Promise<StreamParser<unknown>>) => p.then((m) => new LanguageSupport(StreamLanguage.define(m)));

/** The language of a file by its name, loaded on demand; undefined: plain text. */
function languageFor(name: string): Promise<LanguageSupport> | undefined {
  const lower = name.toLowerCase();
  const ext = lower.includes('.') ? lower.slice(lower.lastIndexOf('.') + 1) : lower;
  if (lower === 'dockerfile' || lower.endsWith('.dockerfile')) return legacy(import('@codemirror/legacy-modes/mode/dockerfile').then((m) => m.dockerFile));
  switch (ext) {
    case 'js': case 'mjs': case 'cjs': case 'jsx':
      return import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true }));
    case 'ts': case 'mts': case 'cts':
      return import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true }));
    case 'tsx':
      return import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true, jsx: true }));
    case 'json': case 'jsonc': case 'json5': case 'webmanifest':
      return import('@codemirror/lang-json').then((m) => m.json());
    case 'css': case 'scss': case 'less':
      return import('@codemirror/lang-css').then((m) => m.css());
    case 'html': case 'htm': case 'vue': case 'svelte':
      return import('@codemirror/lang-html').then((m) => m.html());
    case 'md': case 'markdown': case 'mdx':
      return import('@codemirror/lang-markdown').then((m) => m.markdown());
    case 'py': case 'pyw':
      return import('@codemirror/lang-python').then((m) => m.python());
    case 'go':
      return import('@codemirror/lang-go').then((m) => m.go());
    case 'rs':
      return import('@codemirror/lang-rust').then((m) => m.rust());
    case 'java':
      return import('@codemirror/lang-java').then((m) => m.java());
    case 'c': case 'h': case 'cpp': case 'cc': case 'cxx': case 'hpp': case 'hh':
      return import('@codemirror/lang-cpp').then((m) => m.cpp());
    case 'sql':
      return import('@codemirror/lang-sql').then((m) => m.sql());
    case 'yaml': case 'yml':
      return import('@codemirror/lang-yaml').then((m) => m.yaml());
    case 'xml': case 'svg': case 'xaml': case 'csproj': case 'props': case 'plist':
      return import('@codemirror/lang-xml').then((m) => m.xml());
    case 'php':
      return import('@codemirror/lang-php').then((m) => m.php());
    case 'sh': case 'bash': case 'zsh':
      return legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell));
    case 'ps1': case 'psm1': case 'psd1':
      return legacy(import('@codemirror/legacy-modes/mode/powershell').then((m) => m.powerShell));
    case 'toml':
      return legacy(import('@codemirror/legacy-modes/mode/toml').then((m) => m.toml));
    case 'ini': case 'cfg': case 'properties': case 'env':
      return legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties));
    case 'lua':
      return legacy(import('@codemirror/legacy-modes/mode/lua').then((m) => m.lua));
    case 'rb':
      return legacy(import('@codemirror/legacy-modes/mode/ruby').then((m) => m.ruby));
    case 'swift':
      return legacy(import('@codemirror/legacy-modes/mode/swift').then((m) => m.swift));
    case 'kt': case 'kts':
      return legacy(import('@codemirror/legacy-modes/mode/clike').then((m) => m.kotlin));
    case 'cs':
      return legacy(import('@codemirror/legacy-modes/mode/clike').then((m) => m.csharp));
    case 'diff': case 'patch':
      return legacy(import('@codemirror/legacy-modes/mode/diff').then((m) => m.diff));
  }
  return undefined;
}

// Colours from the palette (styles.css and workspace.css), so every theme fits.
const theme = EditorView.theme({
  '&': { height: '100%', color: 'var(--text)', backgroundColor: 'var(--surface)', fontSize: 'var(--ws-code-size, 13px)' },
  '.cm-scroller': { fontFamily: 'var(--mono)', lineHeight: '1.55' },
  '.cm-content': { caretColor: 'var(--accent)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--accent)' },
  '&.cm-focused': { outline: 'none' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
    backgroundColor: 'color-mix(in srgb, var(--accent) 24%, transparent)',
  },
  '.cm-gutters': { backgroundColor: 'var(--surface)', color: 'var(--text-3)', borderRight: '1px solid var(--border)' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--accent) 6%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'color-mix(in srgb, var(--accent) 10%, transparent)', color: 'var(--text)' },
  '.cm-matchingBracket': { backgroundColor: 'color-mix(in srgb, var(--accent) 22%, transparent)', outline: '1px solid color-mix(in srgb, var(--accent) 45%, transparent)' },
  '.cm-searchMatch': { backgroundColor: 'color-mix(in srgb, var(--warning) 28%, transparent)' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'color-mix(in srgb, var(--warning) 50%, transparent)' },
  '.cm-selectionMatch': { backgroundColor: 'color-mix(in srgb, var(--accent) 12%, transparent)' },
  '.cm-panels': { backgroundColor: 'var(--surface-2)', color: 'var(--text)', borderColor: 'var(--border)' },
  '.cm-panel input, .cm-panel button': { font: 'inherit', fontSize: 'var(--fs-sm)' },
  '.cm-panel input[type=text], .cm-textfield': { background: 'var(--surface)', color: 'var(--text)', border: '1px solid var(--border-strong)', borderRadius: '6px' },
  '.cm-button': { backgroundImage: 'none', background: 'var(--surface)', color: 'var(--text)', border: '1px solid var(--border-strong)', borderRadius: '6px' },
  '.cm-foldPlaceholder': { background: 'var(--surface-3)', border: 'none', color: 'var(--text-2)' },
  '.cm-tooltip': { background: 'var(--surface)', border: '1px solid var(--border-strong)', color: 'var(--text)' },
});

const highlight = HighlightStyle.define([
  { tag: [tags.keyword, tags.operatorKeyword, tags.modifier, tags.controlKeyword], color: 'var(--ws-tok-keyword)' },
  { tag: [tags.string, tags.special(tags.string), tags.regexp, tags.character], color: 'var(--ws-tok-string)' },
  { tag: [tags.number, tags.bool, tags.null, tags.atom], color: 'var(--ws-tok-number)' },
  { tag: [tags.comment, tags.lineComment, tags.blockComment, tags.docComment], color: 'var(--ws-tok-comment)', fontStyle: 'italic' },
  { tag: [tags.function(tags.variableName), tags.function(tags.propertyName), tags.macroName], color: 'var(--ws-tok-function)' },
  { tag: [tags.typeName, tags.className, tags.namespace, tags.standard(tags.typeName)], color: 'var(--ws-tok-type)' },
  { tag: [tags.propertyName, tags.attributeName], color: 'var(--ws-tok-property)' },
  { tag: [tags.tagName, tags.angleBracket], color: 'var(--ws-tok-tag)' },
  { tag: [tags.definition(tags.variableName), tags.self], color: 'var(--ws-tok-def)' },
  { tag: [tags.meta, tags.processingInstruction, tags.annotation], color: 'var(--text-3)' },
  { tag: tags.heading, color: 'var(--ws-tok-keyword)', fontWeight: '600' },
  { tag: tags.link, color: 'var(--accent)', textDecoration: 'underline' },
  { tag: tags.emphasis, fontStyle: 'italic' },
  { tag: tags.strong, fontWeight: '600' },
  { tag: tags.inserted, color: 'var(--success)' },
  { tag: tags.deleted, color: 'var(--danger)' },
  { tag: tags.invalid, color: 'var(--danger)' },
]);

export type EditorHandle = {
  text(): string;
  /** Replaces the whole text and takes it as saved. */
  reset(text: string): void;
  /** The current text is now the saved one. */
  markSaved(): void;
  dirty(): boolean;
  goto(line: number, col?: number): void;
  focus(): void;
  destroy(): void;
};

export type EditorOptions = {
  text: string;
  fileName: string;
  readOnly?: boolean;
  onDirty: (dirty: boolean) => void;
  onSave: () => void;
};

/** An editor in parent, with highlighting for the file's language, Ctrl+S, search (Ctrl+F) and undo. */
export function mountEditor(parent: HTMLElement, o: EditorOptions): EditorHandle {
  const lang = new Compartment();
  let saved: Text;
  let wasDirty = false;
  const report = (doc: Text) => {
    const d = !doc.eq(saved);
    if (d !== wasDirty) {
      wasDirty = d;
      o.onDirty(d);
    }
  };
  const extensions: Extension[] = [
    lineNumbers(),
    highlightActiveLineGutter(),
    highlightSpecialChars(),
    history(),
    foldGutter(),
    drawSelection(),
    dropCursor(),
    EditorState.allowMultipleSelections.of(true),
    indentOnInput(),
    syntaxHighlighting(highlight),
    bracketMatching(),
    rectangularSelection(),
    crosshairCursor(),
    highlightActiveLine(),
    highlightSelectionMatches(),
    keymap.of([
      { key: 'Mod-s', preventDefault: true, run: () => (o.onSave(), true) },
      ...defaultKeymap,
      ...searchKeymap,
      ...historyKeymap,
      ...foldKeymap,
      indentWithTab,
    ]),
    theme,
    lang.of([]),
    EditorState.readOnly.of(!!o.readOnly),
    EditorView.updateListener.of((u) => u.docChanged && report(u.state.doc)),
  ];
  const view = new EditorView({ parent, state: EditorState.create({ doc: o.text, extensions }) });
  saved = view.state.doc;
  void languageFor(o.fileName)?.then((l) => view.dispatch({ effects: lang.reconfigure(l) })).catch(() => undefined);
  return {
    text: () => view.state.doc.toString(),
    reset(text) {
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
      saved = view.state.doc;
      report(saved);
    },
    markSaved() {
      saved = view.state.doc;
      report(saved);
    },
    dirty: () => !view.state.doc.eq(saved),
    goto(line, col = 1) {
      const doc = view.state.doc;
      const l = doc.line(Math.max(1, Math.min(line, doc.lines)));
      const pos = Math.min(l.from + Math.max(0, col - 1), l.to);
      view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'center' }) });
      view.focus();
    },
    focus: () => view.focus(),
    destroy: () => view.destroy(),
  };
}
