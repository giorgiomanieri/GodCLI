// GodCLI in the user's own Chrome: the agents of GodCLI's sessions work in tabs of this browser.
//
// The extension connects by itself to the GodCLI of this computer (config.json, written by
// GodCLI beside these files: its port and a secret both sides prove they know), and relays the
// DevTools commands of internal/browser to the tabs it opened, or that the person gave it.
// No other tab can be reached, and each site needs the person's consent (approve.html).

// The manifest's version, written here too: Chrome may read a new manifest and still run the
// worker it had stored, which only the worker's own number gives away.
const VERSION = '1.4.0';
importScripts('proof.js', 'overlay.js');

const PROMPT_MS = 50_000;
const RETRY_MINUTES = 0.5;
// How long after the agent's last action the page still shows it at work, and the lease of what it shows.
const AT_WORK_MS = 30_000;
const LEASE_MS = 5000;

// What internal/browser uses, and nothing else.
const PAGE_METHODS = new Set([
  'Page.enable', 'Page.navigate', 'Page.captureScreenshot', 'Page.getLayoutMetrics', 'Page.handleJavaScriptDialog',
  'Runtime.evaluate', 'Runtime.releaseObject', 'DOM.setFileInputFiles',
  'Input.dispatchMouseEvent', 'Input.dispatchKeyEvent', 'Input.insertText',
]);
// These say nothing of the page and do nothing to it.
const FREE_METHODS = new Set(['Page.enable', 'Page.handleJavaScriptDialog', 'Runtime.releaseObject']);
const EVENTS = new Set(['Page.loadEventFired', 'Page.javascriptDialogOpening']);

let ws;
let ready = false;
let port = 0;
/** ch → { owner, windowId, once: Set<host>, denied: Set<host> } */
const channels = new Map();
/** tabId → { ch, shared, attached: Promise | undefined, used, at, world (see show) } ; ch '' is a tab given and not taken yet. */
const tabs = new Map();
/** ch + host → { id, host, owner, promise, answer } */
const prompts = new Map();

// --- The connection ---

let connecting = false;
async function connect() {
  if (connecting || (ws && ws.readyState <= WebSocket.OPEN)) return;
  connecting = true;
  try {
    const cfg = await config();
    port = cfg.port;
    open(cfg);
  } catch {
    /* not written yet: the alarm tries again */
  } finally {
    connecting = false;
  }
}

function open(cfg) {
  const sock = new WebSocket('ws://127.0.0.1:' + cfg.port + '/api/hooks/extension');
  ws = sock;
  const nonce = hex(crypto.getRandomValues(new Uint8Array(16)));
  let checked = false;
  sock.onopen = () => sock.send(JSON.stringify({ hello: 1, nonce, version: VERSION }));
  // One message after the other: a command may depend on the one before it.
  let chain = Promise.resolve();
  sock.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (checked) return receive(sock, m);
    chain = chain.then(async () => {
      if (m.proof !== (await proof(cfg.token, 'server', nonce))) return sock.close(); // not GodCLI
      if (await updateFiles(m.version)) return;
      checked = ready = true;
      sock.send(JSON.stringify({ proof: await proof(cfg.token, 'extension', m.nonce) }));
      badge();
    });
  };
  sock.onclose = () => {
    if (ws !== sock) return;
    ws = undefined;
    ready = false;
    for (const ch of [...channels.keys()]) endChannel(ch, false);
    badge();
  };
}

/** GodCLI updated these files: Chrome reads them again. Once per version, whatever happens. */
async function updateFiles(version) {
  if (!version || version === VERSION) return false;
  const { reloadedFor } = await chrome.storage.local.get('reloadedFor');
  if (reloadedFor === version) return false;
  await chrome.storage.local.set({ reloadedFor: version });
  chrome.runtime.reload();
  return true;
}

const send = (m) => ready && ws?.readyState === WebSocket.OPEN && ws.send(JSON.stringify(m));
const emit = (ch, method, params, sessionId) => send({ ch, msg: { method, params, sessionId } });

function receive(sock, m) {
  if (m.ping) return void sock.send('{"pong":true}');
  if (m.open) return void channels.set(m.ch, { owner: m.owner || '', windowId: undefined, once: new Set(), denied: new Set() });
  if (m.close) return endChannel(m.ch, false);
  const { id, method, params, sessionId } = m.msg;
  run(m.ch, method, params || {}, sessionId).then(
    (result) => send({ ch: m.ch, msg: { id, result: result || {} } }),
    (e) => send({ ch: m.ch, msg: { id, error: { code: -32000, message: String(e?.message || e) } } }),
  );
}

