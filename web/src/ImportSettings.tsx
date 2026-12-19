import { createSignal, For, onMount, Show } from 'solid-js';

import { api, ApiError } from '@/api';
import { refreshCatalog } from '@/catalog';
import { errorText } from '@/format';
import { formatDate, LANGS, setLang, t, type Key, type Lang } from '@/i18n';
import { Icon } from '@/icons';
import { loadSettings } from '@/settings';

/** A CodeCLI or CloudCLI installation (docs/IMPORT.md). */
export type ImportSource = {
  path: string;
  kind: 'codecli' | 'cloudcli';
  database: string;
  envFile?: string;
  size: number;
  modifiedAt: string;
  standard: boolean;
};

export type ImportCategory = 'titles' | 'pins' | 'archived' | 'projects' | 'appearance' | 'language' | 'scheduled' | 'webhooks' | 'voice';

export type ImportReport = {
  source: ImportSource;
  categories: { id: ImportCategory; found: number; new: number }[];
  listOnly: { id: 'apiKeys' | 'plugins' | 'models'; count: number; names?: string[]; reason: string }[];
  language?: Lang;
  voice?: { host: string; hasKey: boolean; sttModel?: string; ttsModel?: string; ttsVoice?: string };
  applied: boolean;
};

export const importApi = {
  sources: () => api<{ sources: ImportSource[]; categories: ImportCategory[] }>('/import/sources'),
  preview: (path: string) => api<ImportReport>('/import/preview', { method: 'POST', json: { path } }),
  run: (path: string, categories: ImportCategory[]) => api<ImportReport>('/import', { method: 'POST', json: { path, categories } }),
};

const KIND_LABEL = { codecli: 'CodeCLI', cloudcli: 'CloudCLI' } as const;

