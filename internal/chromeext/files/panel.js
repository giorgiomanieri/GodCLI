// The side panel: a chat with GodCLI's sessions, beside the page. It talks to GodCLI on a
// connection of its own (internal/server/panel.go), and to the worker only for the page the
// person asks about and for the sites the agents want to use.

const $ = (id) => document.getElementById(id);
const t = (k, ...a) => chrome.i18n.getMessage(k, a);
const NAMES = { claude: 'Claude', codex: 'Codex', cursor: 'Cursor', opencode: 'OpenCode', ollama: 'Ollama', api: 'API' };
const nameOf = (p) => NAMES[p] || p;

let sock;
let ready = false;
let calls = 0;
const waiting = new Map();
let agents = [];
/** The window the panel is beside: it has a chat of its own, archived when the window closes. */
let windowId = 0;
/** The chat shown: { provider, id, cwd }; id '' is a new one, which belongs to no project. */
let cur = { provider: 'claude', id: '', cwd: '' };
/** What a new chat starts with: { provider, model }. */
let pick;
let shown = new Map();
/** What the person wrote and the transcript does not have yet. */
let sending = [];
let state = '';
let error = '';
let requests = [];
let question;
let sites = [];
/** The files for the next message: { file, url (a picture's), name (once GodCLI has it), done }. */
let files = [];
/** The pictures sent from here, by the name GodCLI gave them: the chat shows them. */
const pictures = new Map();
const MAX_FILE = 500 * 1024 * 1024;
const MAX_IMAGE = 10 * 1024 * 1024; // a larger one is made smaller: the models take no larger one
const PART = 6 * 1024 * 1024; // what goes in one message of the connection
const MAX_FILES = 9; // ten a message, and one is the page
/** The page last given, and to which session: the same one is not sent again. */
let given = { id: '', page: '' };

// --- The connection ---

async function connect() {
  let cfg;
  try {
    cfg = await config();
  } catch {
    return void setTimeout(connect, 3000);
  }
  const s = new WebSocket('ws://127.0.0.1:' + cfg.port + '/api/hooks/extension/panel');
  const nonce = hex(crypto.getRandomValues(new Uint8Array(16)));
  let checked = false;
  sock = s;
  s.onopen = () => s.send(JSON.stringify({ hello: 1, nonce }));
  s.onmessage = async (e) => {
    const m = JSON.parse(e.data);
    if (!checked) {
      checked = true;
      if (m.proof !== (await proof(cfg.token, 'server', nonce))) return s.close(); // not GodCLI
      return s.send(JSON.stringify({ proof: await proof(cfg.token, 'extension', m.nonce) }));
    }
    if (m.ready) {
      ready = true;
      return void start();
    }
    if (m.event) return onEvent(m.event);
    const w = waiting.get(m.id);
    waiting.delete(m.id);
    if (m.error) w?.no(new Error(m.error));
    else w?.ok(m.result);
  };
  s.onclose = () => {
    ready = false;
    for (const w of waiting.values()) w.no(new Error(t('panelOff')));
    waiting.clear();
    drawState();
    setTimeout(connect, 2000);
  };
}

function call(method, params = {}) {
  if (!ready) return Promise.reject(new Error(t('panelOff')));
  return new Promise((ok, no) => {
    waiting.set(++calls, { ok, no });
    sock.send(JSON.stringify({ id: calls, method, params }));
  });
}

async function start() {
  if (!pick) {
    windowId = (await chrome.windows.getCurrent()).id;
    const { chats = {}, model } = await chrome.storage.local.get(['chats', 'model']);
    pick = model || { provider: 'claude', model: '' };
    cur = chats[windowId] || { provider: pick.provider, id: '', cwd: '' };
  }
  call('agents').then(drawModels, () => {});
  await show(cur);
}

async function keep(chat) {
  const { chats = {} } = await chrome.storage.local.get('chats');
  chats[windowId] = chat;
  await chrome.storage.local.set({ chats });
}

// --- The session shown ---

async function show(next, previous) {
  cur = next;
  shown = new Map();
  requests = [];
  question = undefined;
  state = error = '';
  void keep(cur);
  $('fresh').hidden = !!cur.id;
  const mine = cur;
  try {
    const r = await call('open', { provider: cur.provider, sessionId: cur.id, window: windowId, previous });
    if (cur !== mine) return;
    merge(r.messages || []);
    state = r.state || '';
    requests = [...(r.permissions || [])];
  } catch (e) {
    if (cur === mine) error = e.message;
  }
  draw(true);
}

