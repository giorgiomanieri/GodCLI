import { createSignal, For, onMount, Show, type JSX } from 'solid-js';

import { api, ApiError } from '@/api';
import { ExtrasIcon } from '@/ExtrasIcons';
import { loadVoice, saveVoice, voice, type VoicePatch } from '@/extras';
import { errorText } from '@/format';
import { formatDate, relativeTime, t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { CopyLink } from '@/ui';

let uid = 0;

function Section(props: { title: string; icon: JSX.Element; children: JSX.Element }) {
  return (
    <section class="set-section">
      <h3 class="xset-title">
        {props.icon} {props.title}
      </h3>
      {props.children}
    </section>
  );
}

function Toggle(props: { label: string; hint?: string; checked: boolean; disabled?: boolean; onChange: (v: boolean) => void }) {
  const id = 'xset-sw-' + ++uid;
  return (
    <div class="set-row">
      <div class="grow">
        <div class="set-label" id={id}>
          {props.label}
        </div>
        <Show when={props.hint}>
          <p class="field-hint">{props.hint}</p>
        </Show>
      </div>
      <button type="button" role="switch" class="switch" aria-checked={props.checked} aria-labelledby={id} disabled={props.disabled} onClick={() => props.onChange(!props.checked)}>
        <span class="switch-knob" />
      </button>
    </div>
  );
}

function ErrorBanner(props: { text: string }) {
  return (
    <Show when={props.text}>
      <div class="banner error" role="alert">
        <Icon name="alert" size={16} />
        <span class="banner-text">{props.text}</span>
      </div>
    </Show>
  );
}

/** A delete button that asks once more inline. */
function DeleteButton(props: { confirm: string; label: string; onConfirm: () => void }) {
  const [asking, setAsking] = createSignal(false);
  return (
    <Show
      when={asking()}
      fallback={
        <button type="button" class="btn sm ghost danger" onClick={() => setAsking(true)}>
          <Icon name="trash" size={14} /> {props.label}
        </button>
      }
    >
      <span class="xset-confirm" role="alert">
        {props.confirm}
        <button type="button" class="btn sm danger" onClick={() => (setAsking(false), props.onConfirm())}>
          {props.label}
        </button>
        <button type="button" class="btn sm" onClick={() => setAsking(false)}>
          {t('common.cancel')}
        </button>
      </span>
    </Show>
  );
}

/** A secret shown once, with a copy button. */
function OnceSecret(props: { value: string; note: string; copyLabel: string; onDone: () => void }) {
  return (
    <div class="banner success xset-once" role="status">
      <Icon name="check" size={16} />
      <div class="banner-text">
        <strong>{props.note}</strong>
        <CopyLink value={props.value} label={props.copyLabel} />
      </div>
      <button type="button" class="icon-btn sm" onClick={() => props.onDone()} aria-label={t('common.close')}>
        <Icon name="close" size={12} />
      </button>
    </div>
  );
}

const FORMATS = ['mp3', 'opus', 'aac', 'flac', 'wav'];

/** Settings → Voice: the OpenAI-compatible provider for dictation and reading aloud. */
export function VoiceSettings() {
  const [form, setForm] = createSignal({ baseUrl: '', sttModel: '', ttsModel: '', ttsVoice: '', ttsFormat: 'mp3' });
  const [key, setKey] = createSignal('');
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const fill = () => {
    const v = voice();
    if (v) setForm({ baseUrl: v.baseUrl, sttModel: v.sttModel, ttsModel: v.ttsModel, ttsVoice: v.ttsVoice, ttsFormat: v.ttsFormat || 'mp3' });
  };
  onMount(() => void loadVoice(true).then(fill));
  const field = (name: keyof ReturnType<typeof form>) => (e: { currentTarget: { value: string } }) => setForm({ ...form(), [name]: e.currentTarget.value });

  const save = async (extra: VoicePatch = {}) => {
    setBusy(true);
    setError('');
    setStatus('');
    try {
      const patch: VoicePatch = { ...form(), ...extra };
      if (key().trim()) patch.apiKey = key().trim();
      await saveVoice(patch);
      setKey('');
      fill();
      setStatus(t('extras.voiceSet.saved'));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const test = async () => {
    setBusy(true);
    setError('');
    setStatus('');
    try {
      const r = await api<{ ok: boolean; error?: string }>('/extras/voice/test', { method: 'POST' });
      if (r.ok) setStatus(t('extras.voiceSet.testOk'));
      else setError(t('extras.voiceSet.testFail', { error: r.error ?? '' }));
    } catch (e) {
      setError(t('extras.voiceSet.testFail', { error: errorText(e) }));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Section title={t('extras.voiceSet.title')} icon={<ExtrasIcon name="mic" size={16} />}>
      <p class="field-hint">{t('extras.voiceSet.hint')}</p>
      <ErrorBanner text={error()} />
      <form
        class="xset-form"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <label class="field">
          {t('extras.voiceSet.baseUrl')}
          <input class="input" type="url" value={form().baseUrl} placeholder="https://api.openai.com/v1" onInput={field('baseUrl')} />
          <span class="field-hint">{t('extras.voiceSet.baseUrlHint')}</span>
        </label>
        <label class="field">
          <span>
            {t('extras.voiceSet.apiKey')} <span class="chip">{voice()?.apiKeySet ? t('extras.voiceSet.apiKeySet') : t('extras.voiceSet.apiKeyNotSet')}</span>
          </span>
          <input class="input" type="password" autocomplete="off" value={key()} placeholder={t('extras.voiceSet.apiKeyPlaceholder')} onInput={(e) => setKey(e.currentTarget.value)} />
        </label>
        <Show when={voice()?.apiKeySet}>
          <button type="button" class="link-btn xset-left" onClick={() => void save({ clearApiKey: true })}>
            {t('extras.voiceSet.clearKey')}
          </button>
        </Show>
        <label class="field">
          {t('extras.voiceSet.sttModel')}
          <input class="input" value={form().sttModel} onInput={field('sttModel')} />
        </label>
        <Toggle
          label={t('extras.voiceSet.tts')}
          hint={t('extras.voiceSet.ttsHint')}
          checked={!!voice()?.ttsEnabled}
          disabled={busy()}
          onChange={(v) => void save({ ttsEnabled: v })}
        />
        <Show when={voice()?.ttsEnabled}>
          <div class="xset-grid">
            <label class="field">
              {t('extras.voiceSet.ttsModel')}
              <input class="input" value={form().ttsModel} onInput={field('ttsModel')} />
            </label>
            <label class="field">
              {t('extras.voiceSet.ttsVoice')}
              <input class="input" value={form().ttsVoice} onInput={field('ttsVoice')} />
            </label>
            <label class="field">
              {t('extras.voiceSet.ttsFormat')}
              <select class="input" value={form().ttsFormat} onChange={field('ttsFormat')}>
                <For each={FORMATS}>{(f) => <option value={f}>{f}</option>}</For>
              </select>
            </label>
          </div>
        </Show>
        <div class="remote-actions">
          <button type="submit" class="btn primary" disabled={busy()}>
            {t('extras.voiceSet.save')}
          </button>
          <button type="button" class="btn" disabled={busy() || !voice()?.configured} onClick={() => void test()}>
            {t('extras.voiceSet.test')}
          </button>
          <span class="remote-note" role="status">
            {status()}
          </span>
        </div>
      </form>
    </Section>
  );
}

type ApiKey = { id: number; name: string; prefix: string; projects: string[]; active: boolean; createdAt: string; lastUsedAt?: string };

/** A 404 with an empty body: the tunnel hides this from phones. */
const hiddenFromPhone = (e: unknown) => e instanceof ApiError && e.status === 404;

/** Settings → API keys (managed only on the computer). */
export function ApiKeysSettings() {
  const [keys, setKeys] = createSignal<ApiKey[]>();
  const [local, setLocal] = createSignal(true);
  const [name, setName] = createSignal('');
  const [projects, setProjects] = createSignal('');
  const [secret, setSecret] = createSignal('');
  const [error, setError] = createSignal('');
  const load = async () => {
    try {
      setKeys((await api<{ keys: ApiKey[] }>('/extras/apikeys')).keys);
    } catch (e) {
      if (hiddenFromPhone(e)) setLocal(false);
      else setError(errorText(e));
    }
  };
  onMount(() => void load());
  const run = async (p: Promise<unknown>) => {
    setError('');
    try {
      await p;
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const create = async () => {
    setError('');
    try {
      const list = projects()
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await api<{ secret: string }>('/extras/apikeys', { method: 'POST', json: { name: name(), projects: list } });
      setSecret(res.secret);
      setName('');
      setProjects('');
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  return (
    <Section title={t('extras.keys.title')} icon={<ExtrasIcon name="key" size={16} />}>
      <Show when={local()} fallback={<p class="field-hint">{t('extras.localOnly')}</p>}>
        <p class="field-hint">{t('extras.keys.hint')}</p>
        <p class="field-hint mono">{t('extras.keys.usage')}</p>
        <ErrorBanner text={error()} />
        <Show when={secret()}>
          <OnceSecret value={secret()} note={t('extras.keys.createdOnce')} copyLabel={t('extras.keys.copy')} onDone={() => setSecret('')} />
        </Show>
        <Show when={keys()} fallback={<p class="muted">{t('common.loading')}</p>}>
          <Show when={keys()!.length} fallback={<p class="field-hint">{t('extras.keys.none')}</p>}>
            <ul class="xset-list">
              <For each={keys()}>
                {(k) => (
                  <li class="xset-item">
                    <div class="grow">
                      <div class="set-label">
                        {k.name} <code class="mono muted">{k.prefix}…</code>
                      </div>
                      <p class="field-hint" title={k.projects.join('\n')}>
                        {k.projects.length ? t('extras.keys.nProjects', { count: k.projects.length }) : t('extras.keys.allProjects')} ·{' '}
                        {k.lastUsedAt ? t('extras.keys.lastUsed', { time: relativeTime(k.lastUsedAt) }) : t('extras.keys.neverUsed')}
                      </p>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      class="switch"
                      aria-checked={k.active}
                      aria-label={t('extras.keys.active')}
                      title={t('extras.keys.active')}
                      onClick={() => void run(api(`/extras/apikeys/${k.id}`, { method: 'PATCH', json: { active: !k.active } }))}
                    >
                      <span class="switch-knob" />
                    </button>
                    <DeleteButton
                      label={t('extras.keys.delete')}
                      confirm={t('extras.keys.deleteConfirm', { name: k.name })}
                      onConfirm={() => void run(api(`/extras/apikeys/${k.id}`, { method: 'DELETE' }))}
                    />
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </Show>
        <form
          class="xset-form"
          onSubmit={(e) => {
            e.preventDefault();
            void create();
          }}
        >
          <label class="field">
            {t('extras.keys.name')}
            <input class="input" value={name()} maxLength={80} placeholder={t('extras.keys.namePlaceholder')} onInput={(e) => setName(e.currentTarget.value)} />
          </label>
          <label class="field">
            {t('extras.keys.projects')}
            <textarea class="input mono" rows={2} value={projects()} onInput={(e) => setProjects(e.currentTarget.value)} />
            <span class="field-hint">{t('extras.keys.projectsHint')}</span>
          </label>
          <div class="remote-actions">
            <button type="submit" class="btn primary" disabled={!name().trim()}>
              <Icon name="plus" size={14} /> {t('extras.keys.create')}
            </button>
          </div>
        </form>
      </Show>
    </Section>
  );
}

type Webhook = { id: number; name: string; url: string; kinds: string[]; active: boolean; createdAt: string; lastAt?: string; lastStatus?: number; lastError?: string };

const KIND_KEY: Record<string, Key> = {
  permission: 'extras.hooks.kind.permission',
  attention: 'extras.hooks.kind.attention',
  turnDone: 'extras.hooks.kind.turnDone',
};
const KINDS = Object.keys(KIND_KEY);

/** Settings → Webhooks (managed only on the computer). */
export function WebhookSettings() {
  const [hooks, setHooks] = createSignal<Webhook[]>();
  const [local, setLocal] = createSignal(true);
  const [name, setName] = createSignal('');
  const [url, setUrl] = createSignal('');
  const [kinds, setKinds] = createSignal<string[]>([...KINDS]);
  const [secret, setSecret] = createSignal('');
  const [error, setError] = createSignal('');
  const [testing, setTesting] = createSignal<number>();
  const load = async () => {
    try {
      setHooks((await api<{ webhooks: Webhook[] }>('/extras/webhooks')).webhooks);
    } catch (e) {
      if (hiddenFromPhone(e)) setLocal(false);
      else setError(errorText(e));
    }
  };
  onMount(() => void load());
  const run = async (p: Promise<{ secret?: string } | null>) => {
    setError('');
    try {
      const res = await p;
      if (res?.secret) setSecret(res.secret);
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const create = () =>
    run(api<{ secret: string }>('/extras/webhooks', { method: 'POST', json: { name: name() || undefined, url: url(), kinds: kinds() } })).then(() => {
      if (!error()) {
        setName('');
        setUrl('');
      }
    });
  const test = async (h: Webhook) => {
    setTesting(h.id);
    await run(api('/extras/webhooks/' + h.id + '/test', { method: 'POST' }).then(() => null));
    setTesting(undefined);
  };
  const toggleKind = (k: string) => setKinds(kinds().includes(k) ? kinds().filter((x) => x !== k) : [...kinds(), k]);
  return (
    <Section title={t('extras.hooks.title')} icon={<ExtrasIcon name="webhook" size={16} />}>
      <Show when={local()} fallback={<p class="field-hint">{t('extras.localOnly')}</p>}>
        <p class="field-hint">{t('extras.hooks.hint')}</p>
        <ErrorBanner text={error()} />
        <Show when={secret()}>
          <OnceSecret value={secret()} note={t('extras.hooks.secretOnce')} copyLabel={t('extras.hooks.copySecret')} onDone={() => setSecret('')} />
        </Show>
        <Show when={hooks()} fallback={<p class="muted">{t('common.loading')}</p>}>
          <Show when={hooks()!.length} fallback={<p class="field-hint">{t('extras.hooks.none')}</p>}>
            <ul class="xset-list">
              <For each={hooks()}>
                {(h) => (
                  <li class="xset-item">
                    <div class="grow">
                      <div class="set-label">{h.name}</div>
                      <code class="mono muted xset-url" title={h.url}>
                        {h.url}
                      </code>
                      <p class="field-hint">{h.kinds.map((k) => (KIND_KEY[k] ? t(KIND_KEY[k]) : k)).join(' · ')}</p>
                      <p class="field-hint" classList={{ 'field-error': !!h.lastError }}>
                        {!h.lastAt
                          ? t('extras.hooks.never')
                          : h.lastError
                            ? t('extras.hooks.lastFail', { time: formatDate(h.lastAt), error: h.lastError })
                            : t('extras.hooks.lastOk', { time: formatDate(h.lastAt) })}
                      </p>
                    </div>
                    <div class="xset-actions">
                      <button
                        type="button"
                        role="switch"
                        class="switch"
                        aria-checked={h.active}
                        aria-label={t('extras.hooks.active')}
                        title={t('extras.hooks.active')}
                        onClick={() => void run(api(`/extras/webhooks/${h.id}`, { method: 'PATCH', json: { active: !h.active } }))}
                      >
                        <span class="switch-knob" />
                      </button>
                      <button type="button" class="btn sm" disabled={testing() === h.id} onClick={() => void test(h)}>
                        {t('extras.hooks.test')}
                      </button>
                      <button
                        type="button"
                        class="btn sm ghost"
                        onClick={() => void run(api<{ secret?: string }>(`/extras/webhooks/${h.id}`, { method: 'PATCH', json: { rotateSecret: true } }))}
                      >
                        {t('extras.hooks.rotate')}
                      </button>
                      <DeleteButton
                        label={t('extras.hooks.delete')}
                        confirm={t('extras.hooks.deleteConfirm', { name: h.name })}
                        onConfirm={() => void run(api(`/extras/webhooks/${h.id}`, { method: 'DELETE' }))}
                      />
                    </div>
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </Show>
        <form
          class="xset-form"
          onSubmit={(e) => {
            e.preventDefault();
            void create();
          }}
        >
          <div class="xset-grid">
            <label class="field">
              {t('extras.hooks.name')}
              <input class="input" value={name()} maxLength={80} onInput={(e) => setName(e.currentTarget.value)} />
            </label>
            <label class="field xset-wide">
              {t('extras.hooks.url')}
              <input class="input" type="url" required value={url()} placeholder="https://…" onInput={(e) => setUrl(e.currentTarget.value)} />
            </label>
          </div>
          <fieldset class="set-field">
            <legend class="set-label">{t('extras.hooks.kinds')}</legend>
            <div class="xset-kinds">
              <For each={KINDS}>
                {(k) => (
                  <label class="xset-kind">
                    <input type="checkbox" checked={kinds().includes(k)} onChange={() => toggleKind(k)} /> {t(KIND_KEY[k])}
                  </label>
                )}
              </For>
            </div>
          </fieldset>
          <div class="remote-actions">
            <button type="submit" class="btn primary" disabled={!url().trim() || !kinds().length}>
              <Icon name="plus" size={14} /> {t('extras.hooks.add')}
            </button>
          </div>
        </form>
      </Show>
    </Section>
  );
}
