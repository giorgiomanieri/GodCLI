import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { browserProfiles, browserStatus, deleteBrowserProfile, installExtension, saveBrowserSettings, type BrowserProfile, type BrowserStatus } from '@/browserApi';
import { openDialog } from '@/dialogs';
import { ago, errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { openExternal } from '@/remote';

const IDLE_CHOICES = [5, 10, 15, 30, 60, 120, 240];

let uid = 0;

function Toggle(props: { label: string; hint: string; checked: boolean; disabled?: boolean; onChange: (v: boolean) => void }) {
  const id = 'browser-sw-' + ++uid;
  return (
    <div class="set-row">
      <div class="grow">
        <div class="set-label" id={id}>
          {props.label}
        </div>
        <p class="field-hint" id={id + '-hint'}>
          {props.hint}
        </p>
      </div>
      <button
        type="button"
        role="switch"
        class="switch"
        aria-checked={props.checked}
        aria-labelledby={id}
        aria-describedby={id + '-hint'}
        disabled={props.disabled}
        onClick={() => props.onChange(!props.checked)}
      >
        <span class="switch-knob" />
      </button>
    </div>
  );
}

/** The person's own Chrome: the state of GodCLI's extension there, and how to load it. */
function ChromeSection(props: { status: BrowserStatus; local: boolean; onChanged: () => void; onError: (e: string) => void }) {
  const x = () => props.status.extension;
  const install = () => void installExtension().then(props.onChanged, (e) => props.onError(errorText(e)));
  return (
    <section class="set-section">
      <h3>
        {t('browser.chrome.title')} <span class="chip">{x().connected ? t('browser.chrome.on') : t('browser.chrome.off')}</span>
      </h3>
      <p class="field-hint">{t('browser.chrome.hint')}</p>
      <Show when={x().connected && !props.status.enabled}>
        <p class="field-hint">{t('browser.chrome.needsEnabled')}</p>
      </Show>
      <Show when={props.local && !x().connected}>
        <Show
          when={x().installed}
          fallback={
            <div class="remote-actions">
              <button type="button" class="btn" onClick={install}>
                <Icon name="download" size={15} />
                {t('browser.chrome.install')}
              </button>
            </div>
          }
        >
          <ol class="browser-steps">
            <li>{t('browser.chrome.step1')}</li>
            <li>
              {t('browser.chrome.step2')}
              <code class="mono">{x().path}</code>
              <button
                type="button"
                class="btn sm"
                onClick={() => void api('/open-file', { method: 'POST', json: { path: x().path } }).catch((e) => props.onError(errorText(e)))}
              >
                <Icon name="folder" size={14} />
                {t('browser.chrome.folder')}
              </button>
            </li>
            <li>{t('browser.chrome.step3')}</li>
          </ol>
        </Show>
      </Show>
    </section>
  );
}

/** The Browser section of the settings window. */
export function BrowserSettings() {
  const [status, setStatus] = createSignal<BrowserStatus>();
  const [profiles, setProfiles] = createSignal<BrowserProfile[]>([]);
  const [error, setError] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [confirm, setConfirm] = createSignal('');
  const loadProfiles = () => void browserProfiles().then(setProfiles, (e) => setError(errorText(e)));
  onMount(() => {
    void browserStatus().then(setStatus, (e) => setError(errorText(e)));
    loadProfiles();
    // The extension connects by itself while the person follows the steps.
    const timer = setInterval(() => !saving() && !document.hidden && void browserStatus().then((s) => !saving() && setStatus(s), () => undefined), 3000);
    onCleanup(() => clearInterval(timer));
  });
  const local = () => status()?.local ?? false;
  const save = async (patch: Parameters<typeof saveBrowserSettings>[0]) => {
    setSaving(true);
    setError('');
    try {
      setStatus(await saveBrowserSettings(patch));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setSaving(false);
    }
  };
  const remove = async (name: string) => {
    setConfirm('');
    try {
      await deleteBrowserProfile(name);
    } catch (e) {
      setError(errorText(e));
    }
    loadProfiles();
  };

  return (
    <div class="set-pane browser-settings">
      <p class="field-hint">{t('browser.settings.intro')}</p>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <Show
        when={status()}
        fallback={
          <p class="muted">
            <span class="spinner" aria-hidden="true" /> {t('settings.loading')}
          </p>
        }
      >
        {(s) => (
          <>
            <Show
              when={s().browser}
              fallback={
                <div class="banner attention" role="note">
                  <Icon name="alert" size={18} />
                  <span class="banner-text">{t('browser.settings.notFound')}</span>
                  <button type="button" class="btn sm" onClick={() => openExternal(s().installUrl)}>
                    <Icon name="download" size={14} />
                    {t('browser.settings.install')}
                  </button>
                </div>
              }
            >
              <p class="set-row">
                <Icon name="check" size={16} />
                <span class="grow">{t('browser.settings.found', { name: s().browser })}</span>
              </p>
            </Show>
            <Show when={!s().local}>
              <p class="field-hint">{t('browser.settings.localOnly')}</p>
            </Show>
            <section class="set-section">
              <Toggle
                label={t('browser.settings.enabled')}
                hint={t('browser.settings.enabledHint')}
                checked={s().enabled}
                disabled={!local() || saving()}
                onChange={(v) => void save({ enabled: v })}
              />
              <Toggle
                label={t('browser.settings.visible')}
                hint={t('browser.settings.visibleHint')}
                checked={s().visible}
                disabled={!local() || saving()}
                onChange={(v) => void save({ visible: v })}
              />
              <div class="set-row">
                <label class="set-label grow" for="browser-idle">
                  {t('browser.settings.idle')}
                </label>
                <select
                  id="browser-idle"
                  class="input browser-idle"
                  value={s().idleMinutes}
                  disabled={!local() || saving()}
                  onChange={(e) => void save({ idleMinutes: Number(e.currentTarget.value) })}
                >
                  <For each={IDLE_CHOICES.includes(s().idleMinutes) ? IDLE_CHOICES : [...IDLE_CHOICES, s().idleMinutes].sort((a, b) => a - b)}>
                    {(m) => <option value={m}>{t('browser.settings.minutes', { count: m })}</option>}
                  </For>
                </select>
              </div>
            </section>
            <ChromeSection status={s()} local={local()} onError={setError} onChanged={() => void browserStatus().then(setStatus, (e) => setError(errorText(e)))} />
            <div class="remote-actions">
              <button type="button" class="btn" onClick={() => openDialog({ kind: 'browser' })}>
                <Icon name="globe" size={15} />
                {t('browser.settings.openPanel')}
              </button>
            </div>
          </>
        )}
      </Show>
      <section class="set-section">
        <h3>{t('browser.settings.profiles')}</h3>
        <Show when={profiles().length} fallback={<p class="field-hint">{t('browser.settings.noProfiles')}</p>}>
          <ul class="browser-profiles">
            <For each={profiles()}>
              {(p) => (
                <li class="set-row">
                  <span class="grow">
                    <span class="mono">{p.name}</span>{' '}
                    <span class="muted">
                      {p.inUse ? t('browser.settings.inUse') : t('browser.settings.updated', { when: ago(p.updatedAt) })}
                    </span>
                  </span>
                  <Show
                    when={confirm() === p.name}
                    fallback={
                      <button type="button" class="btn sm danger" disabled={!local() || p.inUse} onClick={() => setConfirm(p.name)}>
                        <Icon name="trash" size={14} />
                        {t('browser.settings.delete')}
                      </button>
                    }
                  >
                    <span class="field-hint">{t('browser.settings.confirmDelete')}</span>
                    <button type="button" class="btn sm" onClick={() => setConfirm('')}>
                      {t('common.cancel')}
                    </button>
                    <button type="button" class="btn sm danger" onClick={() => void remove(p.name)}>
                      <Icon name="trash" size={14} />
                      {t('browser.settings.delete')}
                    </button>
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </section>
    </div>
  );
}
