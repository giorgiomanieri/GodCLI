import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import {
  browserFrame,
  inspectBrowser,
  browserInput,
  browserNavigate,
  browserProfiles,
  browserSessions,
  browserStatus,
  startBrowserSession,
  stopBrowserSession,
  type BrowserElement,
  type BrowserFrame,
  type BrowserInput,
  type BrowserProfile,
  type BrowserSession,
  type BrowserStatus,
} from '@/browserApi';
import { quoteInto } from '@/chatTools';
import { ago, errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { activeTab } from '@/tabs';
import { Modal } from '@/ui';

const LIST_EVERY = 3000;
const FRAME_EVERY = 800;
const KEYS = ['Enter', 'Tab', 'Escape', 'Backspace', 'ArrowUp', 'ArrowDown'] as const;
/** The select's value for "new profile" (a profile name never has a colon). */
const NEW_PROFILE = ':new';

const ownerText = (s: BrowserSession) => (s.owner === 'user' ? t('browser.owner.user') : t('browser.owner', { owner: s.owner }));

function ErrorBanner(props: { text: string }) {
  return (
    <Show when={props.text}>
      <div class="banner error" role="alert">
        <Icon name="alert" size={18} />
        <span class="banner-text">{props.text}</span>
      </div>
    </Show>
  );
}

/** The form that starts a session from the panel (from this computer only). */
function NewSession(props: { onStarted: (s: BrowserSession) => void }) {
  const [profiles, setProfiles] = createSignal<BrowserProfile[]>([]);
  const [choice, setChoice] = createSignal('');
  const [name, setName] = createSignal('');
  const [url, setUrl] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  onMount(() => void browserProfiles().then(setProfiles, () => undefined));
  const start = async (e: Event) => {
    e.preventDefault();
    if (busy()) return;
    setBusy(true);
    setError('');
    try {
      const profile = choice() === NEW_PROFILE ? name().trim() : choice();
      props.onStarted(await startBrowserSession(profile, url().trim()));
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form class="browser-new" onSubmit={(e) => void start(e)}>
      <h3>{t('browser.new')}</h3>
      <ErrorBanner text={error()} />
      <label class="field">
        {t('browser.profile')}
        <select class="input" value={choice()} onChange={(e) => setChoice(e.currentTarget.value)}>
          <option value="">{t('browser.profileTemp')}</option>
          <For each={profiles()}>
            {(p) => (
              <option value={p.name} disabled={p.inUse}>
                {p.name}
              </option>
            )}
          </For>
          <option value={NEW_PROFILE}>{t('browser.profileNew')}</option>
        </select>
      </label>
      <Show when={choice() === NEW_PROFILE}>
        <label class="field">
          {t('browser.profileName')}
          <input class="input" value={name()} maxLength={48} pattern="[A-Za-z0-9][A-Za-z0-9_\-]*" required onInput={(e) => setName(e.currentTarget.value)} />
          <span class="field-hint">{t('browser.profileNameHint')}</span>
        </label>
      </Show>
      <label class="field">
        {t('browser.url')}
        <input class="input" type="url" placeholder="https://" value={url()} onInput={(e) => setUrl(e.currentTarget.value)} />
      </label>
      <div class="dialog-foot">
        <button type="submit" class="btn primary" disabled={busy()}>
          <Show when={busy()} fallback={<Icon name="plus" size={15} />}>
            <span class="spinner" aria-hidden="true" />
          </Show>
          {t('browser.start')}
        </button>
      </div>
    </form>
  );
}

/** A picked element as a message for the agent: where it is, how it looks, its HTML. */
export function elementText(el: BrowserElement): string {
  const lines = [t('browser.pickFrom', { url: el.url }), t('browser.pickSelector') + ' `' + el.selector + '`'];
  if (el.text) lines.push(t('browser.pickText') + ' "' + el.text + '"');
  lines.push(t('browser.pickBox', { w: el.width, h: el.height, x: el.x, y: el.y }));
  const styles = Object.entries(el.styles);
  if (styles.length) lines.push('', t('browser.pickStyles'), '```css', ...styles.map(([k, v]) => k + ': ' + v + ';'), '```');
  lines.push('', 'HTML:', '```html', el.html, '```');
  return lines.join('\n');
}

/** What the design mode picked: the element, and where it can go. */
function Picked(props: { el: BrowserElement; onDone: () => void; onClose: () => void }) {
  const [copied, setCopied] = createSignal(false);
  const tab = () => activeTab();
  const toChat = () => {
    const tb = tab();
    if (!tb) return;
    quoteInto('composer-' + tb.key, elementText(props.el));
    props.onDone();
    props.onClose();
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(elementText(props.el));
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };
  return (
    <div class="browser-picked" role="status">
      <div class="browser-picked-head">
        <span class="chip mono">&lt;{props.el.tag}&gt;</span>
        <code class="browser-picked-sel mono" title={props.el.selector}>
          {props.el.selector}
        </code>
        <span class="muted">
          {props.el.width}×{props.el.height}
        </span>
      </div>
      <Show when={props.el.text}>
        <p class="browser-picked-text muted">{props.el.text}</p>
      </Show>
      <div class="browser-picked-actions">
        <button type="button" class="btn sm primary" disabled={!tab()} title={tab() ? '' : t('browser.pickNoChat')} onClick={toChat}>
          <Icon name="chat" size={14} />
          {t('browser.pickToChat')}
        </button>
        <button type="button" class="btn sm" onClick={() => void copy()}>
          <Icon name={copied() ? 'check' : 'copy'} size={14} />
          {copied() ? t('browser.pickCopied') : t('browser.pickCopy')}
        </button>
        <button type="button" class="btn sm ghost" onClick={props.onDone}>
          {t('browser.pickClear')}
        </button>
      </div>
    </div>
  );
}

/** The shown session: its page, live, and what the user can do on it. */
function SessionView(props: { id: string; session: () => BrowserSession | undefined; local: boolean; onGone: () => void; onClose: () => void }) {
  const [picking, setPicking] = createSignal(false);
  const [picked, setPicked] = createSignal<BrowserElement>();
  const [frame, setFrame] = createSignal<BrowserFrame>();
  const [error, setError] = createSignal('');
  const [address, setAddress] = createSignal(props.session()?.url ?? '');
  const [text, setText] = createSignal('');
  let img: HTMLImageElement | undefined;
  let alive = true;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let editingAddress = false;

  const load = async () => {
    clearTimeout(timer);
    if (!alive) return;
    if (document.visibilityState === 'visible') {
      try {
        const f = await browserFrame(props.id);
        if (!alive) return;
        if (f.image) setFrame(f);
        if (!editingAddress && f.url) setAddress(f.url);
        setError('');
      } catch (e) {
        if (!alive) return;
        setError(errorText(e));
        props.onGone();
        return;
      }
    }
    timer = setTimeout(() => void load(), FRAME_EVERY);
  };
  onMount(() => void load());
  onCleanup(() => {
    alive = false;
    clearTimeout(timer);
  });

  const send = async (input: BrowserInput) => {
    try {
      await browserInput(props.id, input);
      void load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const point = (e: MouseEvent) => {
    const f = frame();
    if (!img || !f || !f.width) return undefined;
    const r = img.getBoundingClientRect();
    return { x: Math.round(((e.clientX - r.left) / r.width) * f.width), y: Math.round(((e.clientY - r.top) / r.height) * f.height) };
  };
  const onClick = (e: MouseEvent) => {
    const p = props.local ? point(e) : undefined;
    if (!p) return;
    if (!picking()) {
      setPicked(undefined);
      void send({ type: 'click', ...p });
      return;
    }
    inspectBrowser(props.id, p.x, p.y).then(
      (el) => {
        setPicked(el);
        setPicking(false);
        setError('');
      },
      (err) => setError(errorText(err)),
    );
  };
  /** The picked element's box over the preview, in percent of the page. */
  const box = () => {
    const el = picked();
    const f = frame();
    if (!el || !f?.width || !f.height) return undefined;
    const pc = (v: number, of: number) => (v / of) * 100 + '%';
    return { left: pc(el.x, f.width), top: pc(el.y, f.height), width: pc(el.width, f.width), height: pc(el.height, f.height) };
  };
  const onWheel = (e: WheelEvent) => {
    const p = point(e);
    if (!p) return;
    e.preventDefault();
    void send({ type: 'scroll', ...p, dy: Math.max(-2000, Math.min(2000, e.deltaY)) });
  };
  const bindImage = (el: HTMLImageElement) => {
    img = el;
    if (props.local) el.addEventListener('wheel', onWheel, { passive: false });
  };
  const go = async (e: Event) => {
    e.preventDefault();
    editingAddress = false;
    try {
      await browserNavigate(props.id, address().trim());
      void load();
    } catch (err) {
      setError(errorText(err));
    }
  };
  const type = (e: Event) => {
    e.preventDefault();
    if (!text()) return;
    void send({ type: 'text', text: text() }).then(() => setText(''));
  };

  return (
    <div class="browser-view">
      <Show
        when={props.local}
        fallback={
          <p class="browser-address mono" title={address()}>
            {address()}
          </p>
        }
      >
        <form class="browser-bar" onSubmit={(e) => void go(e)}>
          <input
            class="input mono"
            aria-label={t('browser.url')}
            value={address()}
            onFocus={() => (editingAddress = true)}
            onBlur={() => (editingAddress = false)}
            onInput={(e) => setAddress(e.currentTarget.value)}
          />
          <button type="submit" class="btn sm">
            {t('browser.go')}
          </button>
        </form>
      </Show>
      <ErrorBanner text={error()} />
      <Show when={props.session()?.dialog}>
        {(d) => (
          <div class="banner attention" role="status">
            <Icon name="info" size={16} />
            <span class="banner-text">{t('browser.dialog', { text: d() })}</span>
          </div>
        )}
      </Show>
      <Show when={props.local}>
        <div class="browser-pickbar">
          <button type="button" class="btn sm" classList={{ primary: picking() }} aria-pressed={picking()} onClick={() => setPicking(!picking())}>
            <Icon name="pick" size={14} />
            {t('browser.pick')}
          </button>
          <span class="field-hint">{picking() ? t('browser.pickOn') : t('browser.pickHint')}</span>
        </div>
      </Show>
      <div class="browser-screen" classList={{ busy: !!props.session()?.busy || !!frame()?.stale, readonly: !props.local, picking: picking() }}>
        <Show
          when={frame()}
          fallback={
            <p class="muted browser-wait">
              <span class="spinner" aria-hidden="true" /> {t('browser.loading')}
            </p>
          }
        >
          {(f) => (
            <span class="browser-shot">
            <img
              ref={bindImage}
              src={'data:image/jpeg;base64,' + f().image}
              alt={t('browser.preview')}
              title={props.local ? t('browser.preview') : f().title}
              draggable={false}
              onClick={onClick}
            />
            <Show when={box()}>{(b) => <span class="browser-pickbox" style={b()} aria-hidden="true" />}</Show>
            </span>
          )}
        </Show>
        <Show when={props.session()?.busy}>
          <span class="browser-busy chip">
            <span class="spinner" aria-hidden="true" /> {t('browser.busy')}
          </span>
        </Show>
      </div>
      <Show when={picked()}>{(el) => <Picked el={el()} onDone={() => setPicked(undefined)} onClose={props.onClose} />}</Show>
      <Show when={props.local}>
        <form class="browser-type" onSubmit={type}>
          <input
            class="input"
            aria-label={t('browser.typeLabel')}
            placeholder={t('browser.typeLabel')}
            value={text()}
            maxLength={10000}
            onInput={(e) => setText(e.currentTarget.value)}
          />
          <button type="submit" class="btn sm" disabled={!text()}>
            <Icon name="send" size={14} />
            {t('browser.send')}
          </button>
        </form>
        <p class="field-hint">{t('browser.typeHint')}</p>
        <div class="browser-keys" role="group" aria-label={t('browser.keys')}>
          <For each={KEYS}>
            {(k) => (
              <button type="button" class="btn sm ghost" onClick={() => void send({ type: 'key', key: k })}>
                {k}
              </button>
            )}
          </For>
        </div>
      </Show>
    </div>
  );
}

/** The Browser panel: the running sessions, the chosen one live, a stop button for each. */
export function BrowserPanel(props: { onClose: () => void }) {
  const [status, setStatus] = createSignal<BrowserStatus>();
  const [sessions, setSessions] = createSignal<BrowserSession[]>([]);
  const [selected, setSelected] = createSignal('');
  const [error, setError] = createSignal('');
  const [creating, setCreating] = createSignal(false);
  const [stopping, setStopping] = createSignal('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  let alive = true;

  const refresh = async () => {
    clearTimeout(timer);
    try {
      const list = await browserSessions();
      if (!alive) return;
      setSessions(list);
      if (!list.some((s) => s.id === selected())) setSelected(list[0]?.id ?? '');
      setError('');
    } catch (e) {
      if (alive) setError(errorText(e));
    }
    if (alive) timer = setTimeout(() => void refresh(), LIST_EVERY);
  };
  onMount(() => {
    void browserStatus().then(setStatus, (e) => setError(errorText(e)));
    void refresh();
  });
  onCleanup(() => {
    alive = false;
    clearTimeout(timer);
  });
  const local = () => status()?.local ?? false;
  const current = () => sessions().find((s) => s.id === selected());
  const stop = async (id: string) => {
    setStopping(id);
    try {
      await stopBrowserSession(id);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setStopping('');
      void refresh();
    }
  };

  return (
    <Modal label={t('browser.title')} class="dialog browser-panel" onClose={props.onClose}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="globe" size={18} />
        </span>
        <div class="grow">
          <h2>{t('browser.title')}</h2>
          <p class="muted">{t('browser.sessions', { count: sessions().length })}</p>
        </div>
        <Show when={local() && !creating() && sessions().length < (status()?.maxSessions ?? 4)}>
          <button type="button" class="btn sm" onClick={() => setCreating(true)}>
            <Icon name="plus" size={14} />
            {t('browser.new')}
          </button>
        </Show>
        <button type="button" class="icon-btn" onClick={props.onClose} aria-label={t('common.closeEsc')}>
          <Icon name="close" />
        </button>
      </header>
      <ErrorBanner text={error()} />
      <Show when={status() && !status()!.local}>
        <p class="field-hint">{t('browser.phoneHint')}</p>
      </Show>
      <Show when={creating()}>
        <NewSession
          onStarted={(s) => {
            setCreating(false);
            setSelected(s.id);
            void refresh();
          }}
        />
      </Show>
      <Show
        when={sessions().length}
        fallback={
          <Show when={!creating()}>
            <p class="dialog-text">{t('browser.none')}</p>
          </Show>
        }
      >
        <div class="browser-body">
          <ul class="browser-list">
            <For each={sessions()}>
              {(s) => (
                <li classList={{ on: s.id === selected() }}>
                  <button type="button" class="browser-item" aria-pressed={s.id === selected()} onClick={() => setSelected(s.id)}>
                    <span class="browser-item-title">{s.title || s.url || 'about:blank'}</span>
                    <span class="browser-item-url mono">{s.url}</span>
                    <span class="browser-item-meta muted">
                      <span class="chip">{s.chrome ? t('browser.chrome.yours') : s.profile || t('browser.temp')}</span> {ownerText(s)} · {t('browser.tabs', { count: s.tabs })} · {ago(s.lastUsedAt)}
                      <Show when={s.visible}> · {t('browser.visible')}</Show>
                    </span>
                  </button>
                  <button type="button" class="btn sm danger" disabled={stopping() === s.id} onClick={() => void stop(s.id)}>
                    <Show when={stopping() === s.id} fallback={<Icon name="stop" size={14} />}>
                      <span class="spinner" aria-hidden="true" />
                    </Show>
                    {t('browser.stop')}
                  </button>
                </li>
              )}
            </For>
          </ul>
          <Show when={selected()} keyed>
            {(id) => <SessionView id={id} session={current} local={local()} onGone={() => void refresh()} onClose={props.onClose} />}
          </Show>
        </div>
      </Show>
    </Modal>
  );
}
