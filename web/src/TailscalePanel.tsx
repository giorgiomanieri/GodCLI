import { createSignal, For, Match, onCleanup, onMount, Show, Switch } from 'solid-js';

import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { PhonesSection } from '@/PhonesSection';
import { isTailscaleTransient, openExternal, remoteError, tailscaleApi, type TailscaleState, type TailscaleStatus, unavailableText } from '@/remote';
import { CopyLink } from '@/ui';

const DNS_PAGE = 'https://login.tailscale.com/admin/dns';

const STEPS: Key[] = ['tailscale.stepInstall', 'tailscale.stepConnect', 'tailscale.stepShare'];

/** The step each state waits on; on is past the last one. */
const STEP: Record<TailscaleState, number> = {
  'not-installed': 0,
  'not-running': 1,
  'signed-out': 1,
  'needs-approval': 1,
  stopped: 1,
  starting: 1,
  'no-https': 2,
  off: 2,
  on: 3,
};

const Spin = (props: { when: boolean; icon: Parameters<typeof Icon>[0]['name'] }) => (
  <Show when={props.when} fallback={<Icon name={props.icon} size={15} />}>
    <span class="spinner" aria-hidden="true" />
  </Show>
);

/** A notice with, when there is one, the page that solves it. */
function Notice(props: { text: string; action?: string; url?: string; waiting?: boolean }) {
  return (
    <div class="ts-notice">
      <div class="banner attention" role="status">
        <Icon name="alert" size={18} />
        <span class="banner-text">{props.text}</span>
      </div>
      <Show when={props.url && props.action}>
        <div class="remote-actions">
          <button type="button" class="btn primary" onClick={() => openExternal(props.url ?? '')}>
            <Icon name="link" size={15} />
            {props.action}
          </button>
        </div>
      </Show>
      <Show when={props.waiting}>
        <p class="field-hint" role="status">
          <span class="spinner" aria-hidden="true" /> {t('tailscale.waiting')}
        </p>
      </Show>
    </div>
  );
}

function Details(props: { status: TailscaleStatus }) {
  return (
    <dl class="ts-details">
      <Show when={props.status.machine}>
        <dt>{t('tailscale.machine')}</dt>
        <dd class="mono">{props.status.machine}</dd>
      </Show>
      <Show when={props.status.tailnet}>
        <dt>{t('tailscale.tailnet')}</dt>
        <dd class="mono">{props.status.tailnet}</dd>
      </Show>
      <Show when={props.status.ips?.length}>
        <dt>{t('tailscale.ips')}</dt>
        <dd class="mono">
          <For each={props.status.ips}>{(ip) => <span class="ts-ip">{ip}</span>}</For>
        </dd>
      </Show>
    </dl>
  );
}

function ShareCard(props: { status: TailscaleStatus; busy: string; onEnable: () => void; onDisable: () => void }) {
  const [confirming, setConfirming] = createSignal(false);
  const on = () => props.status.state === 'on';
  return (
    <section class="remote-card" aria-label={t('tailscale.stepShare')}>
      <div class="remote-host">
        <span class={'state-dot ' + (on() ? 'on' : props.busy === 'enable' ? 'connecting' : 'off')} aria-hidden="true" />
        <div class="grow">
          <div class="remote-hostname mono">{props.status.hostname}</div>
          <div class="remote-state">{on() ? t('tailscale.stateOn') : t('tailscale.stateOff')}</div>
        </div>
      </div>
      <Details status={props.status} />
      <Show
        when={on()}
        fallback={
          <>
            <p class="field-hint">{t('tailscale.shareText')}</p>
            <Show when={props.status.portBusy}>
              <div class="banner attention" role="alert">
                <Icon name="alert" size={18} />
                <span class="banner-text">{t('tailscale.portBusy')}</span>
              </div>
            </Show>
            <Show when={props.status.actionUrl}>{(url) => <Notice text={t('tailscale.consent')} action={t('tailscale.openConsent')} url={url()} />}</Show>
            <div class="remote-actions">
              <button type="button" class="btn primary" disabled={!!props.busy || props.status.portBusy} onClick={() => props.onEnable()}>
                <Spin when={props.busy === 'enable'} icon="globe" />
                {props.busy === 'enable' ? t('tailscale.sharing') : t('tailscale.share')}
              </button>
            </div>
          </>
        }
      >
        <div class="field">
          <span>{t('tailscale.address')}</span>
          <CopyLink value={props.status.url ?? ''} label={t('tailscale.copyAddress')} />
        </div>
        <p class="field-hint">{t('tailscale.onHint')}</p>
        <Show
          when={confirming()}
          fallback={
            <div>
              <button type="button" class="btn ghost sm danger" disabled={!!props.busy} onClick={() => setConfirming(true)}>
                {t('tailscale.stop')}
              </button>
            </div>
          }
        >
          <div class="remote-confirm" role="group" aria-label={t('tailscale.stop')}>
            <p>{t('tailscale.stopConfirm')}</p>
            <div class="remote-confirm-actions">
              <button type="button" class="btn sm" onClick={() => setConfirming(false)}>
                {t('common.cancel')}
              </button>
              <button
                type="button"
                class="btn sm danger"
                disabled={!!props.busy}
                ref={(el) => queueMicrotask(() => el.focus())}
                onClick={() => {
                  setConfirming(false);
                  props.onDisable();
                }}
              >
                <Show when={props.busy === 'disable'}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                {t('tailscale.stop')}
              </button>
            </div>
          </div>
        </Show>
      </Show>
    </section>
  );
}

