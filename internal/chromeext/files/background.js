// GodCLI in the user's own Chrome: the agents of GodCLI's sessions work in tabs of this browser.
//
// The extension connects by itself to the GodCLI of this computer (config.json, written by
// GodCLI beside these files: its port and a secret both sides prove they know), and relays the
// DevTools commands of internal/browser to the tabs it opened and to the person's: those of the window a chat is in,
// those given by hand and, while "share the tabs" is on (it is from the start), every open one the agent picks, but
// those the person took back. Each site needs the person's consent (approve.html) when "allow all sites" is off.

// The manifest's version, written here too: Chrome may read a new manifest and still run the
// worker it had stored, which only the worker's own number gives away.
const VERSION = '1.12.0';
importScripts('proof.js', 'overlay.js');

const PROMPT_MS = 50_000;
const RETRY_MINUTES = 0.5;
// The lease of what a page shows of the agent (overlay.js): the worker renews it.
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
/** ch → { owner, once: Set<host>, denied: Set<host> } */
const channels = new Map();
/** tabId → { ch, shared, home, attached: Promise | undefined, at, world (see show) } ; shared: the person's, never
 * closed; home: of the window a chat is in; auto: picked by the agent among the shared ones; ch '' is a tab given and
 * not taken yet. */
const tabs = new Map();
/** owner → the tab the person chats with that session beside: the agent works in that one. */
const homes = new Map();
/** owner → the tab its chat is using now: vignetted until the answer ends. */
const busy = new Map();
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
      void windows();
      badge();
    });
  };
  sock.onclose = () => {
    if (ws !== sock) return;
    ws = undefined;
    ready = false;
    for (const owner of [...busy.keys()]) idle(owner);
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
/** Tells GodCLI the windows open: the chats of the panels of any other one are over. */
const windows = async () => send({ windows: (await chrome.windows.getAll()).map((w) => w.id) });
const emit = (ch, method, params, sessionId) => send({ ch, msg: { method, params, sessionId } });

function receive(sock, m) {
  if (m.ping) return void sock.send('{"pong":true}');
  if (m.open) return void channels.set(m.ch, { owner: m.owner || '', once: new Set(), denied: new Set() });
  if (m.close) return endChannel(m.ch, false);
  if (m.done) return void done(m.done);
  const { id, method, params, sessionId } = m.msg;
  run(m.ch, method, params || {}, sessionId).then(
    (result) => send({ ch: m.ch, msg: { id, result: result || {} } }),
    (e) => send({ ch: m.ch, msg: { id, error: { code: -32000, message: String(e?.message || e) } } }),
  );
}

/** The channel (a session of GodCLI's) ends: what it opened closes; after the person's "Stop" it stays for them to see. */
function endChannel(ch, tell) {
  const c = channels.get(ch);
  if (!channels.delete(ch)) return;
  if (!tell) void closeOpened(ch, c.owner);
  for (const [id, t] of tabs) if (t.ch === ch) release(id);
  for (const p of prompts.values()) if (p.ch === ch) p.answer('no');
  if (tell) send({ ch, closed: true });
  badge();
}

/** A session's answer ended: the glows go, the tabs it opened close, the person's stay. */
function done(owner) {
  idle(owner);
  queueMicrotask(mark);
  for (const [ch, c] of channels) {
    if (c.owner !== owner) continue;
    for (const [id, t] of tabs) {
      if (t.ch !== ch) continue;
      t.rest = true;
      if (t.attached && t.world) void overlay(id, t.world, { off: true }).catch(() => {});
    }
    void closeOpened(ch, owner);
  }
}

/** The chat of owner is not using its tab any more. */
function idle(owner) {
  const id = busy.get(owner);
  busy.delete(owner);
  if (id !== undefined && ![...busy.values()].includes(id)) void glow(id, true);
}

async function closeOpened(ch, owner) {
  const ids = [...tabs].filter(([, t]) => t.ch === ch && !t.shared).map(([id]) => id);
  if (!ids.length) return;
  // Back to the person's tab when one of these is in front.
  const front = (await Promise.all(ids.map((id) => chrome.tabs.get(id).catch(() => undefined)))).some((t) => t?.active);
  const home = homes.get(owner);
  if (front && home !== undefined) await chrome.tabs.update(home, { active: true }).catch(() => {});
  await chrome.tabs.remove(ids).catch(() => {});
}

function release(tabId) {
  const t = tabs.get(tabId);
  tabs.delete(tabId);
  mark();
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
      // The tabs the person gave, not taken by another session, and those of the chat's window.
      await takeHome(ch, c);
      for (const t of tabs.values()) if (!t.ch) t.ch = ch;
      // The one the chat is beside last: GodCLI's session shows it.
      const beside = homes.get(c.owner);
      const mine = [...tabs].filter(([, t]) => t.ch === ch).map(([id]) => id).sort((a, b) => (a === beside) - (b === beside));
      for (const id of mine) await consentToShared(c, id);
      return { targetInfos: [...(await offered(ch, c)), ...(await Promise.all(mine.map((id) => info(id))))] };
    }
    case 'Target.getTargetInfo':
      return { targetInfo: await info(own(ch, params.targetId)) };
    case 'Target.createTarget':
      return create(c, ch, params.url || 'about:blank');
    case 'Target.attachToTarget': {
      await pick(ch, c, params.targetId);
      const id = own(ch, params.targetId);
      await attach(id);
      return { sessionId: String(id) };
    }
    case 'Target.activateTarget':
      await pick(ch, c, params.targetId);
      await chrome.tabs.update(own(ch, params.targetId), { active: true });
      return {};
    case 'Target.closeTarget': {
      await pick(ch, c, params.targetId);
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

/** What the person chose, or what holds from the start: the tabs are shared and every site is allowed. */
async function choices() {
  const { sites = [], all = true, share = true, askFor = [] } = await chrome.storage.local.get(['sites', 'all', 'share', 'askFor']);
  return { sites, all, share, askFor };
}
/** The tabs the person took back: not shared until they give them again or Chrome closes. */
const takenBack = async () => (await chrome.storage.session.get('kept')).kept || [];
const keep = async (tabId, on) => {
  const kept = (await takenBack()).filter((id) => id !== tabId);
  await chrome.storage.session.set({ kept: on ? [...kept, tabId] : kept });
};

/** Whether a session may pick a tab: a web page, not GodCLI's own, that no other one is working in. */
function free(ch, tab, kept) {
  try {
    if (!siteOf(tab.url || '') || kept.includes(tab.id)) return false;
  } catch {
    return false;
  }
  const t = tabs.get(tab.id);
  return !t || (t.ch !== ch && !!t.auto && !!t.rest);
}

/** The person's open tabs a session may pick; it starts in none of them by itself. A panel's chat has its own window's. */
async function offered(ch, c) {
  if (homes.has(c.owner) || !(await choices()).share) return [];
  const kept = await takenBack();
  const open = (await chrome.tabs.query({ windowType: 'normal' })).filter((tab) => free(ch, tab, kept));
  return Promise.all(open.map(async (tab) => ({ ...(await info(tab.id)), offered: true })));
}

/** The agent picked one of the shared tabs: it is this session's until another one needs it. */
async function pick(ch, c, targetId) {
  const id = Number(targetId);
  if (tabs.get(id)?.ch === ch || homes.has(c.owner) || !(await choices()).share) return;
  const tab = await chrome.tabs.get(id).catch(() => undefined);
  if (!tab || !free(ch, tab, await takenBack())) return;
  const was = tabs.get(id)?.ch;
  if (was) {
    release(id);
    emit(was, 'Target.targetDestroyed', { targetId: String(id) });
  }
  tabs.set(id, { ch, shared: true, auto: true });
  badge();
}

async function info(tabId, openerId) {
  const t = await chrome.tabs.get(tabId);
  return { targetId: String(tabId), type: 'page', url: t.url || t.pendingUrl || 'about:blank', title: t.title || '', ...(openerId ? { openerId: String(openerId) } : {}) };
}

/** The window of the session's own tab, else the one the person used last. */
async function windowFor(c) {
  const home = homes.get(c?.owner);
  const tab = home === undefined ? undefined : await chrome.tabs.get(home).catch(() => undefined);
  return tab ? tab.windowId : (await chrome.windows.getLastFocused({ windowTypes: ['normal'] })).id;
}

/**
 * Gives a session the tabs of the window its chat is in; those of a window before go back. A tab another
 * session holds is taken only when that one's answer ended. Returns those new to it, the one beside last.
 */
async function takeHome(ch, c) {
  const id = homes.get(c.owner);
  const home = id === undefined ? undefined : await chrome.tabs.get(id).catch(() => undefined);
  const all = home ? await chrome.tabs.query({ windowId: home.windowId }) : [];
  const usable = all.filter((t) => /^(https?:|about:blank)/.test(t.url || '')).map((t) => t.id).sort((a, b) => (a === id) - (b === id));
  const drop = (tabId) => {
    const was = tabs.get(tabId).ch;
    release(tabId);
    emit(was, 'Target.targetDestroyed', { targetId: String(tabId) });
  };
  for (const [other, t] of tabs) if (t.home && t.ch === ch && !usable.includes(other)) drop(other);
  const added = [];
  for (const tabId of usable) {
    const t = tabs.get(tabId);
    if (t) {
      if (t.ch === ch || !(t.home || t.auto) || !t.rest) continue;
      drop(tabId);
    }
    tabs.set(tabId, { ch, shared: true, home: true });
    added.push(tabId);
  }
  return added;
}

/** The agents open tabs in the person's window, never a window of their own. */
async function create(c, ch, url) {
  await consent(c, ch, url);
  const tab = await chrome.tabs.create({ windowId: await windowFor(c), url, active: true });
  tabs.set(tab.id, { ch, shared: false });
  badge();
  return { targetId: String(tab.id) };
}

function attach(tabId) {
  const t = tabs.get(tabId);
  t.attached ??= chrome.debugger.attach({ tabId }, '1.3').then(
    // A tab behind another one would leave a click unanswered for seconds.
    () => chrome.debugger.sendCommand({ tabId }, 'Emulation.setFocusEmulationEnabled', { enabled: true }).catch(() => {}),
  ).then(
    // The person sees at once which window the agent has taken. From here the glow is drawn this way:
    // the chat's own goes, or the agent's pictures would have it.
    () => {
      mark();
      void glow(tabId, true).then(() => show(tabId, {}));
    },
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
  tabs.get(tabId).rest = false;
  const { clean, ...rest } = params;
  const picture = method === 'Page.captureScreenshot';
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

/** The glow on a tab a chat is using that no session drives (one that does draws its own, with the cursor). */
function glow(tabId, off) {
  if (!off && tabs.get(tabId)?.attached) return Promise.resolve();
  return chrome.scripting.executeScript({ target: { tabId }, func: agentOverlay, args: [{ lease: LEASE_MS, move: MOVE_MS, bare: true, off }] }).catch(() => {});
}

// Until the answer ends, between one action and the next too: while the agent thinks, it is still at work.
const atWork = (t) => t?.ch && t.attached && !t.rest;

setInterval(() => {
  for (const [id, t] of tabs) if (atWork(t)) void show(id, {});
  for (const id of busy.values()) void glow(id);
  mark();
}, 2000);

// --- The mark on the tab itself ---

// Chrome lets nothing draw on a tab: a coloured group around it is what it allows.
const MARK = '● GodCLI';
let marking = Promise.resolve();

/** Groups the tabs an agent is at work in and frees the others. A tab the person had grouped is left there. */
function mark() {
  marking = marking.then(async () => {
    const working = new Set([...busy.values(), ...[...tabs].filter(([, t]) => atWork(t)).map(([id]) => id)]);
    const ours = new Set((await chrome.tabGroups.query({ title: MARK })).map((g) => g.id));
    for (const t of await chrome.tabs.query({})) {
      if (ours.has(t.groupId) && !working.has(t.id)) await chrome.tabs.ungroup(t.id);
      else if (t.groupId === -1 && !t.pinned && working.has(t.id)) {
        const groupId = await chrome.tabs.group({ tabIds: t.id, createProperties: { windowId: t.windowId } });
        await chrome.tabGroups.update(groupId, { title: MARK, color: 'purple' });
      }
    }
  }).catch(() => {}); // a tab being dragged or closed: the next round
}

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
  // The tabs of the chat's window, and the shared ones, were not given one by one: their sites are asked for as any other.
  if (!tabs.get(tabId)?.shared || tabs.get(tabId).home || tabs.get(tabId).auto) return;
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
  const { sites, all, askFor } = await choices();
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
  const p = { id: crypto.randomUUID(), ch, site, owner, strict, tabId: undefined };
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
      if (p.tabId !== undefined) {
        // Back to the tab the person was on, not to the one beside the request.
        if (p.back !== undefined) await chrome.tabs.update(p.back, { active: true }).catch(() => {});
        chrome.tabs.remove(p.tabId).catch(() => {});
      }
      resolve(value);
    };
  });
  p.timer = setTimeout(() => p.answer('late'), PROMPT_MS);
  prompts.set(key, p);
  tellPrompts();
  showPrompt(p, key).catch(() => p.answer('late'));
  return p.promise;
}

