import { createMemo, createSignal, For, Match, onCleanup, onMount, Show, Switch, type JSX } from 'solid-js';

import { AgentsPanel } from '@/AgentsPanel';
import { BrowserSettings } from '@/BrowserSettings';
import { api, ApiError } from '@/api';
import { closeDialog, type SettingsTab } from '@/dialogs';
import { ApiKeysSettings, VoiceSettings, WebhookSettings } from '@/ExtrasSettings';
import { PluginsSettings } from '@/PluginsSettings';
import { errorText } from '@/format';
import { CloudSettings } from '@/CloudSettings';
import { ClaudeImport } from '@/ClaudeImport';
import { lang, LANGS, setLang, t, type Key } from '@/i18n';
import { Icon, Logo, type IconName } from '@/icons';
import { RemotePanel } from '@/RemotePanel';
import { UsagePanel } from '@/UsagePanel';
import { openExternal } from '@/remote';
import {
  appearance,
  CHAT_WIDTHS,
  desktopInfo,
  loadDesktop,
  loadSettings,
  MONO_FONTS,
  PALETTES,
  schemeOf,
  settings,
  settingsError,
  settingsLoaded,
  TEXT_MAX,
  TEXT_MIN,
  THEMES,
  UI_FONTS,
  updateSettings,
  type MonoFont,
  type Notifications,
  type UiFont,
} from '@/settings';
import { Modal } from '@/ui';
import { restartForUpdate } from '@/UpdateNotice';

const REPO_URL = 'https://github.com/giorgiomanieri/GodCLI';
const LICENSE_URL = REPO_URL + '/blob/main/LICENSE';

const TABS: { id: SettingsTab; icon: IconName; key: Key }[] = [
  { id: 'appearance', icon: 'palette', key: 'settings.tab.appearance' },
  { id: 'notifications', icon: 'bell', key: 'settings.tab.notifications' },
  { id: 'agents', icon: 'bot', key: 'settings.tab.agents' },
  { id: 'remote', icon: 'phone', key: 'settings.tab.remote' },
  { id: 'language', icon: 'globe', key: 'settings.tab.language' },
  { id: 'voice', icon: 'chat', key: 'settings.tab.voice' },
  { id: 'integrations', icon: 'link', key: 'settings.tab.integrations' },
  { id: 'plugins', icon: 'panel', key: 'settings.tab.plugins' },
  { id: 'desktop', icon: 'monitor', key: 'settings.tab.desktop' },
  { id: 'browser', icon: 'globe', key: 'browser.tab' },
  { id: 'cloud', icon: 'cloud', key: 'share.tab' },
  { id: 'import', icon: 'download', key: 'importer.tab' },
  { id: 'usage', icon: 'gauge', key: 'usage.tab' },
  { id: 'about', icon: 'info', key: 'settings.tab.about' },
];

const UI_FONT_LABEL: Record<UiFont, () => string> = {
  system: () => t('appearance.font.system'),
  inter: () => 'Inter',
  'plex-sans': () => 'IBM Plex Sans',
  'source-serif': () => 'Source Serif',
};
const MONO_FONT_LABEL: Record<MonoFont, string> = { cascadia: 'Cascadia Mono', jetbrains: 'JetBrains Mono', 'plex-mono': 'IBM Plex Mono', consolas: 'Consolas' };

let uid = 0;

/** A labelled on/off switch, with an optional line under it. */
function SwitchRow(props: { label: string; hint?: string; checked: boolean; disabled?: boolean; onChange: (v: boolean) => void }) {
  const id = 'set-sw-' + ++uid;
  return (
    <div class="set-row">
      <div class="grow">
        <div class="set-label" id={id}>
          {props.label}
        </div>
        <Show when={props.hint}>
          <p class="field-hint" id={id + '-hint'}>
            {props.hint}
          </p>
        </Show>
      </div>
      <button
        type="button"
        role="switch"
        class="switch"
        aria-checked={props.checked}
        aria-labelledby={id}
        aria-describedby={props.hint ? id + '-hint' : undefined}
        disabled={props.disabled}
        onClick={() => props.onChange(!props.checked)}
      >
        <span class="switch-knob" />
      </button>
    </div>
  );
}