const isCur = (e) => e.provider === cur.provider && e.sessionId === cur.id && cur.id !== '';

function onEvent(e) {
  switch (e.type) {
    case 'messages':
      if (!isCur(e)) return;
      merge(e.messages);
      return draw();
    case 'activity':
      if (!isCur(e)) return;
      state = e.closed ? '' : e.state;
      if (state !== 'waiting') question = undefined;
      drawCards();
      return drawState();
    case 'session_started':
      // After /clear, or on another account, the conversation goes on under a new id.
      if (e.previousSessionId && e.previousSessionId === cur.id && e.provider === cur.provider) void show({ ...cur, id: e.sessionId }, cur.id);
      return;
    case 'permission':
      if (isCur(e.request)) requests.push(e.request);
      return drawCards();
    case 'permission_resolved':
      requests = requests.filter((r) => r.id !== e.id);
      return drawCards();
    case 'attention':
      // A session that is starting may not have its id yet: then its folder tells.
      if (!isCur(e) && !(sending.length && !cur.id && e.provider === cur.provider && !e.sessionId)) return;
      question = e.question ? { ...e.question, reason: e.reason } : undefined;
      if (!e.question) error = e.reason;
      drawCards();
      return drawState();
  }
}

function merge(list) {
  for (const m of list) {
    if (!shown.has(m.id) && m.kind === 'text' && m.role === 'user' && !m.isLocalCommand) sending.shift();
    shown.set(m.id, m);
  }
}

// --- The files given with a message ---

function base64(file) {
  return new Promise((ok, no) => {
    const r = new FileReader();
    r.onload = () => ok(String(r.result).split(',')[1] || '');
    r.onerror = () => no(r.error);
    r.readAsDataURL(file);
  });
}

/** An image over the limit, as a smaller JPEG. */
async function smaller(file) {
  const bitmap = await createImageBitmap(file);
  let scale = Math.min(1, 4096 / Math.max(bitmap.width, bitmap.height));
  for (;;) {
    const c = new OffscreenCanvas(Math.max(1, Math.round(bitmap.width * scale)), Math.max(1, Math.round(bitmap.height * scale)));
    const g = c.getContext('2d');
    g.fillStyle = '#fff';
    g.fillRect(0, 0, c.width, c.height);
    g.drawImage(bitmap, 0, 0, c.width, c.height);
    const jpg = await c.convertToBlob({ type: 'image/jpeg', quality: 0.85 });
    if (jpg.size <= MAX_IMAGE) {
      bitmap.close();
      return new File([jpg], file.name.replace(/\.[^.]+$/, '') + '.jpg', { type: 'image/jpeg' });
    }
    scale *= 0.7;
  }
}

/** Gives a file to GodCLI, a part at a time; stops when it was taken away meanwhile. */
async function give(f) {
  const file = f.url && f.file.size > MAX_IMAGE ? await smaller(f.file) : f.file;
  let upload = '';
  for (let at = 0; ; at += PART) {
    const more = at + PART < file.size;
    const r = await call('attach', { name: file.name, data: await base64(file.slice(at, at + PART)), upload, more });
    if (!more) return r;
    if (!files.includes(f)) throw new Error('removed');
    upload = r.upload;
  }
}

function addFiles(list) {
  error = '';
  for (const file of list) {
    if (file.size > MAX_FILE) {
      error = t('fileTooBig', file.name);
      continue;
    }
    if (files.length >= MAX_FILES) {
      error = t('tooManyFiles', String(MAX_FILES));
      break;
    }
    const f = { file, url: /^image\/(png|jpeg|webp|gif)$/.test(file.type) ? URL.createObjectURL(file) : '' };
    files.push(f);
    f.done = give(f)
      .then((r) => {
        f.name = r.name;
        if (f.url) pictures.set(r.name, f.url);
      })
      .catch((e) => {
        if (!files.includes(f)) return;
        files = files.filter((x) => x !== f);
        fail(new Error(file.name + ': ' + e.message));
      })
      .finally(drawFiles);
  }
  drawFiles();
  drawState();
}

function drawFiles() {
  $('files').hidden = !files.length;
  $('files').replaceChildren(
    ...files.map((f) => {
      const d = el('div', '', 'att' + (f.name ? '' : ' busy'));
      if (f.url) d.append(picture(f.url, f.file.name, ''));
      const x = el('button', '×');
      x.type = 'button';
      x.title = t('removeFile', f.file.name);
      x.setAttribute('aria-label', x.title);
      x.onclick = () => {
        files = files.filter((o) => o !== f);
        drawFiles();
        $('text').focus();
      };
      d.append(el('span', f.file.name), x);
      d.title = f.file.name;
      return d;
    }),
  );
}