/** The open chat shows the request; with none, a tab of the same window does. */
async function showPrompt(p, key) {
  if ((await chrome.runtime.getContexts({ contextTypes: ['SIDE_PANEL'] })).length) return;
  const windowId = await windowFor(channels.get(p.ch));
  p.back = (await chrome.tabs.query({ windowId, active: true }))[0]?.id;
  const tab = await chrome.tabs.create({ windowId, url: 'approve.html?id=' + p.id, active: true });
  p.tabId = tab.id;
  if (!prompts.has(key)) await chrome.tabs.remove(tab.id);
}

/** The open requests, for the side panel to show too. */
const openPrompts = () => [...prompts.values()].map((p) => ({ id: p.id, site: p.site, owner: p.owner, strict: p.strict }));
const tellPrompts = () => void chrome.runtime.sendMessage({ type: 'prompts', prompts: openPrompts() }).catch(() => {});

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

chrome.windows.onRemoved.addListener(async (windowId) => {
  const { chats = {} } = await chrome.storage.local.get('chats');
  delete chats[windowId];
  await chrome.storage.local.set({ chats });
  await windows();
});

chrome.tabs.onRemoved.addListener((tabId) => {
  for (const p of [...prompts.values()]) if (p.tabId === tabId) p.answer('no');
  const t = tabs.get(tabId);
  if (!t) return;
  tabs.delete(tabId);
  if (t.ch) emit(t.ch, 'Target.targetDestroyed', { targetId: String(tabId) });
  badge();
});