/** A few choices side by side (native radios: arrows move between them). */
function Segmented<T extends string>(props: { legend: string; value: T; options: readonly T[]; label: (v: T) => string; onChange: (v: T) => void }) {
  const name = 'set-seg-' + ++uid;
  return (
    <fieldset class="set-field">
      <legend class="set-label">{props.legend}</legend>
      <div class="seg">
        <For each={props.options}>
          {(o) => (
            <label class="seg-opt" classList={{ on: props.value === o }}>
              <input type="radio" name={name} value={o} checked={props.value === o} onChange={() => props.onChange(o)} />
              <span>{props.label(o)}</span>
            </label>
          )}
        </For>
      </div>
    </fieldset>
  );
}

function Section(props: { title: string; children: JSX.Element }) {
  return (
    <section class="set-section">
      <h3>{props.title}</h3>
      {props.children}
    </section>
  );
}

function SaveError() {
  return (
    <Show when={settingsError()}>
      <div class="banner error" role="alert">
        <Icon name="alert" size={18} />
        <span class="banner-text">{t('settings.saveFailed', { error: settingsError() })}</span>
      </div>
    </Show>
  );
}

function AppearancePane() {
  const a = appearance;
  const scheme = () => schemeOf(a().theme);
  // The accent shown in the picker: the custom one, else the palette's (read after it is painted).
  const shownAccent = createMemo(() => {
    const cur = a();
    if (cur.accent) return cur.accent;
    void cur.palette;
    void scheme();
    const v = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
    return /^#[0-9a-f]{6}$/i.test(v) ? v : '#4352c7';
  });
  let accentTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(accentTimer));
  const pickAccent = (v: string) => {
    clearTimeout(accentTimer);
    accentTimer = setTimeout(() => updateSettings({ appearance: { accent: v.toLowerCase() } }), 60);
  };
  const paletteName = 'set-palette-' + ++uid;
  return (
    <div class="set-pane">
      <p class="field-hint">{t('appearance.syncHint')}</p>
      <SaveError />
      <Segmented
        legend={t('appearance.theme')}
        value={a().theme}
        options={THEMES}
        label={(v) => t(('appearance.theme.' + v) as Key)}
        onChange={(v) => updateSettings({ appearance: { theme: v } })}
      />
      <fieldset class="set-field">
        <legend class="set-label">{t('appearance.palette')}</legend>
        <div class="palettes">
          <For each={PALETTES}>
            {(p) => (
              <label class="palette-opt" classList={{ on: a().palette === p }}>
                <input type="radio" name={paletteName} value={p} checked={a().palette === p} onChange={() => updateSettings({ appearance: { palette: p } })} />
                <span class="palette-preview" data-palette={p} data-scheme={scheme()} aria-hidden="true">
                  <span class="pp-side" />
                  <span class="pp-main">
                    <span class="pp-line" />
                    <span class="pp-line short" />
                    <span class="pp-accent" />
                  </span>
                </span>
                <span class="palette-name">{t(('appearance.palette.' + p) as Key)}</span>
              </label>
            )}
          </For>
        </div>
      </fieldset>
      <div class="set-row">
        <div class="grow">
          <label class="set-label" for="set-accent">
            {t('appearance.accent')}
          </label>
          <p class="field-hint">{t('appearance.accentHint')}</p>
        </div>
        <input id="set-accent" type="color" class="color-input" value={shownAccent()} onInput={(e) => pickAccent(e.currentTarget.value)} />
        <button type="button" class="btn sm" disabled={!a().accent} onClick={() => updateSettings({ appearance: { accent: '' } })}>
          <Icon name="refresh" size={14} />
          {t('appearance.accentReset')}
        </button>
      </div>
      <div class="set-grid">
        <label class="field">
          {t('appearance.uiFont')}
          <select class="input" value={a().uiFont} onChange={(e) => updateSettings({ appearance: { uiFont: e.currentTarget.value as UiFont } })}>
            <For each={UI_FONTS}>{(f) => <option value={f}>{UI_FONT_LABEL[f]()}</option>}</For>
          </select>
        </label>
        <label class="field">
          {t('appearance.monoFont')}
          <select class="input" value={a().monoFont} onChange={(e) => updateSettings({ appearance: { monoFont: e.currentTarget.value as MonoFont } })}>
            <For each={MONO_FONTS}>{(f) => <option value={f}>{MONO_FONT_LABEL[f]}</option>}</For>
          </select>
        </label>
      </div>
      <p class="field-hint">{t('appearance.fontHint')}</p>
      <div class="set-field">
        <div class="set-row">
          <label class="set-label grow" for="set-size">
            {t('appearance.textSize')}
          </label>
          <output class="mono" for="set-size">
            {t('appearance.textSizeValue', { size: a().textSize })}
          </output>
        </div>
        <input
          id="set-size"
          type="range"
          class="range"
          min={TEXT_MIN}
          max={TEXT_MAX}
          step="1"
          value={a().textSize}
          aria-valuetext={t('appearance.textSizeValue', { size: a().textSize })}
          onInput={(e) => updateSettings({ appearance: { textSize: Number(e.currentTarget.value) } })}
        />
      </div>
      <Segmented
        legend={t('appearance.chatWidth')}
        value={a().chatWidth}
        options={CHAT_WIDTHS}
        label={(v) => t(('appearance.chatWidth.' + v) as Key)}
        onChange={(v) => updateSettings({ appearance: { chatWidth: v } })}
      />
      <SwitchRow
        label={t('appearance.showUsage')}
        hint={t('appearance.showUsageHint')}
        checked={a().showUsage}
        onChange={(v) => updateSettings({ appearance: { showUsage: v } })}
      />
    </div>
  );
}