function picture(url, name, cls) {
  const i = el('img', '', cls);
  i.src = url;
  i.alt = name;
  return i;
}

/** What a message shows of a picture: itself when it was sent from here, else that there was one. */
function pictureOf(name) {
  const url = pictures.get(name);
  return url ? picture(url, t('image'), 'pic') : el('span', '🖼 ' + t('image'), 'file');
}

async function send() {
  const text = $('text').value.trim();
  if ((!text && !files.length) || $('send').disabled) return;
  error = '';
  const to = cur;
  $('send').disabled = true;
  try {
    await Promise.all(files.map((f) => f.done));
    if (error) return; // a file did not get there: the person decides
    const [beside] = await chrome.tabs.query({ active: true, currentWindow: true });
    // The agent works in this tab (background.js).
    const home = (id) => beside && id && chrome.runtime.sendMessage({ type: 'home', owner: to.provider + ' ' + id, tabId: beside.id }).catch(() => {});
    void home(to.id);
    let page = await readPage(beside);
    const seen = page ? JSON.stringify(page) : '';
    if (page && to.id && given.id === to.id && given.page === seen) page = undefined;
    const sent = files;
    const mine = { text, page: page?.title || page?.url, files: sent };
    sending.push(mine);
    files = [];
    drawFiles();
    $('text').value = '';
    grow();
    draw(true);
    try {
      const r = await call('send', { provider: to.provider, sessionId: to.id, cwd: to.cwd, model: to.id ? '' : pick.model, text, page, files: sent.map((f) => f.name), window: windowId });
      if (page) given = { id: r.sessionId, page: seen };
      // Again: a CLI that was starting may have said it was idle meanwhile.
      void home(r.sessionId);
      if (cur === to && r.sessionId !== to.id) {
        const kept = sending;
        await show({ ...to, id: r.sessionId, cwd: r.cwd });
        if (!shown.size) sending = kept;
        draw(true);
      }
    } catch (e) {
      sending = sending.filter((x) => x !== mine);
      if (to.id) void chrome.runtime.sendMessage({ type: 'idle', owner: to.provider + ' ' + to.id }).catch(() => {});
      if (!$('text').value) $('text').value = text;
      files = [...sent, ...files].slice(0, MAX_FILES);
      drawFiles();
      throw e;
    }
  } catch (e) {
    error = e.message;
  } finally {
    $('send').disabled = false;
    draw();
  }
}

// --- The past chats ---

/** Shows the settings or the past chats in place of the chat; asked again, or with no id, the chat is back. */
function pane(id) {
  const open = !!id && $(id).hidden;
  for (const [p, button] of [['settings', 'gear'], ['past', 'history']]) {
    $(p).hidden = !(open && p === id);
    $(button).setAttribute('aria-expanded', String(!$(p).hidden));
  }
  document.body.classList.toggle('opts', open);
  return open;
}

/** The hour for today's chats, the day for the others. */
function when(iso) {
  const d = new Date(iso);
  if (isNaN(d)) return '';
  const now = new Date();
  if (d.toDateString() === now.toDateString()) return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  return d.toLocaleDateString([], { day: 'numeric', month: 'short', ...(d.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) });
}

async function listPast() {
  const box = $('past');
  let rows;
  try {
    const chats = await call('past');
    rows = chats.map((c) => {
      const b = el('button', '', 'chat');
      b.type = 'button';
      b.append(el('span', c.title || nameOf(c.provider)), el('small', when(c.lastActivity)));
      b.title = c.title;
      const here = c.provider === cur.provider && c.sessionId === cur.id;
      if (here) b.setAttribute('aria-current', 'true');
      b.onclick = () => {
        pane();
        $('text').focus();
        if (here) return;
        sending = [];
        void show({ provider: c.provider, id: c.sessionId, cwd: c.cwd });
      };
      return b;
    });
    if (!rows.length) rows = [el('p', t('noPast'), 'mut')];
  } catch (e) {
    rows = [el('p', e.message, 'mut')];
  }
  box.replaceChildren(...rows);
}

// --- What is on screen ---

function option(value, text) {
  const o = el('option', text);
  o.value = value;
  return o;
}

