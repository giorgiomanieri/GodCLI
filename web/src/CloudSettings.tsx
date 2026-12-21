import { createSignal, For, onMount, Show } from 'solid-js';

import { loadProjects } from '@/catalog';
import { canReveal } from '@/FileTree';
import { pickFolder } from '@/folders';
import { ago, errorText, folderName } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { loadShare, setAssetsAlways, setCloudRoot, setProjectShared, setShareAll, setShareGlobal, shareOverview, syncProject } from '@/share';

/**
 * The Cloud section of the settings: the cloud folder whose projects keep their conversations
 * inside them (so another GodCLI with the same folder sees them), and the projects that do.
 */
export function CloudSettings() {
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal('');
  onMount(() => void loadShare());
  const o = shareOverview;
  const run = async (id: string, f: () => Promise<unknown>) => {
    setError('');
    setBusy(id);
    try {
      await f();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy('');
    }
  };
  const choose = (root: string) => run('root', async () => (await setCloudRoot(root), await loadProjects()));
  const other = () =>
    run('root', async () => {
      const p = await pickFolder(o()?.cloudRoot || o()?.clouds[0]?.path || '');
      if (p) await setCloudRoot(p);
    });
  return (
    <>
      <section class="set-section">
        <h3>{t('share.rootTitle')}</h3>
        <p class="muted">{t('share.rootHint')}</p>
        <div class="share-roots" role="radiogroup" aria-label={t('share.rootTitle')}>
          <button type="button" role="radio" class="np-card" classList={{ last: !o()?.cloudRoot }} aria-checked={!o()?.cloudRoot} onClick={() => void choose('')} disabled={!!busy()}>
            <Icon name="close" size={18} />
            <span class="np-card-text">
              <strong>{t('share.none')}</strong>
              <small>{t('share.noneHint')}</small>
            </span>
          </button>
          <For each={o()?.clouds ?? []}>
            {(c) => (
              <button type="button" role="radio" class="np-card cloud" classList={{ last: o()?.cloudRoot === c.path }} aria-checked={o()?.cloudRoot === c.path} onClick={() => void choose(c.path)} disabled={!!busy()} title={c.path}>
                <Icon name="cloud" size={18} />
                <span class="np-card-text">
                  <strong>{c.name}</strong>
                  <small class="mono">{c.path}</small>
                </span>
              </button>
            )}
          </For>
          <Show when={o()?.cloudRoot && !o()?.clouds.some((c) => c.path === o()?.cloudRoot)}>
            <button type="button" role="radio" class="np-card cloud last" aria-checked="true" title={o()?.cloudRoot}>
              <Icon name="folder" size={18} />
              <span class="np-card-text">
                <strong>{folderName(o()?.cloudRoot ?? '')}</strong>
                <small class="mono">{o()?.cloudRoot}</small>
              </span>
            </button>
          </Show>
        </div>
        <Show when={canReveal()}>
          <button type="button" class="btn" onClick={() => void other()} disabled={!!busy()}>
            <Icon name="folder" size={15} /> {t('share.otherFolder')}
          </button>
        </Show>
        <Show when={!o()?.clouds.length}>
          <p class="muted">{t('share.noClouds')}</p>
        </Show>
      </section>
      <section class="set-section">
        <h3>{t('share.allTitle')}</h3>
        <label class="set-check">
          <input
            type="checkbox"
            checked={!!o()?.shareAll}
            disabled={!!busy()}
            onChange={(e) => {
              const on = e.currentTarget.checked;
              void run('all', async () => (await setShareAll(on), await loadProjects()));
            }}
          />
          <span>
            <strong>{t('share.all')}</strong>
            <small class="muted">{t('share.allHint')}</small>
          </span>
        </label>
      </section>
      <section class="set-section">
        <h3>{t('share.globalTitle')}</h3>
        <label class="set-check">
          <input
            type="checkbox"
            checked={!!o()?.shareGlobal}
            disabled={!!busy() || !o()?.cloudRoot}
            onChange={(e) => {
              const on = e.currentTarget.checked;
              void run('global', () => setShareGlobal(on));
            }}
          />
          <span>
            <strong>{t('share.global')}</strong>
            <small class="muted">{o()?.cloudRoot ? t('share.globalHint') : t('share.globalNeedsRoot')}</small>
          </span>
        </label>
      </section>
      <section class="set-section">
        <h3>{t('share.projectsTitle')}</h3>
        <p class="muted">{t('share.projectsHint')}</p>
        <Show when={o()?.projects.length} fallback={<p class="muted">{t('share.noProjects')}</p>}>
          <ul class="share-list">
            <For each={o()?.projects}>
              {(p) => (
                <li class="share-row">
                  <Icon name="cloud" size={16} />
                  <span class="grow share-main">
                    <strong>{folderName(p.path)}</strong>
                    <small class="mono" title={p.path}>{p.path}</small>
                    <small>
                      {t('share.count', { count: p.count })}
                      <Show when={p.last}>{(r) => <> · {t('share.lastSync', { when: ago(r().at) })}</>}</Show>
                      <Show when={p.last && p.last.conflicts > 0}> · {t('share.conflicts', { count: p.last?.conflicts ?? 0 })}</Show>
                      <Show when={p.last?.errors?.length}> · <span class="error-text">{t('share.errors')}</span></Show>
                    </small>
                    <label class="set-check share-assets">
                      <input
                        type="checkbox"
                        checked={!!p.assetsAlways}
                        disabled={!!busy()}
                        onChange={(e) => {
                          const on = e.currentTarget.checked;
                          void run('assets:' + p.path, () => setAssetsAlways(p.path, on));
                        }}
                      />
                      <span>
                        <strong>{t('share.assetsAlways')}</strong>
                        <small class="muted">{t('share.assetsAlwaysHint')}</small>
                      </span>
                    </label>
                  </span>
                  <button type="button" class="btn sm" disabled={!!busy()} onClick={() => void run('sync:' + p.path, () => syncProject(p.path))}>
                    <Show when={busy() === 'sync:' + p.path} fallback={<Icon name="refresh" size={14} />}>
                      <span class="spinner" aria-hidden="true" />
                    </Show>{' '}
                    {t('share.syncNow')}
                  </button>
                  <button type="button" class="btn sm" disabled={!!busy()} onClick={() => void run('off:' + p.path, () => setProjectShared(p.path, false))}>
                    {t('share.stop')}
                  </button>
                </li>
              )}
            </For>
          </ul>
        </Show>
        <Show when={error()}>
          <p class="menu-note error" role="alert">{error()}</p>
        </Show>
      </section>
      <section class="set-section">
        <h3>{t('share.howTitle')}</h3>
        <p class="muted">{t('share.how')}</p>
        <p class="muted">{t('share.memory')}</p>
      </section>
    </>
  );
}
