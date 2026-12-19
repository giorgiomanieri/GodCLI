import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { api } from '@/api';
import { ExtrasIcon } from '@/ExtrasIcons';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { openSessionById } from '@/store';
import type { Provider } from '@/types';
import { PanelFrame } from '@/ui';

type TaskState = 'inCorso' | 'inCoda' | 'inPausa';
type Task = { id: string; text: string; state: TaskState };
type Entry = { sessionId: string; name: string; updatedAt: string; tasks: Task[]; waiting: string[]; error?: string; provider: Provider | ''; title: string };
type CodaProject = { path: string; name: string; updatedAt: string; user: string[]; later: Record<string, string[]>; entries: Entry[] };
type WaitingItem = { project: CodaProject; source: string; who: string; item: string };

const STATE_KEY: Record<TaskState, Key> = { inCorso: 'extras.coda.state.inCorso', inCoda: 'extras.coda.state.inCoda', inPausa: 'extras.coda.state.inPausa' };
const REFRESH_MS = 10000;

/**
 * The work queue of the open projects (<project>/.codecli/coda): what waits
 * for the user first, then each session's tasks, which can be paused and
 * resumed (the session is sent "[GodCLI queue] pause|resume <id>").
 */
export function QueuePanel(props: { embedded?: boolean; onClose: () => void }) {
  const [projects, setProjects] = createSignal<CodaProject[]>();
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');
  const [busy, setBusy] = createSignal('');

  const load = async () => {
    try {
      const res = await api<{ projects: CodaProject[] }>('/extras/coda');
      setProjects(res.projects);
      setError('');
    } catch (e) {
      setError(errorText(e));
    }
  };
  onMount(() => void load());
  const timer = setInterval(() => document.visibilityState === 'visible' && void load(), REFRESH_MS);
  onCleanup(() => clearInterval(timer));

  const waiting = (): WaitingItem[] =>
    (projects() ?? []).flatMap((p) => [
      ...p.user.map((item) => ({ project: p, source: 'utente', who: p.name, item })),
      ...p.entries.flatMap((e) => e.waiting.map((item) => ({ project: p, source: e.sessionId, who: e.name || e.title || p.name, item }))),
    ]);

  const hide = async (w: WaitingItem) => {
    try {
      await api('/extras/coda/hide', { method: 'POST', json: { projectPath: w.project.path, source: w.source, item: w.item } });
      await load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const act = async (p: CodaProject, e: Entry, task: Task) => {
    const action = task.state === 'inPausa' ? 'resume' : 'pause';
    setBusy(e.sessionId + task.id);
    try {
      const res = await api<{ message: string }>('/extras/coda/task', {
        method: 'POST',
        json: { projectPath: p.path, sessionId: e.sessionId, taskId: task.id, action },
      });
      setNotice(t('extras.coda.sent', { message: res.message }));
      setError('');
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy('');
    }
  };

  return (
    <PanelFrame embedded={props.embedded} label={t('extras.coda.title')} class="xcoda" onClose={props.onClose}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <ExtrasIcon name="queue" size={18} />
        </span>
        <h2 class="grow">{t('extras.coda.title')}</h2>
        <button type="button" class="icon-btn" onClick={() => void load()} aria-label={t('extras.coda.refresh')} title={t('extras.coda.refresh')}>
          <Icon name="refresh" size={16} />
        </button>
        <Show when={!props.embedded}>
          <button type="button" class="icon-btn" onClick={() => props.onClose()} aria-label={t('extras.coda.close')} title={t('common.closeEsc')}>
            <Icon name="close" size={16} />
          </button>
        </Show>
      </header>
      <div class="xcoda-body">
        <Show when={error()}>
          <div class="banner error" role="alert">
            <Icon name="alert" size={16} />
            <span class="banner-text">{error()}</span>
          </div>
        </Show>
        <Show when={notice()}>
          <div class="banner success" role="status">
            <Icon name="check" size={16} />
            <span class="banner-text">{notice()}</span>
            <button type="button" class="icon-btn sm" onClick={() => setNotice('')} aria-label={t('common.close')}>
              <Icon name="close" size={12} />
            </button>
          </div>
        </Show>
        <Show when={projects()} fallback={<p class="muted">{t('common.loading')}</p>}>
          <Show when={projects()!.length} fallback={<p class="field-hint">{t('extras.coda.empty')}</p>}>
            <Show when={waiting().length}>
              <section class="xcoda-waiting">
                <h3>
                  <Icon name="bell" size={14} /> {t('extras.coda.waiting')} <span class="count">{waiting().length}</span>
                </h3>
                <ul>
                  <For each={waiting()}>
                    {(w) => (
                      <li>
                        <span class="xcoda-who">{w.who}</span>
                        <span class="grow">{w.item}</span>
                        <button type="button" class="icon-btn sm" onClick={() => void hide(w)} aria-label={t('extras.coda.hide')} title={t('extras.coda.hide')}>
                          <Icon name="close" size={12} />
                        </button>
                      </li>
                    )}
                  </For>
                </ul>
              </section>
            </Show>
            <For each={projects()}>
              {(p) => (
                <section class="xcoda-project">
                  <h3 title={p.path}>
                    <Icon name="folder" size={14} /> {p.name}
                    <Show when={p.updatedAt}>
                      <span class="muted xcoda-upd">{t('extras.coda.updated', { time: p.updatedAt })}</span>
                    </Show>
                  </h3>
                  <For each={p.entries}>
                    {(e) => (
                      <div class="xcoda-entry">
                        <div class="xcoda-entry-head">
                          <Show when={e.provider} fallback={<strong>{e.name || e.sessionId}</strong>}>
                            <button type="button" class="link-btn" onClick={() => void openSessionById(e.provider as Provider, e.sessionId)} title={e.title}>
                              {e.name || e.title || e.sessionId}
                            </button>
                          </Show>
                          <Show when={e.updatedAt}>
                            <span class="muted xcoda-upd">{t('extras.coda.updated', { time: e.updatedAt })}</span>
                          </Show>
                        </div>
                        <Show when={e.error}>
                          <p class="field-hint field-error">{t('extras.coda.readError', { error: e.error ?? '' })}</p>
                        </Show>
                        <ul class="xcoda-tasks">
                          <For each={e.tasks}>
                            {(task) => (
                              <li class={'xcoda-task ' + task.state}>
                                <span class="xcoda-state">{t(STATE_KEY[task.state])}</span>
                                <span class="grow">{task.text}</span>
                                <Show when={e.provider}>
                                  <button
                                    type="button"
                                    class="icon-btn sm"
                                    disabled={busy() === e.sessionId + task.id}
                                    onClick={() => void act(p, e, task)}
                                    aria-label={task.state === 'inPausa' ? t('extras.coda.resume') : t('extras.coda.pause')}
                                    title={task.state === 'inPausa' ? t('extras.coda.resume') : t('extras.coda.pause')}
                                  >
                                    <ExtrasIcon name={task.state === 'inPausa' ? 'play' : 'pause'} size={13} />
                                  </button>
                                </Show>
                              </li>
                            )}
                          </For>
                        </ul>
                      </div>
                    )}
                  </For>
                  <Show when={Object.keys(p.later).length}>
                    <details class="xcoda-later">
                      <summary>{t('extras.coda.later')}</summary>
                      <For each={Object.entries(p.later)}>
                        {([who, items]) => (
                          <p>
                            <strong>{who}:</strong> {items.join(' · ')}
                          </p>
                        )}
                      </For>
                    </details>
                  </Show>
                </section>
              )}
            </For>
          </Show>
        </Show>
      </div>
    </PanelFrame>
  );
}