/** The models of every installed agent, under its name; one without a list starts with its own. */
function drawModels(list) {
  agents = list.map((a) => ({ ...a, models: a.models?.length ? a.models : [{ id: '', label: nameOf(a.provider) }] }));
  $('model').replaceChildren(
    ...agents.map((a) => {
      const g = document.createElement('optgroup');
      g.label = nameOf(a.provider);
      g.append(...a.models.map((m) => option(a.provider + ' ' + m.id, m.label || m.id)));
      return g;
    }),
  );
  const a = agents.find((x) => x.provider === pick.provider) || agents[0];
  if (!a) return;
  const m = a.models.find((x) => x.id === pick.model) || a.models.find((x) => x.id === a.defaultModel) || a.models[0];
  choose(a.provider, m.id);
}

function choose(provider, model) {
  pick = { provider, model };
  $('model').value = provider + ' ' + model;
  if (!cur.id) cur.provider = provider;
}

/** The line that says what a tool call does. */
function summary(input) {
  if (typeof input === 'string') {
    try {
      input = JSON.parse(input);
    } catch {
      return input;
    }
  }
  for (const k of ['command', 'file_path', 'path', 'pattern', 'url', 'query', 'description', 'prompt']) {
    if (typeof input?.[k] === 'string' && input[k].trim()) return input[k];
  }
  return '';
}

/** The block an answer attaches files with: the panel names them instead of showing it. */
const ATTACHED = /(^|\n)```allegati[^\S\n]*\n([\s\S]*?)(\n```[^\S\n]*(?=\n|$)|$)/g;

/** A line of the chat: what the person or the agent says. The tool calls are not shown. */
function row(m) {
  if (m.kind !== 'text' || m.isLocalCommand || m.isLocalCommandStdout || m.isCompactSummary || !(m.content || m.files?.length || m.images?.length)) return;
  const d = el('div', '', 'msg ' + (m.role === 'user' ? 'user' : 'agent'));
  const files = (m.files || []).map((f) => f.name || f.path);
  if (m.role === 'user') d.append(m.content || '');
  else {
    const said = (m.content || '').replace(ATTACHED, (_, before, lines) => {
      files.push(...lines.split('\n').map((l) => l.trim().split(/[\\/]/).pop()).filter(Boolean));
      return before;
    });
    d.append(markdown(said));
  }
  for (const i of m.images || []) d.append(pictureOf((i.path || '').split(/[\\/]/).pop()));
  for (const f of files) d.append(el('span', '📄 ' + f, 'file'));
  return d;
}

const drawn = new Map();
function draw(toEnd) {
  const log = $('log');
  // At the bottom it stays there; scrolled up, it does not move.
  const end = toEnd || log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  const nodes = [];
  const seen = new Set();
  for (const m of shown.values()) {
    const key = JSON.stringify([m.id, m.content?.length]);
    seen.add(key);
    if (!drawn.has(key)) drawn.set(key, row(m));
    if (drawn.get(key)) nodes.push(drawn.get(key));
  }
  for (const k of drawn.keys()) if (!seen.has(k)) drawn.delete(k);
  for (const s of sending) {
    const d = el('div', s.text, 'msg user wait');
    for (const f of s.files) d.append(f.url ? picture(f.url, f.file.name, 'pic') : el('span', '📄 ' + f.file.name, 'file'));
    if (s.page) d.append(el('span', '📄 ' + s.page, 'file'));
    nodes.push(d);
  }
  if (!nodes.length) nodes.push(el('p', t('panelEmpty'), 'mut'));
  // Only what changed: a selection in the text is kept.
  nodes.forEach((n, i) => {
    if (log.childNodes[i] !== n) log.insertBefore(n, log.childNodes[i] || null);
  });
  while (log.childNodes.length > nodes.length) log.lastChild.remove();
  if (end) log.scrollTop = log.scrollHeight;
  drawCards();
  drawState();
}

let stateKey = '';
function drawState() {
  $('dot').classList.toggle('on', ready);
  const busy = state === 'working' || state === 'starting' || state === 'waiting' || !!sending.length;
  // Redrawn only when it changes: the turning mark does not start again at every message.
  const key = JSON.stringify([ready, error, busy && [state, cur.provider, cur.id]]);
  if (key === stateKey) return;
  stateKey = key;
  const p = $('state');
  p.replaceChildren();
  if (!ready) return p.append(t('panelOff'));
  if (error) return p.append(el('span', error, 'err'));
  if (!busy) return;
  if (state === 'waiting') p.append(t('stateWaiting'));
  else {
    const mark = el('span', '', 'spin');
    mark.setAttribute('aria-hidden', 'true');
    p.append(mark, t('stateWorking', nameOf(cur.provider)));
  }
  if (state === 'working' && cur.id) {
    const b = el('button', t('interrupt'));
    b.onclick = () => call('interrupt', { provider: cur.provider, sessionId: cur.id }).catch(fail);
    p.append(b);
  }
}