/** The channel (a session of GodCLI's) ends: its tabs stay open, no longer driven. */
function endChannel(ch, tell) {
  if (!channels.delete(ch)) return;
  for (const [id, t] of tabs) if (t.ch === ch) release(id);
  for (const p of prompts.values()) if (p.ch === ch) p.answer('no');
  if (tell) send({ ch, closed: true });
  badge();
}

function release(tabId) {
  const t = tabs.get(tabId);
  tabs.delete(tabId);
  if (!t?.attached) return;
  if (t.world) void overlay(tabId, t.world, { off: true }).catch(() => {});
  chrome.debugger.detach({ tabId }).catch(() => {});
}

// --- The commands ---

async function run(ch, method, params, sessionId) {
  const c = channels.get(ch);
  if (!c) throw new Error('this session has ended');
  if (sessionId) return page(c, ch, Number(sessionId), method, params);
  switch (method) {
    case 'Target.setDiscoverTargets':
      return {};
    case 'Target.getTargets': {
      // The tabs the person gave, not taken by another session.
      for (const t of tabs.values()) if (!t.ch) t.ch = ch;
      const mine = [...tabs].filter(([, t]) => t.ch === ch).map(([id]) => id);
      for (const id of mine) await consentToShared(c, id);
      return { targetInfos: await Promise.all(mine.map(info)) };
    }
    case 'Target.getTargetInfo':
      return { targetInfo: await info(own(ch, params.targetId)) };
    case 'Target.createTarget':
      return create(c, ch, params.url || 'about:blank');
    case 'Target.attachToTarget': {
      const id = own(ch, params.targetId);
      await attach(id);
      return { sessionId: String(id) };
    }
    case 'Target.activateTarget':
      await chrome.tabs.update(own(ch, params.targetId), { active: true });
      return {};
    case 'Target.closeTarget': {
      const id = own(ch, params.targetId);
      // A tab the person gave goes back to them; one the agent opened closes.
      if (tabs.get(id).shared) release(id);
      else await chrome.tabs.remove(id);
      return {};
    }
  }
  throw new Error(method + ' is not available in the extension');
}

function own(ch, targetId) {
  const id = Number(targetId);
  if (tabs.get(id)?.ch !== ch) throw new Error('that tab is not of this session');
  return id;
}

async function info(tabId, openerId) {
  const t = await chrome.tabs.get(tabId);
  return { targetId: String(tabId), type: 'page', url: t.url || t.pendingUrl || 'about:blank', title: t.title || '', ...(openerId ? { openerId: String(openerId) } : {}) };
}

/** The agents' tabs live in a window of their own, so they never take the person's place. */
async function create(c, ch, url) {
  await consent(c, ch, url);
  let tab;
  if (c.windowId !== undefined) tab = await chrome.tabs.create({ windowId: c.windowId, url, active: true }).catch(() => undefined);
  if (!tab) {
    const w = await chrome.windows.create({ url, focused: false, width: 1280, height: 900 });
    c.windowId = w.id;
    tab = w.tabs[0];
  }
  tabs.set(tab.id, { ch, shared: false });
  badge();
  return { targetId: String(tab.id) };
}

function attach(tabId) {
  const t = tabs.get(tabId);
  t.attached ??= chrome.debugger.attach({ tabId }, '1.3').then(
    // A tab behind another one would leave a click unanswered for seconds.
    () => chrome.debugger.sendCommand({ tabId }, 'Emulation.setFocusEmulationEnabled', { enabled: true }).catch(() => {}),
  ).catch((e) => {
    t.attached = undefined;
    throw e;
  });
  return t.attached;
}

async function page(c, ch, tabId, method, params) {
  own(ch, tabId);
  if (!PAGE_METHODS.has(method)) throw new Error(method + ' is not available in the extension');
  if (!tabs.get(tabId).attached) {
    await attach(tabId);
    if (method !== 'Page.enable') await chrome.debugger.sendCommand({ tabId }, 'Page.enable');
  }
  if (method === 'Page.navigate') await consent(c, ch, params.url);
  else if (!FREE_METHODS.has(method)) await consent(c, ch, (await chrome.tabs.get(tabId)).url || 'about:blank');
  // GodCLI's panel takes pictures all the time, with the cursor in them: only the agent's own count as work.
  const { clean, ...rest } = params;
  const picture = method === 'Page.captureScreenshot';
  if (!FREE_METHODS.has(method) && method !== 'Page.getLayoutMetrics' && (!picture || clean)) tabs.get(tabId).used = Date.now();
  await before(tabId, method, params);
  own(ch, tabId);
  if (method.startsWith('Input.')) tabs.get(tabId).acted = Date.now();
  try {
    return await chrome.debugger.sendCommand({ tabId }, method, rest);
  } finally {
    if (picture && clean) void show(tabId, { hide: false });
    // A script may have put the focus in a field.
    if (method === 'Runtime.evaluate') void show(tabId, { follow: true });
  }
}

