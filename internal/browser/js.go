package browser

// The scripts run on the page. Each one gets prelude (with the session's own ref
// attribute) and its arguments as ARG0, ARG1…

const prelude = `
const A = __ATTR__;
const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
const vis = (el) => {
  if (!el || !el.isConnected) return false;
  if (el.checkVisibility && !el.checkVisibility({ visibilityProperty: true })) return false;
  const r = el.getBoundingClientRect();
  return r.width > 0 && r.height > 0;
};
const INTERACTIVE = 'a[href],button,input,select,textarea,summary,label,[role=button],[role=link],[role=tab],[role=menuitem],[role=option],[role=checkbox],[role=radio],[role=switch],[role=combobox],[role=textbox],[contenteditable=""],[contenteditable=true],[onclick]';
const nameOf = (el) => {
  let s = el.getAttribute('aria-label');
  if (!s) {
    const by = el.getAttribute('aria-labelledby');
    if (by) s = by.split(/\s+/).map((id) => { const e = document.getElementById(id); return e ? e.innerText : ''; }).join(' ');
  }
  if (!s && el.labels && el.labels.length) s = el.labels[0].innerText;
  if (!s && el.tagName === 'INPUT' && ['button', 'submit', 'reset'].includes(el.type)) s = el.value;
  if (!s) s = el.getAttribute('alt') || el.getAttribute('title') || el.getAttribute('placeholder');
  if (!s && !['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName)) s = el.innerText;
  return norm(s).slice(0, 100);
};
const describe = (el) => { const n = nameOf(el); return el.tagName.toLowerCase() + (n ? ' "' + n.slice(0, 60) + '"' : ''); };
const find = (t) => {
  if (t.ref) {
    const el = document.querySelector('[' + A + '="' + CSS.escape(t.ref) + '"]');
    if (!el) throw new Error('no element ' + t.ref + ' on the page now: take a new browser_snapshot');
    return el;
  }
  if (t.selector) {
    let el;
    try { el = document.querySelector(t.selector); } catch (e) { throw new Error('not a valid CSS selector: ' + t.selector); }
    if (!el) throw new Error('nothing on the page matches ' + t.selector);
    return el;
  }
  if (t.text) {
    const want = norm(t.text).toLowerCase();
    let best = null, score = Infinity;
    for (const el of document.querySelectorAll('body *')) {
      if (!vis(el)) continue;
      const label = norm(el.getAttribute('aria-label') || (el.tagName === 'INPUT' ? (el.value || el.placeholder) : el.innerText)).toLowerCase();
      if (!label.includes(want)) continue;
      const sc = label.length + (el.matches(INTERACTIVE) ? 0 : 100000) - (label === want ? 50000 : 0);
      if (sc < score) { best = el; score = sc; }
    }
    if (!best) throw new Error('no visible element shows the text "' + t.text + '"');
    return best;
  }
  throw new Error('say which element: ref, selector or text');
};
`

const snapshotJS = `
document.querySelectorAll('[' + A + ']').forEach((e) => e.removeAttribute(A));
const lines = []; let size = 0, n = 0, cut = false;
const push = (s) => {
  if (cut) return;
  if (lines.length >= 1500 || size + s.length > 40000) { cut = true; return; }
  lines.push(s); size += s.length + 1;
};
const ACT = new Set(['link', 'button', 'combobox', 'listbox', 'textbox', 'searchbox', 'checkbox', 'radio', 'slider', 'spinbutton', 'switch', 'tab', 'menuitem', 'menuitemcheckbox', 'menuitemradio', 'option', 'treeitem', 'file input', 'clickable']);
const roleOf = (el) => {
  const r = el.getAttribute('role');
  if (r && r !== 'presentation' && r !== 'none') return r;
  const tag = el.tagName;
  if (tag === 'A') return el.hasAttribute('href') ? 'link' : '';
  if (tag === 'BUTTON' || tag === 'SUMMARY') return 'button';
  if (tag === 'SELECT') return 'combobox';
  if (tag === 'TEXTAREA') return 'textbox';
  if (tag === 'INPUT') {
    const t = (el.type || 'text').toLowerCase();
    if (t === 'hidden') return '';
    if (['button', 'submit', 'reset', 'image'].includes(t)) return 'button';
    if (t === 'checkbox' || t === 'radio') return t;
    if (t === 'range') return 'slider';
    if (t === 'file') return 'file input';
    return 'textbox';
  }
  if (el.isContentEditable && !(el.parentElement && el.parentElement.isContentEditable)) return 'textbox';
  if (/^H[1-6]$/.test(tag)) return 'heading';
  if (tag === 'IMG') return 'img';
  if (el.hasAttribute('onclick')) return 'clickable';
  return '';
};
const SKIP = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'HEAD', 'META', 'LINK']);
const walk = (root) => {
  for (const c of root.childNodes) {
    if (cut) return;
    if (c.nodeType === 3) { const s = norm(c.textContent); if (s) push('- text ' + JSON.stringify(s.slice(0, 300))); continue; }
    if (c.nodeType !== 1) continue;
    const tag = c.tagName.toUpperCase();
    if (SKIP.has(tag) || tag === 'SVG' || c.getAttribute('aria-hidden') === 'true') continue;
    if (!vis(c) && getComputedStyle(c).display !== 'contents') continue;
    const role = roleOf(c);
    if (ACT.has(role)) {
      const ref = 'e' + (++n);
      c.setAttribute(A, ref);
      let line = '- [' + ref + '] ' + role;
      const name = nameOf(c);
      if (name) line += ' ' + JSON.stringify(name);
      if (role === 'checkbox' || role === 'radio') line += c.checked || c.getAttribute('aria-checked') === 'true' ? ' (checked)' : ' (not checked)';
      if (role === 'textbox' && 'value' in c && c.type !== 'password' && c.value) line += ' value=' + JSON.stringify(String(c.value).slice(0, 100));
      if (role === 'textbox' && c.type === 'password') line += ' (password)';
      if (tag === 'SELECT' && c.selectedOptions.length) line += ' selected=' + JSON.stringify(norm(c.selectedOptions[0].textContent).slice(0, 80));
      if (role === 'link') { const h = c.getAttribute('href') || ''; if (h && !h.startsWith('javascript:')) line += ' -> ' + h.slice(0, 120); }
      if (c.disabled || c.getAttribute('aria-disabled') === 'true') line += ' (disabled)';
      push(line);
      if (role === 'clickable') walk(c);
      continue;
    }
    if (role === 'heading') { const s = norm(c.innerText); if (s) push('- heading ' + JSON.stringify(s.slice(0, 200))); continue; }
    if (role === 'img') { const alt = norm(c.getAttribute('alt')); if (alt) push('- img ' + JSON.stringify(alt.slice(0, 120))); continue; }
    if (tag === 'IFRAME') { push('- iframe (its content is not shown)'); continue; }
    if (c.shadowRoot) walk(c.shadowRoot);
    walk(c);
  }
};
walk(document.body || document.documentElement);
return { lines, cut };
`

