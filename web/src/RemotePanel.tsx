import { createSignal, For, Match, onCleanup, onMount, Show, Switch } from 'solid-js';

import { closeDialog } from '@/dialogs';
import { t, type Key } from '@/i18n';
import { Icon } from '@/icons';
import { PhonesSection } from '@/PhonesSection';
import { cleanAddress, hasAddress, isTransient, openExternal, remoteApi, remoteError, saveMethod, savedMethod, type RemoteMethod, type TunnelState, type TunnelStatus, unavailableText } from '@/remote';
import { TailscalePanel } from '@/TailscalePanel';
import { CopyLink, PanelFrame } from '@/ui';

const STEPS: { state: TunnelState; key: Key }[] = [
  { state: 'not-installed', key: 'remote.stepInstall' },
  { state: 'signed-out', key: 'remote.stepSignin' },
  { state: 'no-address', key: 'remote.stepAddress' },
];

const METHODS: { id: RemoteMethod; key: Key }[] = [
  { id: 'cloudflare', key: 'tailscale.cloudflare' },
  { id: 'tailscale', key: 'tailscale.tailscale' },
];

/** Cloudflare (an address of the user's own domain) or Tailscale (the user's private network). */
function MethodChoice(props: { value: RemoteMethod; onChange: (m: RemoteMethod) => void }) {
  return (
    <fieldset class="remote-method">
      <legend>{t('tailscale.methodAria')}</legend>
      <div class="seg">
        <For each={METHODS}>
          {(m) => (
            <label class="seg-opt" classList={{ on: props.value === m.id }}>
              <input type="radio" name="remote-method" value={m.id} checked={props.value === m.id} onChange={() => props.onChange(m.id)} />
              <span>{t(m.key)}</span>
            </label>
          )}
        </For>
      </div>
    </fieldset>
  );
}

const STATE_LABEL: Partial<Record<TunnelState, Key>> = { off: 'remote.state.off', connecting: 'remote.state.connecting', on: 'remote.state.on' };

const Spin = (props: { when: boolean; icon: Parameters<typeof Icon>[0]['name'] }) => (
  <Show when={props.when} fallback={<Icon name={props.icon} size={15} />}>
    <span class="spinner" aria-hidden="true" />
  </Show>
);