// --- What the person sees of the agent (overlay.js) ---

/** Shows what a command is about to do; the cursor gets there before the click does. */
async function before(tabId, method, params) {
  let moved = false;
  if (method === 'Page.captureScreenshot' && params.clean) await show(tabId, { hide: true });
  else if (method === 'Input.dispatchMouseEvent' && params.type !== 'mouseReleased') {
    const at = { x: params.x, y: params.y };
    tabs.get(tabId).at = at;
    moved = await show(tabId, { ...at, press: params.type === 'mousePressed' });
  } else if (method === 'Input.insertText' || (method === 'Input.dispatchKeyEvent' && params.type !== 'keyUp')) moved = await show(tabId, { follow: true });
  if (moved) await sleep(MOVE_MS);
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const overlay = (tabId, contextId, a) => chrome.debugger.sendCommand({ tabId }, 'Runtime.evaluate', {
  contextId, returnByValue: true, awaitPromise: true, expression: '(' + agentOverlay + ')(' + JSON.stringify({ lease: LEASE_MS, move: MOVE_MS, ...a }) + ')',
});

/** Draws on the page. It never fails nor holds up the agent: a page that cannot be drawn on is used all the same. */
function show(tabId, a) {
  const t = tabs.get(tabId);
  if (!t?.attached) return false;
  const draw = async () => {
    const { frameTree } = await chrome.debugger.sendCommand({ tabId }, 'Page.getFrameTree');
    // The same world for the same name, a new one after the page changed.
    const w = await chrome.debugger.sendCommand({ tabId }, 'Page.createIsolatedWorld', { frameId: frameTree.frame.id, worldName: 'godcli' });
    t.world = w.executionContextId;
    return (await overlay(tabId, t.world, { at: t.at, ...a })).result?.value === true;
  };
  return Promise.race([draw().catch(() => false), sleep(800).then(() => false)]);
}

const atWork = (t) => t?.ch && t.attached && Date.now() - (t.used || 0) < AT_WORK_MS;

setInterval(() => {
  for (const [id, t] of tabs) if (atWork(t)) void show(id, {});
}, 2000);

// --- Consent, site by site ---

/** The site an address asks consent for; '' needs none; throws for what is never allowed. */
function siteOf(url) {
  if (url === 'about:blank' || url === '') return '';
  let u;
  try {
    u = new URL(url);
  } catch {
    throw new Error('that address cannot be opened');
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') throw new Error('only http and https pages can be used');
  // GodCLI's own window: an agent there could answer its own permission requests.
  if (Number(u.port) === port && ['127.0.0.1', 'localhost', 'localhost.', '[::1]'].includes(u.hostname)) throw new Error("GodCLI's own interface cannot be used by an agent");
  return u.hostname;
}

/** The host of what the person wrote: "example.com", "www.example.com" or a whole address; '' if none. */
function hostOf(text) {
  try {
    const t = String(text).trim();
    return new URL(/^https?:/i.test(t) ? t : 'https://' + t).hostname.replace(/^www\./, '').replace(/\.$/, '');
  } catch {
    return '';
  }
}

async function consentToShared(c, tabId) {
  // Giving a tab is a consent to its site, for the session that takes it.
  if (!tabs.get(tabId)?.shared) return;
  try {
    const site = siteOf((await chrome.tabs.get(tabId)).url || '');
    if (site) c.once.add(site);
  } catch {
    /* the command that follows says why */
  }
}

async function consent(c, ch, url) {
  const site = siteOf(url);
  if (!site || c.once.has(site)) return;
  const { sites = [], all = false, askFor = [] } = await chrome.storage.local.get(['sites', 'all', 'askFor']);
  // The sites the person wants to be asked for win over everything else.
  const strict = covers(askFor, site);
  if (!strict && (all || sites.includes(site))) return;
  if (c.denied.has(site)) throw new Error('the user did not allow ' + site + ' in their Chrome: do not try again, ask them');
  const answer = await ask(ch, c.owner, site, strict);
  if (answer === 'once' || answer === 'always') return;
  if (answer === 'no') c.denied.add(site);
  throw new Error(answer === 'no' ? 'the user did not allow ' + site + ' in their Chrome: do not try again, ask them' : 'the user has not answered yet whether you may use ' + site + ' in their Chrome');
}

/** Whether a list holds a site, or a domain it is under (example.com covers mail.example.com). */
const covers = (list, site) => list.some((s) => site === s || site.endsWith('.' + s));

function ask(ch, owner, site, strict) {
  const key = ch + ' ' + site;
  const open = prompts.get(key);
  if (open) return open.promise;
  const p = { id: crypto.randomUUID(), ch, site, owner, strict, windowId: undefined };
  p.promise = new Promise((resolve) => {
    p.answer = async (value) => {
      if (value === 'always' && strict) value = 'once';
      if (!prompts.delete(key)) return;
      tellPrompts();
      clearTimeout(p.timer);
      const c = channels.get(ch);
      if (value === 'once' || value === 'always') c?.once.add(site);
      if (value === 'always') {
        const { sites = [] } = await chrome.storage.local.get('sites');
        if (!sites.includes(site)) await chrome.storage.local.set({ sites: [...sites, site].sort() });
      }
      if (p.windowId !== undefined) chrome.windows.remove(p.windowId).catch(() => {});
      resolve(value);
    };
  });
  p.timer = setTimeout(() => p.answer('late'), PROMPT_MS);
  prompts.set(key, p);
  tellPrompts();
  chrome.windows.create({ url: 'approve.html?id=' + p.id, type: 'popup', width: 440, height: 300, focused: true }).then(
    (w) => {
      p.windowId = w.id;
      if (!prompts.has(key)) chrome.windows.remove(w.id).catch(() => {});
    },
    () => p.answer('late'),
  );
  return p.promise;
}

/** The open requests, for the side panel to show too. */
const openPrompts = () => [...prompts.values()].map((p) => ({ id: p.id, site: p.site, owner: p.owner, strict: p.strict }));
const tellPrompts = () => void chrome.runtime.sendMessage({ type: 'prompts', prompts: openPrompts() }).catch(() => {});

// --- The page the person asks about, from the side panel ---

const READ = `(() => ({ title: document.title, url: location.href, selection: String(getSelection() || '').slice(0, 20000),
  text: (document.body ? document.body.innerText : '').slice(0, 200000) }))()`;

/** The text of a tab, read once because the person pressed for it: the agent gets no hold on the tab. */
async function readPage(tabId) {
  if (!siteOf((await chrome.tabs.get(tabId)).url || '')) throw new Error('empty');
  const held = tabs.get(tabId)?.attached;
  if (held) await held;
  else await chrome.debugger.attach({ tabId }, '1.3');
  try {
    const r = await chrome.debugger.sendCommand({ tabId }, 'Runtime.evaluate', { expression: READ, returnByValue: true });
    return { page: r.result.value };
  } finally {
    // An agent may have taken the tab meanwhile.
    if (!held && !tabs.get(tabId)?.attached) await chrome.debugger.detach({ tabId }).catch(() => {});
  }
}

// --- What happens in the browser ---

chrome.debugger.onEvent.addListener((source, method, params) => {
  const t = tabs.get(source.tabId);
  if (t?.ch && !source.sessionId && EVENTS.has(method)) emit(t.ch, method, params, String(source.tabId));
  if (method === 'Page.loadEventFired' && !source.sessionId && atWork(t)) void show(source.tabId, {});
});

chrome.debugger.onDetach.addListener((source, reason) => {
  const t = tabs.get(source.tabId);
  if (!t) return;
  t.attached = undefined;
  // "Cancel" on Chrome's bar: the person stops everything.
  if (reason === 'canceled_by_user') stopAll();
});

// A page of ours opened another tab (a link, window.open).
chrome.webNavigation.onCreatedNavigationTarget.addListener(({ sourceTabId, tabId }) => {
  const opener = tabs.get(sourceTabId);
  if (!opener?.ch || tabs.has(tabId)) return;
  // In a tab the person gave, only what follows an agent's click: the rest is the person's own.
  if (opener.shared && !(Date.now() - opener.acted < 3000)) return;
  tabs.set(tabId, { ch: opener.ch, shared: false });
  badge();
  info(tabId, sourceTabId).then((targetInfo) => emit(opener.ch, 'Target.targetCreated', { targetInfo }), () => {});
});

chrome.tabs.onUpdated.addListener((tabId, change) => {
  const t = tabs.get(tabId);
  if (t?.ch && (change.url || change.title)) info(tabId).then((targetInfo) => emit(t.ch, 'Target.targetInfoChanged', { targetInfo }), () => {});
});

chrome.tabs.onRemoved.addListener((tabId) => {
  const t = tabs.get(tabId);
  if (!t) return;
  tabs.delete(tabId);
  if (t.ch) emit(t.ch, 'Target.targetDestroyed', { targetId: String(tabId) });
  badge();
});

chrome.windows.onRemoved.addListener((windowId) => {
  for (const p of [...prompts.values()]) if (p.windowId === windowId) p.answer('no');
});

function stopAll() {
  for (const ch of [...channels.keys()]) endChannel(ch, true);
  for (const id of [...tabs.keys()]) release(id);
  badge();
}

function badge() {
  const n = [...tabs.values()].filter((t) => t.ch).length;
  chrome.action.setBadgeBackgroundColor({ color: ready ? '#6d5cf6' : '#8a8a94' });
  chrome.action.setBadgeText({ text: ready ? (n ? String(n) : '') : '…' });
}

// --- The panel's settings and the consent window ---

async function answerPage(m) {
  switch (m.type) {
    case 'state': {
      const { sites = [], all = false, askFor = [] } = await chrome.storage.local.get(['sites', 'all', 'askFor']);
      return { version: VERSION, connected: ready, sessions: channels.size, sites, all, askFor, given: tabs.has(m.tabId), shared: !!tabs.get(m.tabId)?.shared };
    }
    case 'give': {
      const tab = await chrome.tabs.get(m.tabId);
      if (!siteOf(tab.url || '')) throw new Error('empty');
      if (tabs.has(tab.id)) return {};
      // To the session at work when there is one, else to the next that starts.
      const ch = [...channels.keys()].pop() || '';
      tabs.set(tab.id, { ch, shared: true });
      if (ch) {
        await consentToShared(channels.get(ch), tab.id);
        emit(ch, 'Target.targetCreated', { targetInfo: await info(tab.id) });
      }
      return badge();
    }
    case 'take': {
      const t = tabs.get(m.tabId);
      release(m.tabId);
      if (t?.ch) emit(t.ch, 'Target.targetDestroyed', { targetId: String(m.tabId) });
      return badge();
    }
    case 'forget': {
      const { sites = [] } = await chrome.storage.local.get('sites');
      return chrome.storage.local.set({ sites: sites.filter((s) => s !== m.site) });
    }
    case 'all':
      return chrome.storage.local.set({ all: m.on === true });
    case 'askFor': {
      const site = hostOf(m.site);
      if (!site) throw new Error('not a site');
      const { sites = [], askFor = [] } = await chrome.storage.local.get(['sites', 'askFor']);
      // Sessions at work ask again too.
      for (const c of channels.values()) for (const s of [...c.once]) if (covers([site], s)) c.once.delete(s);
      return chrome.storage.local.set({ askFor: [...new Set([...askFor, site])].sort(), sites: sites.filter((s) => !covers([site], s)) });
    }
    case 'dontAskFor': {
      const { askFor = [] } = await chrome.storage.local.get('askFor');
      return chrome.storage.local.set({ askFor: askFor.filter((s) => s !== m.site) });
    }
    case 'stop':
      return stopAll();
    case 'connect':
      return connect();
    case 'prompt': {
      const p = [...prompts.values()].find((x) => x.id === m.id);
      return p && { site: p.site, owner: p.owner, strict: p.strict };
    }
    case 'prompts':
      return { prompts: openPrompts() };
    case 'readPage':
      return readPage(m.tabId);
    case 'answer':
      return [...prompts.values()].find((x) => x.id === m.id)?.answer(m.value);
  }
}

chrome.runtime.onMessage.addListener((m, sender, reply) => {
  // Only the extension's own pages.
  if (sender.id !== chrome.runtime.id || !sender.url?.startsWith(chrome.runtime.getURL(''))) return;
  answerPage(m).then((r) => reply({ ok: true, ...r }), (e) => reply({ ok: false, error: String(e?.message || e) }));
  return true;
});

chrome.alarms.create('connect', { periodInMinutes: RETRY_MINUTES });
chrome.alarms.onAlarm.addListener(() => void connect());
chrome.runtime.onStartup.addListener(() => void connect());
chrome.runtime.onInstalled.addListener(() => void connect());
// The extension's button opens the chat beside the page, and closes it.
void chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(() => {});
void connect();
badge();