/** The Importa section of the settings window: from CodeCLI and CloudCLI, only from the computer. */
export function ImportSettings() {
  const [sources, setSources] = createSignal<ImportSource[]>();
  const [chosen, setChosen] = createSignal('');
  const [other, setOther] = createSignal('');
  const [report, setReport] = createSignal<ImportReport>();
  const [picked, setPicked] = createSignal<ImportCategory[]>([]);
  const [busy, setBusy] = createSignal<'' | 'preview' | 'import'>('');
  const [error, setError] = createSignal('');
  const [done, setDone] = createSignal<ImportReport>();
  const [remote, setRemote] = createSignal(false);

  const fail = (e: unknown) => {
    if (e instanceof ApiError && e.status === 404 && !e.code) setRemote(true);
    else setError(errorText(e));
  };

  const preview = async (path: string) => {
    if (!path.trim()) return;
    setChosen(path);
    setBusy('preview');
    setError('');
    setDone(undefined);
    try {
      const r = await importApi.preview(path);
      setReport(r);
      setPicked(r.categories.filter((c) => c.new > 0).map((c) => c.id));
    } catch (e) {
      setReport(undefined);
      fail(e);
    } finally {
      setBusy('');
    }
  };

  onMount(async () => {
    try {
      const r = await importApi.sources();
      setSources(r.sources);
      if (r.sources.length > 0) void preview(r.sources[0].path);
    } catch (e) {
      setSources([]);
      fail(e);
    }
  });

  const toggle = (id: ImportCategory, on: boolean) => setPicked((list) => (on ? [...list.filter((x) => x !== id), id] : list.filter((x) => x !== id)));

  const run = async () => {
    const r = report();
    if (!r || picked().length === 0) return;
    setBusy('import');
    setError('');
    try {
      const res = await importApi.run(chosen(), picked());
      setDone(res);
      if (res.language) setLang(res.language);
      if (res.categories.some((c) => c.id === 'appearance' && c.new > 0)) void loadSettings();
      if (res.categories.some((c) => ['titles', 'pins', 'archived', 'projects'].includes(c.id) && c.new > 0)) refreshCatalog();
      await preview(chosen());
      setDone(res);
    } catch (e) {
      fail(e);
    } finally {
      setBusy('');
    }
  };

  const total = (r: ImportReport) => r.categories.reduce((n, c) => n + (c.id === 'language' ? 0 : c.new), 0) + (r.language ? 1 : 0);
  const detail = (r: ImportReport, id: ImportCategory) => {
    if (id === 'voice' && r.voice) return t('importer.voiceDetail', { host: r.voice.host, key: r.voice.hasKey ? t('importer.voiceKey') : t('importer.voiceNoKey') });
    if (id === 'language' && r.language) return t('importer.languageDetail', { name: LANGS.find((l) => l.code === r.language)?.name ?? r.language });
    return '';
  };
  const countText = (c: { found: number; new: number }) =>
    c.found === 0 ? t('importer.empty') : c.new > 0 ? t('importer.count', { new: c.new, found: c.found }) : t('importer.countNone', { found: c.found });

  return (
    <div class="set-pane importer">
      <p class="field-hint">{t('importer.intro')}</p>
      <Show when={!remote()} fallback={<p class="field-hint">{t('importer.localOnly')}</p>}>
        <Show when={error()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={18} />
            <span class="banner-text">{error()}</span>
          </div>
        </Show>
        <section class="set-section">
          <h3>{t('importer.found')}</h3>
          <Show
            when={sources()}
            fallback={
              <p class="muted">
                <span class="spinner" aria-hidden="true" /> {t('settings.loading')}
              </p>
            }
          >
            {(list) => (
              <Show when={list().length > 0} fallback={<p class="field-hint">{t('importer.none')}</p>}>
                <div class="importer-sources" role="radiogroup" aria-label={t('importer.found')}>
                  <For each={list()}>
                    {(s) => (
                      <label class="importer-source" classList={{ on: chosen() === s.path }}>
                        <input type="radio" name="importer-source" checked={chosen() === s.path} disabled={!!busy()} onChange={() => void preview(s.path)} />
                        <span class="grow">
                          <span class="importer-source-kind">{KIND_LABEL[s.kind]}</span>
                          <code class="mono">{s.path}</code>
                          <span class="field-hint">{t('importer.modified', { date: formatDate(s.modifiedAt) })}</span>
                        </span>
                      </label>
                    )}
                  </For>
                </div>
              </Show>
            )}
          </Show>
          <form
            class="importer-other"
            onSubmit={(e) => {
              e.preventDefault();
              void preview(other());
            }}
          >
            <label class="field grow">
              {t('importer.other')}
              <input
                class="input mono"
                type="text"
                spellcheck={false}
                autocomplete="off"
                placeholder={t('importer.otherPlaceholder')}
                value={other()}
                onInput={(e) => setOther(e.currentTarget.value)}
              />
            </label>
            <button type="submit" class="btn" disabled={!!busy() || !other().trim()}>
              <Show when={busy() === 'preview'} fallback={<Icon name="search" size={15} />}>
                <span class="spinner" aria-hidden="true" />
              </Show>
              {busy() === 'preview' ? t('importer.analyzing') : t('importer.analyze')}
            </button>
          </form>
          <p class="field-hint">{t('importer.otherHint')}</p>
        </section>

        <Show when={report()}>
          {(r) => (
            <section class="set-section">
              <h3>
                {t('importer.what')} · {KIND_LABEL[r().source.kind]}
              </h3>
              <ul class="importer-cats">
                <For each={r().categories}>
                  {(c) => (
                    <li>
                      <label class="importer-cat" classList={{ off: c.new === 0 }}>
                        <input
                          type="checkbox"
                          checked={picked().includes(c.id)}
                          disabled={c.new === 0 || !!busy()}
                          onChange={(e) => toggle(c.id, e.currentTarget.checked)}
                        />
                        <span class="grow">
                          <span>{t(('importer.cat.' + c.id) as Key)}</span>
                          <Show when={detail(r(), c.id)}>
                            <span class="field-hint">{detail(r(), c.id)}</span>
                          </Show>
                        </span>
                        <span class="importer-count">{countText(c)}</span>
                      </label>
                    </li>
                  )}
                </For>
              </ul>
              <Show when={r().listOnly.length > 0}>
                <h3>{t('importer.listOnly')}</h3>
                <ul class="importer-list">
                  <For each={r().listOnly}>
                    {(l) => <li>{t(('importer.list.' + l.id) as Key, { count: l.count, names: (l.names ?? []).join(', ') })}</li>}
                  </For>
                </ul>
              </Show>
              <p class="field-hint">{t('importer.never')}</p>
              <Show when={done()}>
                {(d) => (
                  <div class="banner success" role="status">
                    <Icon name="check" size={18} />
                    <span class="banner-text">
                      {total(d()) > 0 ? t('importer.done', { count: total(d()) }) : t('importer.doneNothing')}
                      <span>{t('importer.again')}</span>
                    </span>
                  </div>
                )}
              </Show>
              <div class="remote-actions">
                <button type="button" class="btn primary" disabled={!!busy() || picked().length === 0} onClick={() => void run()}>
                  <Show when={busy() === 'import'} fallback={<Icon name="download" size={15} />}>
                    <span class="spinner" aria-hidden="true" />
                  </Show>
                  {busy() === 'import' ? t('importer.importing') : t('importer.import')}
                </button>
              </div>
            </section>
          )}
        </Show>
      </Show>
    </div>
  );
}