function InstallStep(props: { status: TunnelStatus; busy: string; onInstall: () => void }) {
  const installing = () => props.status.isInstalling || props.busy === 'install';
  return (
    <div class="remote-step">
      <h3>{t('remote.installTitle')}</h3>
      <p class="dialog-text">{t('remote.installText')}</p>
      <Show when={props.status.hasInstallFailed && !installing()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{t('remote.installFailed')}</span>
        </div>
      </Show>
      <Show
        when={props.status.canInstall}
        fallback={
          <p class="field-hint">
            {t('remote.installManual')}{' '}
            <button type="button" class="link-btn" onClick={() => openExternal('https://github.com/cloudflare/cloudflared/releases/latest')}>
              {t('remote.installManualLink')}
            </button>
          </p>
        }
      >
        <div class="remote-actions">
          <button type="button" class="btn primary" disabled={installing() || !!props.busy} onClick={() => props.onInstall()}>
            <Spin when={installing()} icon="download" />
            {installing() ? t('remote.installing') : t('remote.install')}
          </button>
        </div>
        <Show when={installing()}>
          <p class="field-hint" role="status">
            {t('remote.installingHint')}
          </p>
        </Show>
      </Show>
    </div>
  );
}

function SigninStep(props: { status: TunnelStatus; busy: string; onSignIn: (otherDomain: boolean) => void }) {
  return (
    <div class="remote-step">
      <h3>{t('remote.signinTitle')}</h3>
      <p class="dialog-text">{t('remote.signinText')}</p>
      <Show
        when={props.status.actionUrl}
        fallback={
          <div class="remote-actions">
            <button type="button" class="btn primary" disabled={!!props.busy} onClick={() => props.onSignIn(false)}>
              <Spin when={props.busy === 'signin'} icon="globe" />
              {t('remote.signin')}
            </button>
          </div>
        }
      >
        {(url) => (
          <>
            <div class="remote-actions">
              <button type="button" class="btn primary" ref={(el) => queueMicrotask(() => el.focus())} onClick={() => openExternal(url())}>
                <Icon name="link" size={15} />
                {t('remote.openCloudflare')}
              </button>
            </div>
            <p class="field-hint" role="status">
              <span class="spinner" aria-hidden="true" /> {t('remote.waitingSignin')}
            </p>
            <p class="field-hint">{t('remote.linkHint')}</p>
            <CopyLink value={url()} label={t('remote.copyLink')} />
          </>
        )}
      </Show>
    </div>
  );
}

function AddressStep(props: { busy: string; onCreate: (name: string, onError: (m: string) => void) => void; onOtherDomain: () => void }) {
  const [name, setName] = createSignal('');
  const [fieldError, setFieldError] = createSignal('');
  const submit = (e: SubmitEvent) => {
    e.preventDefault();
    const value = cleanAddress(name());
    if (!value.includes('.')) {
      setFieldError(t('remote.err.invalidName'));
      return;
    }
    setName(value);
    setFieldError('');
    props.onCreate(value, setFieldError);
  };
  return (
    <form class="remote-step" onSubmit={submit} noValidate>
      <h3>{t('remote.addressTitle')}</h3>
      <p class="dialog-text">{t('remote.addressText')}</p>
      <label class="field">
        {t('remote.addressLabel')}
        <input
          class="input mono"
          type="text"
          inputmode="url"
          autocomplete="off"
          autocapitalize="off"
          spellcheck={false}
          placeholder={t('remote.addressPlaceholder')}
          value={name()}
          aria-invalid={!!fieldError()}
          aria-describedby="remote-address-help"
          onInput={(e) => {
            setName(e.currentTarget.value);
            setFieldError('');
          }}
        />
        <span id="remote-address-help" class="field-hint" classList={{ 'field-error': !!fieldError() }} role={fieldError() ? 'alert' : undefined}>
          {fieldError() || t('remote.addressHint')}
        </span>
      </label>
      <div class="remote-actions">
        <button type="submit" class="btn primary" disabled={!!props.busy || !name().trim()}>
          <Spin when={props.busy === 'address'} icon="check" />
          {props.busy === 'address' ? t('remote.creating') : t('remote.createAddress')}
        </button>
        <span class="grow" />
        <button type="button" class="link-btn small" disabled={!!props.busy} onClick={() => props.onOtherDomain()}>
          {t('remote.otherDomain')}
        </button>
      </div>
    </form>
  );
}

function TunnelCard(props: { status: TunnelStatus; busy: string; onToggle: () => void; onRemove: () => void }) {
  const [confirming, setConfirming] = createSignal(false);
  const enabled = () => props.status.state !== 'off';
  const label = () => {
    const key = STATE_LABEL[props.status.state];
    return key ? t(key) : props.status.state;
  };
  return (
    <section class="remote-card" aria-label={t('remote.tunnelTitle')}>
      <div class="remote-host">
        <span class={'state-dot ' + props.status.state} aria-hidden="true" />
        <div class="grow">
          <div class="remote-hostname mono">{props.status.hostname}</div>
          <div class="remote-state">{label()}</div>
        </div>
        <span class="switch-label" id="remote-switch-label">
          {t('remote.toggle')}
        </span>
        <button
          type="button"
          role="switch"
          class="switch"
          aria-checked={enabled()}
          aria-labelledby="remote-switch-label"
          disabled={!!props.busy}
          onClick={() => props.onToggle()}
        >
          <span class="switch-knob" />
        </button>
      </div>
      <p class="field-hint">{enabled() ? t('remote.onHint') : t('remote.offHint')}</p>
      <Show when={props.status.lastError}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{t('remote.lastError', { message: props.status.lastError ?? '' })}</span>
        </div>
      </Show>
      <Show
        when={confirming()}
        fallback={
          <div>
            <button type="button" class="btn ghost sm danger" disabled={!!props.busy} onClick={() => setConfirming(true)}>
              {t('remote.removeAddress')}
            </button>
          </div>
        }
      >
        <div class="remote-confirm" role="group" aria-label={t('remote.removeAddress')}>
          <p>{t('remote.removeConfirm', { host: props.status.hostname ?? '' })}</p>
          <div class="remote-confirm-actions">
            <button type="button" class="btn sm" onClick={() => setConfirming(false)}>
              {t('common.cancel')}
            </button>
            <button type="button" class="btn sm danger" disabled={!!props.busy} ref={(el) => queueMicrotask(() => el.focus())} onClick={() => props.onRemove()}>
              <Show when={props.busy === 'remove'}>
                <span class="spinner" aria-hidden="true" />
              </Show>
              {t('remote.remove')}
            </button>
          </div>
        </div>
      </Show>
    </section>
  );
}

/** "Accesso remoto": the Cloudflare tunnel or Tailscale, step by step, and the paired phones. */
export function RemotePanel(props: { embedded?: boolean }) {
  const [method, setMethod] = createSignal<RemoteMethod>(savedMethod());
  let refreshTailscale: (() => void) | undefined;
  const [status, setStatus] = createSignal<TunnelStatus>();
  const [error, setError] = createSignal('');
  const [missing, setMissing] = createSignal<string | false>(false);
  const [busy, setBusy] = createSignal('');
  const [loading, setLoading] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  let alive = true;

  /** Asks again in 2 s while the state is changing by itself. */
  const schedule = () => {
    clearTimeout(timer);
    if (alive && method() === 'cloudflare' && !missing() && isTransient(status())) timer = setTimeout(() => void load(true), 2000);
  };

  const load = async (quiet = false) => {
    if (!quiet) setLoading(true);
    try {
      setStatus(await remoteApi.tunnel());
      setMissing(false);
      if (!quiet) setError('');
    } catch (e) {
      if (unavailableText(e)) setMissing(unavailableText(e));
      else setError(remoteError(e));
    } finally {
      setLoading(false);
      schedule();
    }
  };

  const act = async (name: string, run: () => Promise<TunnelStatus>, onError: (m: string) => void = setError) => {
    if (busy()) return;
    setBusy(name);
    setError('');
    try {
      setStatus(await run());
    } catch (e) {
      if (unavailableText(e)) setMissing(unavailableText(e));
      onError(remoteError(e));
    } finally {
      setBusy('');
      schedule();
    }
  };

  const choose = (m: RemoteMethod) => {
    setMethod(m);
    saveMethod(m);
    clearTimeout(timer);
    if (m === 'cloudflare') void load(!!status());
  };

  onMount(() => {
    if (method() === 'cloudflare') void load();
  });
  onCleanup(() => {
    alive = false;
    clearTimeout(timer);
  });

  const step = () => {
    const i = STEPS.findIndex((s) => s.state === status()?.state);
    return i < 0 ? STEPS.length : i;
  };

  return (
    <PanelFrame embedded={props.embedded} label={t('remote.title')} class="remote" onClose={closeDialog}>
      <header class="dialog-head">
        <span class="dialog-icon">
          <Icon name="phone" size={18} />
        </span>
        <div class="grow">
          <h2>{t('remote.title')}</h2>
          <p class="muted">{t('remote.subtitle')}</p>
        </div>
        <button type="button" class="icon-btn" onClick={() => (method() === 'cloudflare' ? void load() : refreshTailscale?.())} disabled={loading() || !!busy()} aria-label={t('remote.refresh')} title={t('remote.refresh')}>
          <Icon name="refresh" size={16} />
        </button>
        <Show when={!props.embedded}>
          <button type="button" class="icon-btn" onClick={closeDialog} aria-label={t('common.close')}>
            <Icon name="close" />
          </button>
        </Show>
      </header>
      <div class="dialog-body">
        <MethodChoice value={method()} onChange={choose} />
        <Show when={method() === 'cloudflare'} fallback={<TailscalePanel bindRefresh={(f) => (refreshTailscale = f)} />}>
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
            <Show when={status()} fallback={<Show when={!error()}><p class="muted"><span class="spinner" aria-hidden="true" /> {t('remote.checking')}</p></Show>}>
              {(s) => (
                <>
                  <Show when={step() < STEPS.length}>
                    <ol class="remote-steps" aria-label={t('remote.stepsAria')}>
                      <For each={STEPS}>
                        {(st, i) => (
                          <li classList={{ done: i() < step(), current: i() === step() }} aria-current={i() === step() ? 'step' : undefined}>
                            <span class="remote-step-n">
                              <Show when={i() < step()} fallback={i() + 1}>
                                <Icon name="check" size={12} />
                              </Show>
                            </span>
                            {t(st.key)}
                          </li>
                        )}
                      </For>
                    </ol>
                  </Show>
                  <Switch>
                    <Match when={s().state === 'not-installed'}>
                      <InstallStep status={s()} busy={busy()} onInstall={() => void act('install', remoteApi.install)} />
                    </Match>
                    <Match when={s().state === 'signed-out'}>
                      <SigninStep status={s()} busy={busy()} onSignIn={(other) => void act('signin', () => remoteApi.signIn(other))} />
                    </Match>
                    <Match when={s().state === 'no-address'}>
                      <AddressStep
                        busy={busy()}
                        onCreate={(name, onError) => void act('address', () => remoteApi.createAddress(name), onError)}
                        onOtherDomain={() => void act('signin', () => remoteApi.signIn(true))}
                      />
                    </Match>
                    <Match when={hasAddress(s())}>
                      <TunnelCard
                        status={s()}
                        busy={busy()}
                        onToggle={() => void act('toggle', s().state === 'off' ? remoteApi.enable : remoteApi.disable)}
                        onRemove={() => void act('remove', remoteApi.remove)}
                      />
                    </Match>
                  </Switch>
                  <Show when={hasAddress(s()) && s().hostname} keyed>
                    {(host) => <PhonesSection hostname={host} />}
                  </Show>
                </>
              )}
            </Show>
          </Show>
        </Show>
      </div>
    </PanelFrame>
  );
}