/** Shown until the server has sent the settings (the stored copy has only the appearance). */
function Loaded(props: { children: JSX.Element }) {
  return (
    <Show
      when={settingsLoaded()}
      fallback={
        <Show
          when={settingsError()}
          fallback={
            <p class="muted">
              <span class="spinner" aria-hidden="true" /> {t('settings.loading')}
            </p>
          }
        >
          <div class="banner error" role="alert">
            <Icon name="alert" size={18} />
            <span class="banner-text">{t('settings.loadFailed', { error: settingsError() })}</span>
            <button type="button" class="btn sm" onClick={() => void loadSettings()}>
              {t('common.retry')}
            </button>
          </div>
        </Show>
      }
    >
      {props.children}
    </Show>
  );
}

function NotificationsPane() {
  const n = () => settings().notifications;
  const set = (patch: Partial<Notifications>) => updateSettings({ notifications: patch });
  return (
    <div class="set-pane">
      <Loaded>
        <SaveError />
        <Section title={t('notify.where')}>
          <SwitchRow label={t('notify.desktop')} hint={t('notify.desktopHint')} checked={n().desktop} onChange={(v) => set({ desktop: v })} />
          <Show when={desktopInfo() && !desktopInfo()!.available}>
            <div class="banner attention" role="note">
              <Icon name="alert" size={18} />
              <span class="banner-text">{t('notify.desktopUnavailable')}</span>
            </div>
          </Show>
          <SwitchRow label={t('notify.phone')} hint={t('notify.phoneHint')} checked={n().phone} onChange={(v) => set({ phone: v })} />
        </Section>
        <Section title={t('notify.when')}>
          <SwitchRow label={t('notify.permission')} checked={n().permission} onChange={(v) => set({ permission: v })} />
          <SwitchRow label={t('notify.attention')} checked={n().attention} onChange={(v) => set({ attention: v })} />
          <SwitchRow label={t('notify.turnDone')} checked={n().turnDone} onChange={(v) => set({ turnDone: v })} />
        </Section>
        <Section title={t('notify.soundTitle')}>
          <SwitchRow label={t('notify.sound')} hint={t('notify.soundHint')} checked={n().sound} disabled={!n().desktop} onChange={(v) => set({ sound: v })} />
        </Section>
      </Loaded>
    </div>
  );
}