function fail(e) {
  error = e.message;
  drawState();
}

// --- What waits for the person ---

let cardKey = '';
function drawCards() {
  const r = requests[0];
  const key = JSON.stringify([r?.id, r ? '' : question?.id, sites.map((s) => s.id)]);
  if (key === cardKey) return; // an answer being written is not lost
  cardKey = key;
  const cards = sites.map(siteCard);
  if (r) cards.push(r.toolName === 'AskUserQuestion' ? askCard(r) : toolCard(r));
  else if (question) cards.push(screenCard(question));
  $('cards').replaceChildren(...cards);
}

function card(title, ...rest) {
  const c = el('section', '', 'card');
  c.append(el('h2', title), ...rest);
  return c;
}

function buttons(...list) {
  const d = el('div', '', 'row');
  for (const [text, run, main] of list) {
    const b = el('button', text, main ? 'main' : '');
    b.type = 'button';
    b.onclick = async () => {
      for (const x of d.children) x.disabled = true;
      try {
        await run();
      } catch (e) {
        fail(e);
      }
      for (const x of d.children) x.disabled = false;
    };
    d.append(b);
  }
  return d;
}

function siteCard(s) {
  const say = (value) => () => chrome.runtime.sendMessage({ type: 'answer', id: s.id, value });
  return card(t('asks', nameOf(s.owner.split(' ')[0]) || t('agent')), el('p', s.site, 'site'), el('p', t('hint'), 'mut'),
    buttons([t('no'), say('no')], ...(s.strict ? [] : [[t('always'), say('always')]]), [t('once'), say('once'), true]));
}

function toolCard(r) {
  const answer = (a) => () => call('answer', { requestId: r.id, ...a });
  if (r.toolName === 'ExitPlanMode') {
    const plan = el('div', '', 'msg');
    plan.append(markdown(String(r.input?.plan || '')));
    return card(t('planTitle'), plan, buttons([t('no'), answer({ allow: false })], [t('approve'), answer({ allow: true }), true]));
  }
  return card(t('wantsTool', nameOf(r.provider), r.toolName), el('pre', (summary(r.input) || JSON.stringify(r.input, null, 2)).slice(0, 4000)),
    buttons([t('deny'), answer({ allow: false })], [t('always'), answer({ allow: true, alwaysAllow: true })], [t('allow'), answer({ allow: true }), true]));
}

function askCard(r) {
  const fields = (r.input?.questions || []).map((q, i) => {
    const f = el('fieldset');
    f.append(el('legend', q.question));
    const boxes = (q.options || []).map((o) => {
      const l = el('label');
      const b = el('input');
      b.type = q.multiSelect ? 'checkbox' : 'radio';
      b.name = 'q' + i;
      b.value = o.label;
      const s = el('span', o.label);
      if (o.description) s.append(el('small', o.description));
      l.append(b, s);
      f.append(l);
      return b;
    });
    const other = el('input');
    other.type = 'text';
    other.placeholder = t('other');
    other.setAttribute('aria-label', t('other'));
    if (!q.multiSelect) {
      other.oninput = () => other.value && boxes.forEach((b) => (b.checked = false));
      for (const b of boxes) b.onchange = () => (other.value = '');
    }
    f.append(other);
    return { f, q, answer: () => [...boxes.filter((b) => b.checked).map((b) => b.value), other.value.trim()].filter(Boolean).join(', ') };
  });
  return card(t('asksYou', nameOf(r.provider)), ...fields.map((x) => x.f), buttons(
    [t('cancel'), () => call('answer', { requestId: r.id, allow: false })],
    [t('sendAnswer'), () => {
      if (!fields.every((x) => x.answer())) throw new Error(t('answerAll'));
      return call('answer', { requestId: r.id, allow: true, updatedInput: { ...r.input, answers: Object.fromEntries(fields.map((x) => [x.q.question, x.answer()])) } });
    }, true]));
}

