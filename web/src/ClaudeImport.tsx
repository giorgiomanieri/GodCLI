import { createSignal, For, onMount, Show } from 'solid-js';

import { api, ApiError } from '@/api';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';

type Count = { id: string; found: number; new: number; projects?: number };
type Source = { name: string; dir: string; default: boolean; categories: Count[] };
type Report = { from: string; to: string; categories: Count[]; applied: boolean };

/**
 * Importa › Da Claude Code: the global instructions, Claude's memory of every project, custom
 * agents, commands and skills of another Claude folder on this computer (usually ~/.claude,
 * the plain Claude Code) brought into the account GodCLI starts Claude with. Nothing is overwritten.
 */
export function ClaudeImport() {
  const [to, setTo] = createSignal('');
  const [sources, setSources] = createSignal<Source[]>();
  const [chosen, setChosen] = createSignal('');
  const [picked, setPicked] = createSignal<string[]>([]);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  /** How many items the last import brought. */
  const [done, setDone] = createSignal<number>();
  const [remote, setRemote] = createSignal(false);

  const source = () => sources()?.find((s) => s.dir === chosen());
  const choose = (s: Source) => {
    setChosen(s.dir);
    setPicked(s.categories.filter((c) => c.new > 0).map((c) => c.id));
  };
  const load = async () => {
    try {
      const r = await api<{ to: string; sources: Source[] }>('/import/claude');
      setTo(r.to);
      setSources(r.sources);
      const keep = r.sources.find((s) => s.dir === chosen()) ?? r.sources.find((s) => s.default) ?? r.sources[0];
      if (keep) choose(keep);
    } catch (e) {
      setSources([]);
      if (e instanceof ApiError && e.status === 404 && !e.code) setRemote(true);
      else setError(errorText(e));
    }
  };
  onMount(() => void load());

  const run = async () => {
    if (!chosen() || !picked().length) return;
    setBusy(true);
    setError('');
    try {
      const applied = picked();
      const rep = await api<Report>('/import/claude', { method: 'POST', json: { from: chosen(), categories: applied, apply: true } });
      setDone(rep.categories.filter((c) => applied.includes(c.id)).reduce((n, c) => n + c.new, 0));
      await load();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const count = (c: Count) =>
    c.found === 0
      ? t('importer.empty')
      : c.id === 'memories'
        ? t('cimport.memCount', { new: c.new, found: c.found, projects: c.projects ?? 0 })
        : c.new > 0
          ? t('importer.count', { new: c.new, found: c.found })
          : t('importer.countNone', { found: c.found });

  return (
    <Show when={!remote()}>
      <section class="set-section">
        <h3>{t('cimport.title')}</h3>
        <p class="field-hint">{t('cimport.intro', { to: to() })}</p>
        <Show when={error()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={18} />
            <span class="banner-text">{error()}</span>
          </div>
        </Show>
        <Show when={sources()} fallback={<p class="muted"><span class="spinner" aria-hidden="true" /> {t('settings.loading')}</p>}>
          {(list) => (
            <Show when={list().length} fallback={<p class="field-hint">{t('cimport.none')}</p>}>
              <div class="importer-sources" role="radiogroup" aria-label={t('cimport.title')}>
                <For each={list()}>
                  {(s) => (
                    <label class="importer-source" classList={{ on: chosen() === s.dir }}>
                      <input type="radio" name="cimport-source" checked={chosen() === s.dir} disabled={busy()} onChange={() => choose(s)} />
                      <span class="grow">
                        <span class="importer-source-kind">{s.default ? t('cimport.claudeCode') : t('cimport.account', { name: s.name })}</span>
                        <code class="mono">{s.dir}</code>
                      </span>
                    </label>
                  )}
                </For>
              </div>
              <Show when={source()}>
                {(s) => (
                  <>
                    <ul class="importer-cats">
                      <For each={s().categories}>
                        {(c) => (
                          <li>
                            <label class="importer-cat" classList={{ off: c.new === 0 }}>
                              <input
                                type="checkbox"
                                checked={picked().includes(c.id)}
                                disabled={c.new === 0 || busy()}
                                onChange={(e) => {
                                  const on = e.currentTarget.checked;
                                  setPicked((l) => (on ? [...l.filter((x) => x !== c.id), c.id] : l.filter((x) => x !== c.id)));
                                }}
                              />
                              <span class="grow">
                                <span>{t(('cimport.cat.' + c.id) as Key)}</span>
                                <span class="field-hint">{t(('cimport.hint.' + c.id) as Key)}</span>
                              </span>
                              <span class="importer-count">{count(c)}</span>
                            </label>
                          </li>
                        )}
                      </For>
                    </ul>
                    <p class="field-hint">{t('cimport.never')}</p>
                    <Show when={done() !== undefined}>
                      <div class="banner success" role="status">
                        <Icon name="check" size={18} />
                        <span class="banner-text">{done() ? t('importer.done', { count: done() ?? 0 }) : t('importer.doneNothing')}</span>
                      </div>
                    </Show>
                    <div class="remote-actions">
                      <button type="button" class="btn primary" disabled={busy() || !picked().length} onClick={() => void run()}>
                        <Show when={busy()} fallback={<Icon name="download" size={15} />}>
                          <span class="spinner" aria-hidden="true" />
                        </Show>
                        {busy() ? t('importer.importing') : t('importer.import')}
                      </button>
                    </div>
                  </>
                )}
              </Show>
            </Show>
          )}
        </Show>
      </section>
    </Show>
  );
}