function LanguagePane() {
  const name = 'set-lang-' + ++uid;
  return (
    <div class="set-pane">
      <fieldset class="set-field">
        <legend class="set-label">{t('common.language')}</legend>
        <div class="lang-list">
          <For each={LANGS}>
            {(l) => (
              <label class="lang-opt" classList={{ on: lang() === l.code }} lang={l.code}>
                <input type="radio" name={name} value={l.code} checked={lang() === l.code} onChange={() => setLang(l.code)} />
                <span class="grow">{l.name}</span>
                <Show when={lang() === l.code}>
                  <Icon name="check" size={15} />
                </Show>
              </label>
            )}
          </For>
        </div>
      </fieldset>
      <p class="field-hint">{t('language.hint')}</p>
    </div>
  );
}

function DesktopPane() {
  const d = () => settings().desktop;
  const [busy, setBusy] = createSignal(false);
  const [restarting, setRestarting] = createSignal(false);
  const [error, setError] = createSignal('');
  let refresh: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(refresh));
  const setStart = (v: boolean) => {
    updateSettings({ desktop: { startWithWindows: v } });
    // The server writes the registry when it saves: read back what it says.
    clearTimeout(refresh);
    refresh = setTimeout(() => void loadDesktop(), 1500);
  };
  const install = async () => {
    setBusy(true);
    setError('');
    try {
      await api('/desktop/install', { method: 'POST' });
      setRestarting(true);
    } catch (e) {
      if (e instanceof ApiError && e.code === 'ALREADY_INSTALLED') void loadDesktop();
      else setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const reveal = (path: string) => void api('/desktop/reveal', { method: 'POST', json: { path } }).catch((e) => setError(errorText(e)));
  return (
    <div class="set-pane">
      <Loaded>
        <SaveError />
        <Section title={t('desktop.window')}>
          <SwitchRow label={t('desktop.closeToTray')} hint={t('desktop.closeToTrayHint')} checked={d().closeToTray} onChange={(v) => updateSettings({ desktop: { closeToTray: v } })} />
          <SwitchRow label={t('desktop.startWithWindows')} hint={t('desktop.startWithWindowsHint')} checked={d().startWithWindows} onChange={setStart} />
        </Section>
      </Loaded>
      <Section title={t('desktop.install')}>
        <Show when={error()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={18} />
            <span class="banner-text">{error()}</span>
          </div>
        </Show>
        <Show when={desktopInfo()}>
          {(info) => (
            <Show
              when={info().installed}
              fallback={
                <Show
                  when={!restarting()}
                  fallback={
                    <div class="banner success" role="status">
                      <Icon name="check" size={18} />
                      <span class="banner-text">{t('desktop.restarting')}</span>
                    </div>
                  }
                >
                  <p class="dialog-text">{t('desktop.notInstalled')}</p>
                  <p class="field-hint">{t('desktop.installHint')}</p>
                  <div class="remote-actions">
                    <button type="button" class="btn primary" disabled={busy()} onClick={() => void install()}>
                      <Show when={busy()} fallback={<Icon name="download" size={15} />}>
                        <span class="spinner" aria-hidden="true" />
                      </Show>
                      {busy() ? t('desktop.installing') : t('desktop.installBtn')}
                    </button>
                  </div>
                </Show>
              }
            >
              <div class="set-row">
                <Icon name="check" size={16} />
                <span class="grow">
                  {t('desktop.installed')} <code class="mono">{info().installDir}</code>
                </span>
                <Show when={info().installDir}>
                  <button type="button" class="btn sm" onClick={() => reveal(info().installDir)}>
                    <Icon name="folder" size={14} />
                    {t('desktop.reveal')}
                  </button>
                </Show>
              </div>
            </Show>
          )}
        </Show>
      </Section>
    </div>
  );
}

type UpdateStatus = {
  current: string;
  latest?: string;
  url?: string;
  state: 'idle' | 'checking' | 'downloading' | 'ready' | 'error';
  error?: string;
  enabled: boolean;
  /** false on a phone: updates are checked and installed from the computer. */
  local?: boolean;
};

function AboutPane() {
  const [status, setStatus] = createSignal<UpdateStatus>();
  const [unavailable, setUnavailable] = createSignal(false);
  const [restarting, setRestarting] = createSignal(false);
  let poll: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(poll));
  const follow = (s: UpdateStatus) => {
    setStatus(s);
    clearTimeout(poll);
    if (s.state === 'checking' || s.state === 'downloading') poll = setTimeout(() => void load(), 2000);
  };
  const load = async () => {
    try {
      follow(await api<UpdateStatus>('/update'));
    } catch {
      setUnavailable(true);
    }
  };
  const check = async () => {
    setStatus((s) => (s ? { ...s, state: 'checking', error: '' } : s));
    try {
      follow(await api<UpdateStatus>('/update/check', { method: 'POST' }));
    } catch (e) {
      setStatus((s) => (s ? { ...s, state: 'error', error: errorText(e) } : s));
    }
  };
  const restart = async () => {
    setRestarting(true);
    try {
      await restartForUpdate();
    } catch {
      setRestarting(false);
    }
  };
  onMount(() => void load());
  const version = () => desktopInfo()?.version || status()?.current || '';
  const busy = () => status()?.state === 'checking' || status()?.state === 'downloading';
  return (
    <div class="set-pane">
      <div class="about-head">
        <Logo size={56} />
        <div>
          <h3 class="about-name">GodCLI</h3>
          <Show when={version()}>
            <p class="muted mono">{t('about.version', { version: version() })}</p>
          </Show>
        </div>
      </div>
      <Section title={t('about.updates')}>
        <Show when={!unavailable()} fallback={<p class="field-hint">{t('about.remoteOnly')}</p>}>
          <Show when={status()} fallback={<p class="muted"><span class="spinner" aria-hidden="true" /> {t('common.loading')}</p>}>
            {(s) => (
              <>
                <p class="dialog-text" role="status">
                  <Switch fallback={t('about.upToDate')}>
                    <Match when={!s().enabled}>{t('about.disabled')}</Match>
                    <Match when={s().state === 'checking'}>{t('about.checking')}</Match>
                    <Match when={s().state === 'downloading'}>{t('about.downloading', { version: s().latest ?? '' })}</Match>
                    <Match when={s().state === 'ready'}>{restarting() ? t('update.restarting') : t('about.ready', { version: s().latest ?? '' })}</Match>
                    <Match when={s().state === 'error'}>{t('about.error', { error: s().error ?? '' })}</Match>
                  </Switch>
                </p>
                <Show when={s().local === false}>
                  <p class="field-hint">{t('about.remoteOnly')}</p>
                </Show>
                <div class="remote-actions">
                  <Show when={s().state === 'ready' && s().local !== false}>
                    <button type="button" class="btn primary" disabled={restarting()} onClick={() => void restart()}>
                      <Icon name="refresh" size={15} />
                      {t('update.restart')}
                    </button>
                  </Show>
                  <Show when={s().enabled && s().state !== 'ready' && s().local !== false}>
                    <button type="button" class="btn" disabled={busy()} onClick={() => void check()}>
                      <Show when={busy()} fallback={<Icon name="refresh" size={15} />}>
                        <span class="spinner" aria-hidden="true" />
                      </Show>
                      {t('about.check')}
                    </button>
                  </Show>
                  <Show when={s().url}>
                    {(url) => (
                      <button type="button" class="btn ghost" onClick={() => openExternal(url())}>
                        {t('update.notes')}
                      </button>
                    )}
                  </Show>
                </div>
              </>
            )}
          </Show>
        </Show>
      </Section>
      <Section title={t('about.links')}>
        <div class="about-links">
          <button type="button" class="btn" onClick={() => openExternal(REPO_URL)}>
            <Icon name="link" size={15} />
            {t('about.repo')}
          </button>
          <button type="button" class="btn" onClick={() => openExternal(LICENSE_URL)}>
            <Icon name="file" size={15} />
            {t('about.license')}
          </button>
        </div>
      </Section>
    </div>
  );
}

/** "Impostazioni": sections on the left (on top on a phone), the chosen one on the right. */
export function SettingsDialog(props: { tab?: SettingsTab }) {
  const [tab, setTab] = createSignal<SettingsTab>(props.tab ?? 'appearance');
  onMount(() => {
    void loadSettings();
    void loadDesktop();
  });
  const tabs = createMemo(() => TABS.filter((x) => x.id !== 'desktop' || desktopInfo()?.available));
  // The desktop section went away (a phone): show the first one.
  const current = () => (tabs().some((x) => x.id === tab()) ? tab() : 'appearance');
  let list!: HTMLDivElement;
  const focusTab = (id: SettingsTab) => list.querySelector<HTMLElement>('#set-tab-' + id)?.focus();
  const onKeyDown = (e: KeyboardEvent) => {
    const ids = tabs().map((x) => x.id);
    const i = ids.indexOf(current());
    let next: number | undefined;
    if (e.key === 'ArrowDown' || e.key === 'ArrowRight') next = (i + 1) % ids.length;
    else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') next = (i - 1 + ids.length) % ids.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = ids.length - 1;
    if (next === undefined) return;
    e.preventDefault();
    setTab(ids[next]);
    focusTab(ids[next]);
  };
  const label = () => t(TABS.find((x) => x.id === current())!.key);
  return (
    <Modal label={t('settings.title')} class="settings" onClose={closeDialog}>
      <header class="settings-head">
        <span class="dialog-icon">
          <Icon name="settings" size={18} />
        </span>
        <h2 class="grow">{t('settings.title')}</h2>
        <button type="button" class="icon-btn" onClick={closeDialog} aria-label={t('common.closeEsc')}>
          <Icon name="close" />
        </button>
      </header>
      <div class="settings-body">
        <div class="settings-tabs" role="tablist" aria-orientation="vertical" aria-label={t('settings.tabsAria')} ref={list} onKeyDown={onKeyDown}>
          <For each={tabs()}>
            {(x) => (
              <button
                type="button"
                role="tab"
                id={'set-tab-' + x.id}
                class="settings-tab"
                aria-selected={current() === x.id}
                aria-controls="set-panel"
                tabIndex={current() === x.id ? 0 : -1}
                ref={(el) => current() === x.id && queueMicrotask(() => el.focus())}
                onClick={() => setTab(x.id)}
              >
                <Icon name={x.icon} size={16} />
                <span>{t(x.key)}</span>
              </button>
            )}
          </For>
        </div>
        <div class="settings-panel" role="tabpanel" id="set-panel" aria-labelledby={'set-tab-' + current()} tabIndex={0}>
          <h2 class="settings-panel-title">{label()}</h2>
          <Switch>
            <Match when={current() === 'appearance'}>
              <AppearancePane />
            </Match>
            <Match when={current() === 'notifications'}>
              <NotificationsPane />
            </Match>
            <Match when={current() === 'agents'}>
              <AgentsPanel embedded />
            </Match>
            <Match when={current() === 'remote'}>
              <RemotePanel embedded />
            </Match>
            <Match when={current() === 'language'}>
              <LanguagePane />
            </Match>
            <Match when={current() === 'voice'}>
              <VoiceSettings />
            </Match>
            <Match when={current() === 'integrations'}>
              <ApiKeysSettings />
              <WebhookSettings />
            </Match>
            <Match when={current() === 'plugins'}>
              <PluginsSettings />
            </Match>
            <Match when={current() === 'desktop'}>
              <DesktopPane />
            </Match>
            <Match when={current() === 'browser'}>
              <BrowserSettings />
            </Match>
            <Match when={current() === 'cloud'}>
              <CloudSettings />
            </Match>
            <Match when={current() === 'import'}>
              <ClaudeImport />
            </Match>
            <Match when={current() === 'usage'}>
              <UsagePanel />
            </Match>
            <Match when={current() === 'about'}>
              <AboutPane />
            </Match>
          </Switch>
        </div>
      </div>
    </Modal>
  );
}
