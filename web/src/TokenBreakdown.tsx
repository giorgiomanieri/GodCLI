import { For, Show, createResource, createSignal } from 'solid-js';
import { Portal } from 'solid-js/web';

import { api } from '@/api';
import { errorText } from '@/format';
import { t, type Key } from '@/i18n';
import { Modal } from '@/ui';

type Source = { id: string; items: number; tokens: number; reread: number };
type Report = { sources: Source[]; turns: number; input: number; cacheWrite: number; cacheRead: number; output: number };

const fmt = (n: number) => (n >= 1e6 ? (n / 1e6).toFixed(1) + 'M' : n >= 1e3 ? (n / 1e3).toFixed(1) + 'k' : String(n));

/** What a session sent to the model, by source, and the switch that shortens long outputs. */
export function TokenBreakdown(props: { sessionId: string; onClose: () => void }) {
  const [rep] = createResource(() => api<Report>('/sessions/breakdown?provider=claude&id=' + encodeURIComponent(props.sessionId)));
  type Rtk = { enabled: boolean; installed: boolean; version: string; gain?: { total_commands: number; total_saved: number; avg_savings_pct: number } };
  const [rtk, { mutate }] = createResource(() => api<Rtk>('/agents/rtk'));
  const [build, { mutate: setBuild }] = createResource(() => api<{ enabled: boolean }>('/agents/build-check'));
  const [busy, setBusy] = createSignal(false);
  const [err, setErr] = createSignal('');
  const total = () => (rep()?.sources ?? []).reduce((a, s) => a + s.tokens + s.reread, 0) || 1;
  const toggle = async (on: boolean) => {
    setErr('');
    setBusy(true);
    try {
      mutate(await api<Rtk>('/agents/rtk', { method: 'PUT', json: { enabled: on } }));
    } catch (e) {
      setErr(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const toggleBuild = async (on: boolean) => {
    setErr('');
    try {
      setBuild(await api<{ enabled: boolean }>('/agents/build-check', { method: 'PUT', json: { enabled: on } }));
    } catch (e) {
      setErr(errorText(e));
    }
  };
  return (
    <Portal>
      <Modal label={t('saving.title')} class="dialog saving-dialog" onClose={props.onClose}>
        <header class="dialog-head">
          <div>
            <h2>{t('saving.title')}</h2>
            <p class="muted">{t('saving.lead')}</p>
          </div>
        </header>
        <Show when={!rep.error} fallback={<p class="muted">{errorText(rep.error)}</p>}>
          <Show when={rep()} fallback={<p class="muted">…</p>}>
            {(r) => (
              <>
                <table class="saving-table">
                  <thead>
                    <tr>
                      <th>{t('saving.source')}</th>
                      <th>{t('saving.in')}</th>
                      <th>%</th>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={r().sources}>
                      {(s) => (
                        <tr>
                          <td>
                            {t(('saving.src.' + s.id) as Key)} <span class="muted">×{s.items}</span>
                          </td>
                          <td>{fmt(s.tokens)}</td>
                          <td>
                            <span class="saving-bar" style={{ width: Math.round(((s.tokens + s.reread) / total()) * 100) + '%' }} />
                            {Math.round(((s.tokens + s.reread) / total()) * 100)}
                          </td>
                        </tr>
                      )}
                    </For>
                  </tbody>
                </table>
                <p class="muted saving-real">
                  {t('saving.real', { turns: String(r().turns), input: fmt(r().input + r().cacheWrite), cache: fmt(r().cacheRead), output: fmt(r().output) })}
                </p>
              </>
            )}
          </Show>
        </Show>
        <label class="saving-switch">
          <input type="checkbox" checked={!!rtk()?.enabled} disabled={!rtk() || busy()} onChange={(e) => void toggle(e.currentTarget.checked)} />
          <span>
            <strong>{t('saving.rtk')}</strong>
            <br />
            <span class="muted">{busy() ? t('saving.rtkDownloading') : t('saving.rtkHint', { version: rtk()?.version ?? '' })}</span>
            <Show when={rtk()?.gain?.total_commands}>
              <br />
              <span>{t('saving.rtkGain', { n: String(rtk()!.gain!.total_commands), saved: fmt(rtk()!.gain!.total_saved), pct: String(Math.round(rtk()!.gain!.avg_savings_pct)) })}</span>
            </Show>
          </span>
        </label>
        <label class="saving-switch">
          <input type="checkbox" checked={!!build()?.enabled} disabled={!build()} onChange={(e) => void toggleBuild(e.currentTarget.checked)} />
          <span>
            <strong>{t('saving.build')}</strong>
            <br />
            <span class="muted">{t('saving.buildHint')}</span>
          </span>
        </label>
        <Show when={err()}>
          <p class="error">{err()}</p>
        </Show>
        <footer class="dialog-foot">
          <button type="button" class="btn" onClick={props.onClose}>
            {t('common.close')}
          </button>
        </footer>
      </Modal>
    </Portal>
  );
}