const clickJS = `
const el = find(ARG0);
el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
const r = el.getBoundingClientRect();
if (r.width === 0 || r.height === 0) throw new Error(describe(el) + ' is not visible');
const x = r.left + r.width / 2, y = r.top + r.height / 2;
const hit = document.elementFromPoint(x, y);
const covered = hit && hit !== el && !el.contains(hit) && !hit.contains(el) ? describe(hit) : '';
return { x, y, what: describe(el), covered };
`

const focusJS = `
const el = find(ARG0);
el.scrollIntoView({ block: 'center', behavior: 'instant' });
el.focus();
if (el.tagName === 'INPUT' && ['file', 'checkbox', 'radio', 'button', 'submit', 'reset', 'image'].includes(el.type)) throw new Error(describe(el) + ' does not take text');
if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') { if (el.select) el.select(); }
else if (el.isContentEditable) { const rg = document.createRange(); rg.selectNodeContents(el); const sel = getSelection(); sel.removeAllRanges(); sel.addRange(rg); }
else throw new Error(describe(el) + ' does not take text');
return true;
`

const fillJS = `
const el = find(ARG0);
const v = ARG1;
el.scrollIntoView({ block: 'center', behavior: 'instant' });
const fire = () => { el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); };
if (el.tagName === 'SELECT') {
  const want = norm(v).toLowerCase();
  const o = [...el.options].find((o) => o.value.toLowerCase() === want || norm(o.textContent).toLowerCase() === want);
  if (!o) throw new Error('no option "' + v + '" in ' + describe(el));
  el.value = o.value; fire();
  return { done: true };
}
if (el.tagName === 'INPUT' && (el.type === 'checkbox' || el.type === 'radio')) {
  const on = ['true', 'on', 'yes', '1', 'checked'].includes(norm(v).toLowerCase());
  if (el.checked !== on) el.click();
  return { done: true };
}
if (el.tagName === 'INPUT' && el.type === 'file') throw new Error('use browser_upload_file for a file input');
el.focus();
if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') {
  if (v === '') {
    const proto = el.tagName === 'INPUT' ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
    Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, ''); fire();
    return { done: true };
  }
  if (el.select) el.select();
  return { done: false };
}
if (el.isContentEditable) { const rg = document.createRange(); rg.selectNodeContents(el); const sel = getSelection(); sel.removeAllRanges(); sel.addRange(rg); return { done: v === '' }; }
throw new Error(describe(el) + ' is not a form field');
`

const selectJS = `
const el = find(ARG0);
if (el.tagName !== 'SELECT') throw new Error(describe(el) + ' is not a select');
const want = ARG1.map((v) => norm(v).toLowerCase());
const match = (o) => want.includes(o.value.toLowerCase()) || want.includes(norm(o.textContent).toLowerCase());
const chosen = [...el.options].filter(match);
if (!chosen.length) throw new Error('no option matches. The options: ' + [...el.options].slice(0, 30).map((o) => norm(o.textContent)).join(' | '));
if (el.multiple) for (const o of el.options) o.selected = chosen.includes(o);
else el.value = chosen[0].value;
el.dispatchEvent(new Event('input', { bubbles: true }));
el.dispatchEvent(new Event('change', { bubbles: true }));
return { selected: (el.multiple ? chosen : [chosen[0]]).map((o) => norm(o.textContent)) };
`

const fileInputJS = `
const el = find(ARG0);
if (el.tagName !== 'INPUT' || el.type !== 'file') throw new Error(describe(el) + ' is not a file input');
if (ARG1 > 1 && !el.multiple) throw new Error('this file input takes one file');
return el;
`

const waitJS = `
if (ARG1 && !location.href.includes(ARG1)) return false;
if (ARG0 && !(document.body && norm(document.body.innerText).toLowerCase().includes(norm(ARG0).toLowerCase()))) return false;
return true;
`