function stopAll() {
  for (const owner of [...busy.keys()]) idle(owner);
  for (const ch of [...channels.keys()]) endChannel(ch, true);
  for (const id of [...tabs.keys()]) release(id);
  badge();
}

function badge() {
  const n = [...tabs.values()].filter((t) => t.ch && (!t.home || t.attached)).length;
  chrome.action.setBadgeBackgroundColor({ color: ready ? '#6d5cf6' : '#8a8a94' });
  chrome.action.setBadgeText({ text: ready ? (n ? String(n) : '') : '…' });
}

// --- The panel's settings and the consent window ---

async function answerPage(m) {
  switch (m.type) {
    case 'state': {
      const { sites, all, share, askFor } = await choices();
      const t = tabs.get(m.tabId);
      const own = !!t && !t.home && !t.auto;
      // Shared with all the others, unless taken back.
      const open = share && !own && !(await takenBack()).includes(m.tabId);
      return { version: VERSION, connected: ready, sessions: channels.size, sites, all, share, askFor, given: own, shared: (own && !!t.shared) || open };
    }
    case 'home': {
      // A tab an agent opened is not the person's: the chat stays with the one before.
      if (tabs.get(m.tabId) && !tabs.get(m.tabId).shared) return {};
      homes.set(m.owner, m.tabId);
      if (busy.get(m.owner) !== m.tabId) idle(m.owner);
      busy.set(m.owner, m.tabId);
      void glow(m.tabId);
      for (const [ch, c] of channels) {
        if (c.owner !== m.owner) continue;
        for (const id of await takeHome(ch, c)) if (id !== m.tabId) emit(ch, 'Target.targetCreated', { targetInfo: await info(id) });
        // "home" as opener: GodCLI's session shows this tab.
        if (tabs.get(m.tabId)?.ch === ch) emit(ch, 'Target.targetCreated', { targetInfo: await info(m.tabId, 'home') });
      }
      return badge();
    }
    case 'idle':
      return idle(m.owner);
    case 'give': {
      const tab = await chrome.tabs.get(m.tabId);
      if (!siteOf(tab.url || '')) throw new Error('empty');
      await keep(tab.id, false);
      const held = tabs.get(tab.id);
      if (held?.home || held?.auto) {
        // Given by hand: its site is allowed, as for any given tab.
        held.home = held.auto = false;
        if (channels.has(held.ch)) await consentToShared(channels.get(held.ch), tab.id);
        return badge();
      }
      if (held) return {};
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
      await keep(m.tabId, true);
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
    case 'share': {
      await chrome.storage.local.set({ share: m.on === true });
      if (m.on === true) return badge();
      // Turned off: the agents leave the tabs they had picked.
      for (const [id, t] of tabs) {
        if (!t.auto) continue;
        release(id);
        emit(t.ch, 'Target.targetDestroyed', { targetId: String(id) });
      }
      return badge();
    }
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