/** Remote access through Tailscale: the steps to a tailnet-only address, and the phones paired with it. */
export function TailscalePanel(props: { bindRefresh?: (refresh: () => void) => void }) {
  const [status, setStatus] = createSignal<TailscaleStatus>();
  const [error, setError] = createSignal('');
  const [missing, setMissing] = createSignal<string | false>(false);
  const [busy, setBusy] = createSignal('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  let alive = true;

  const schedule = () => {
    clearTimeout(timer);
    if (alive && !missing() && isTailscaleTransient(status())) timer = setTimeout(() => void load(true), 3000);
  };

  const load = async (quiet = false) => {
    try {
      setStatus(await tailscaleApi.status());
      setMissing(false);
      if (!quiet) setError('');
    } catch (e) {
      if (unavailableText(e)) setMissing(unavailableText(e));
      else if (!quiet) setError(remoteError(e));
    } finally {
      schedule();
    }
  };

  const act = async (name: string, run: () => Promise<TailscaleStatus>) => {
    if (busy()) return;
    setBusy(name);
    setError('');
    try {
      setStatus(await run());
    } catch (e) {
      if (unavailableText(e)) setMissing(unavailableText(e));
      setError(remoteError(e));
      void load(true);
    } finally {
      setBusy('');
      schedule();
    }
  };

  props.bindRefresh?.(() => void load());
  onMount(() => void load());
  onCleanup(() => {
    alive = false;
    clearTimeout(timer);
  });

  const step = () => {
    const s = status();
    return s ? (STEP[s.state] ?? 0) : 0;
  };

  return (
    <div class="ts-panel">
      <p class="dialog-text">{t('tailscale.intro')}</p>
      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>
      <Show
        when={!missing()}
        fallback={
          <div class="banner attention" role="status">
            <Icon name="alert" size={18} />
            <span class="banner-text">{missing() || ''}</span>
          </div>
        }
      >
        <Show
          when={status()}
          fallback={
            <Show when={!error()}>
              <p class="muted">
                <span class="spinner" aria-hidden="true" /> {t('remote.checking')}
              </p>
            </Show>
          }
        >
          {(s) => (
            <>
              <Show when={step() < STEPS.length}>
                <ol class="remote-steps" aria-label={t('remote.stepsAria')}>
                  <For each={STEPS}>
                    {(key, i) => (
                      <li
                        classList={{
                          done: i() < step(),
                          current: i() === step(),
                        }}
                        aria-current={i() === step() ? 'step' : undefined}
                      >
                        <span class="remote-step-n">
                          <Show when={i() < step()} fallback={i() + 1}>
                            <Icon name="check" size={12} />
                          </Show>
                        </span>
                        {t(key)}
                      </li>
                    )}
                  </For>
                </ol>
              </Show>
              <Switch>
                <Match when={s().state === 'not-installed'}>
                  <div class="remote-step">
                    <h3>{t('tailscale.notInstalled')}</h3>
                    <p class="dialog-text">{t('tailscale.notInstalledText')}</p>
                    <div class="remote-actions">
                      <button type="button" class="btn primary" onClick={() => openExternal(s().downloadUrl)}>
                        <Icon name="download" size={15} />
                        {t('tailscale.download')}
                      </button>
                    </div>
                  </div>
                </Match>
                <Match when={s().state === 'not-running'}>
                  <Notice text={t('tailscale.notRunning')} waiting />
                </Match>
                <Match when={s().state === 'signed-out'}>
                  <Notice text={t('tailscale.signedOut')} action={t('tailscale.openSignin')} url={s().actionUrl} waiting />
                </Match>
                <Match when={s().state === 'needs-approval'}>
                  <Notice text={t('tailscale.needsApproval')} action={t('tailscale.openConsole')} url={s().actionUrl} waiting />
                </Match>
                <Match when={s().state === 'stopped'}>
                  <Notice text={t('tailscale.stopped')} waiting />
                </Match>
                <Match when={s().state === 'starting'}>
                  <p class="muted" role="status">
                    <span class="spinner" aria-hidden="true" /> {t('tailscale.starting')}
                  </p>
                </Match>
                <Match when={s().state === 'no-https'}>
                  <Notice text={t('tailscale.noHttps')} action={t('tailscale.openDns')} url={DNS_PAGE} />
                  <Details status={s()} />
                </Match>
                <Match when={s().state === 'off' || s().state === 'on'}>
                  <ShareCard status={s()} busy={busy()} onEnable={() => void act('enable', tailscaleApi.enable)} onDisable={() => void act('disable', tailscaleApi.disable)} />
                </Match>
              </Switch>
              <Show when={s().lastError}>
                <div class="banner error" role="alert">
                  <Icon name="alert" size={18} />
                  <span class="banner-text">{t('tailscale.lastError', { message: s().lastError ?? '' })}</span>
                </div>
              </Show>
              <Show when={s().state === 'on' && s().hostname} keyed>
                {(host) => <PhonesSection hostname={host} pair={tailscaleApi.pair} />}
              </Show>
            </>
          )}
        </Show>
      </Show>
    </div>
  );
}