/** A question the CLI shows on its terminal's screen. */
function screenCard(q) {
  const say = (a) => () => call('question', { questionId: q.id, ...a }).then(() => {
    question = undefined;
    drawCards();
  });
  if (q.kind === 'trust') return card(q.reason, el('pre', q.folder), buttons([t('no'), say({ no: true })], [t('trust'), say({ yes: true }), true]));
  const p = q.prompt || {};
  const c = card(p.title || q.reason);
  if (p.lines?.length) c.append(el('pre', p.lines.join('\n')));
  if (p.options?.length) c.append(buttons(...p.options.map((o, i) => [o.label, say({ choice: i })])));
  if (p.input) {
    const f = el('input');
    f.type = 'text';
    f.setAttribute('aria-label', p.title || q.reason);
    c.append(f, buttons([t('sendAnswer'), () => say({ text: f.value })(), true]));
  }
  c.append(buttons([t('cancel'), say({ cancel: true })]));
  return c;
}

// --- The page beside ---

/** The page of the tab beside, as text; nothing where there is none or Chrome keeps it closed. */
async function readPage(now) {
  if (!/^https?:/.test(now?.url || '')) return;
  try {
    const [r] = await chrome.scripting.executeScript({
      target: { tabId: now.id },
      func: () => ({ title: document.title, url: location.href, selection: String(getSelection() || '').slice(0, 20000), text: (document.body ? document.body.innerText : '').slice(0, 200000) }),
    });
    const page = r?.result;
    if (page?.text?.trim() || page?.selection?.trim()) return page;
  } catch {
    // A page Chrome closes to extensions (its store): the message goes without it.
  }
}

function grow() {
  const x = $('text');
  x.style.height = 'auto';
  x.style.height = x.scrollHeight + 2 + 'px';
}

document.documentElement.lang = chrome.i18n.getUILanguage();
$('new').setAttribute('aria-label', t('newChat'));
$('new').title = t('newChat');
$('model').setAttribute('aria-label', t('model'));
$('text').placeholder = t('write');
$('text').setAttribute('aria-label', t('write'));
$('send').textContent = t('send');
$('history').setAttribute('aria-label', t('pastChats'));
$('history').title = t('pastChats');
$('history').onclick = () => {
  if (pane('past')) void listPast();
};
$('new').onclick = () => {
  pane();
  sending = [];
  void show({ provider: pick?.provider || 'claude', id: '', cwd: '' });
};
$('model').onchange = () => {
  const v = $('model').value;
  const cut = v.indexOf(' ');
  choose(v.slice(0, cut), v.slice(cut + 1));
  void chrome.storage.local.set({ model: pick });
};
$('attach').setAttribute('aria-label', t('attach'));
$('attach').title = t('attach');
$('attach').onclick = () => $('pickFile').click();
$('pickFile').onchange = () => {
  addFiles([...$('pickFile').files]);
  $('pickFile').value = ''; // the same file can be picked again
  $('text').focus();
};
document.addEventListener('paste', (e) => {
  const list = [...(e.clipboardData?.files || [])];
  // Text copied from a document comes with a picture of it: then the text is what is wanted.
  if (!list.length || document.body.classList.contains('opts') || e.clipboardData.getData('text/plain')) return;
  e.preventDefault();
  addFiles(list);
});
const hasFiles = (e) => !!e.dataTransfer?.types.includes('Files');
document.addEventListener('dragover', (e) => {
  if (!hasFiles(e)) return;
  e.preventDefault();
  document.body.classList.add('drop');
});
document.addEventListener('dragleave', (e) => {
  if (!e.relatedTarget) document.body.classList.remove('drop');
});
document.addEventListener('drop', (e) => {
  document.body.classList.remove('drop');
  if (!hasFiles(e)) return;
  e.preventDefault();
  pane();
  addFiles([...e.dataTransfer.files]);
});
$('text').oninput = grow;
$('text').onkeydown = (e) => {
  if (e.key !== 'Enter' || e.shiftKey || e.isComposing) return;
  e.preventDefault();
  void send();
};
$('form').onsubmit = (e) => {
  e.preventDefault();
  void send();
};
chrome.runtime.onMessage.addListener((m, sender) => {
  if (sender.id !== chrome.runtime.id || m.type !== 'prompts' || !Array.isArray(m.prompts)) return;
  sites = m.prompts;
  drawCards();
});
void chrome.runtime.sendMessage({ type: 'prompts' }).then((r) => {
  sites = r?.prompts || [];
  drawCards();
});
drawState();
void connect();
