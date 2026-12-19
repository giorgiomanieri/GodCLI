import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';

import { formatDate, relativeTime, t } from '@/i18n';
import { Icon } from '@/icons';
import { QrCode } from '@/QrCode';
import { clock, isMissing, remoteApi, remoteError, toIso, type Pairing, type Phone } from '@/remote';
import { CopyLink } from '@/ui';

function PhoneRow(props: { phone: Phone; busy: boolean; onUnpair: () => Promise<void> }) {
  const [confirming, setConfirming] = createSignal(false);
  const name = () => props.phone.name || t('phones.unnamed');
  const paired = () => toIso(props.phone.createdAt);
  const seen = () => toIso(props.phone.lastSeenAt);
  return (
    <li class="phone-row">
      <div class="phone-main">
        <Icon name="phone" size={18} />
        <div class="grow">
          <strong class="phone-name">{name()}</strong>
          <span class="phone-meta">
            <Show when={paired()}>{t('phones.pairedOn', { date: formatDate(paired(), { dateStyle: 'medium' }) })} · </Show>
            {seen() ? t('phones.lastSeen', { when: relativeTime(seen()) }) : t('phones.neverSeen')}
          </span>
        </div>
        <span class="chip phone-notify" classList={{ off: !props.phone.hasNotifications }}>
          <Icon name="bell" size={12} />
          {props.phone.hasNotifications ? t('phones.notifyOn') : t('phones.notifyOff')}
        </span>
        <Show when={!confirming()}>
          <button type="button" class="btn ghost sm danger" disabled={props.busy} onClick={() => setConfirming(true)} aria-label={t('phones.disconnectOf', { name: name() })}>
            {t('phones.disconnect')}
          </button>
        </Show>
      </div>
      <Show when={confirming()}>
        <div class="remote-confirm" role="group" aria-label={t('phones.disconnect')}>
          <p>{t('phones.disconnectConfirm', { name: name() })}</p>
          <div class="remote-confirm-actions">
            <button type="button" class="btn sm" onClick={() => setConfirming(false)}>
              {t('common.cancel')}
            </button>
            <button type="button" class="btn sm danger" disabled={props.busy} ref={(el) => queueMicrotask(() => el.focus())} onClick={() => void props.onUnpair().then(() => setConfirming(false))}>
              <Show when={props.busy}>
                <span class="spinner" aria-hidden="true" />
              </Show>
              {t('phones.disconnect')}
            </button>
          </div>
        </div>
      </Show>
    </li>
  );
}

/** "Telefoni": pair one with a QR code, see the paired ones, test notifications. pair makes the code (Cloudflare's address by default). */
export function PhonesSection(props: { hostname: string; pair?: () => Promise<Pairing> }) {
  const [phones, setPhones] = createSignal<Phone[]>();
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');
  const [pairing, setPairing] = createSignal<Pairing>();
  const [now, setNow] = createSignal(Date.now());
  const [busy, setBusy] = createSignal('');

  const loadPhones = async (quiet = false) => {
    try {
      const list = await remoteApi.phones();
      const before = phones();
      const added = before && list.find((p) => !before.some((b) => b.id === p.id));
      setPhones(list);
      if (!quiet) setError('');
      if (added && pairing()) {
        setPairing(undefined);
        setNotice(t('phones.paired', { name: added.name || t('phones.unnamed') }));
      }
    } catch (e) {
      if (!quiet || isMissing(e)) setError(remoteError(e));
    }
  };

  let ticks = 0;
  const timer = setInterval(() => {
    setNow(Date.now());
    const p = pairing();
    // While a code is on screen, look for the phone that uses it.
    if (p && Date.now() < p.expiresAt && ++ticks % 3 === 0) void loadPhones(true);
  }, 1000);
  onCleanup(() => clearInterval(timer));
  onMount(() => void loadPhones());

  const run = async (name: string, fn: () => Promise<void>) => {
    if (busy()) return;
    setBusy(name);
    setError('');
    setNotice('');
    try {
      await fn();
    } catch (e) {
      setError(remoteError(e));
    } finally {
      setBusy('');
    }
  };

  const pair = () => run('pair', async () => {
      setPairing(await (props.pair ?? remoteApi.pair)());
    });
  const unpair = (id: string) => run('unpair:' + id, async () => {
      setPhones(await remoteApi.unpair(id));
    });
  const test = () =>
    run('test', async () => {
      const sent = await remoteApi.test();
      setNotice(sent ? t('phones.testSent', { count: sent }) : t('phones.testNone'));
    });

  const left = () => {
    const p = pairing();
    return p ? Math.max(0, Math.ceil((p.expiresAt - now()) / 1000)) : 0;
  };

  return (
    <section class="remote-section" aria-labelledby="phones-title">
      <div class="remote-section-head">
        <h3 id="phones-title">{t('phones.title')}</h3>
        <Show when={!pairing()}>
          <button type="button" class="btn primary sm" disabled={!!busy()} onClick={() => void pair()}>
            <Show when={busy() === 'pair'} fallback={<Icon name="plus" size={14} />}>
              <span class="spinner" aria-hidden="true" />
            </Show>
            {t('phones.pair')}
          </button>
        </Show>
      </div>

      <Show when={error()}>
        <div class="banner error" role="alert">
          <Icon name="alert" size={18} />
          <span class="banner-text">{error()}</span>
        </div>
      </Show>

      <Show when={pairing()} keyed>
        {(p) => (
          <div class="pairing">
            <div class="pairing-code">
              <Show
                when={left() > 0}
                fallback={
                  <div class="qr-expired" role="status">
                    <Icon name="refresh" size={22} />
                    <span>{t('phones.expired')}</span>
                  </div>
                }
              >
                <QrCode value={p.uri} label={t('phones.qrAlt', { host: props.hostname })} />
              </Show>
              <div class="pairing-timer">
                <Show when={left() > 0}>
                  <span role="timer" aria-label={t('phones.expiresIn', { time: clock(left()) })}>
                    {t('phones.expiresIn', { time: clock(left()) })}
                  </span>
                </Show>
                <button type="button" class="btn sm" classList={{ primary: left() === 0 }} disabled={!!busy()} onClick={() => void pair()}>
                  <Show when={busy() === 'pair'} fallback={<Icon name="refresh" size={14} />}>
                    <span class="spinner" aria-hidden="true" />
                  </Show>
                  {t('phones.newCode')}
                </button>
              </div>
            </div>
            <div class="pairing-help">
              <ol class="pairing-steps">
                <li>{t('phones.step1')}</li>
                <li>{t('phones.step2')}</li>
                <li>{t('phones.step3')}</li>
              </ol>
              <p class="field-hint">{t('phones.linkHint')}</p>
              <CopyLink value={p.uri} label={t('phones.copyLink')} />
              <button type="button" class="btn ghost sm pairing-close" onClick={() => setPairing(undefined)}>
                {t('common.hide')}
              </button>
            </div>
          </div>
        )}
      </Show>

      <p class="remote-note" role="status">
        {notice()}
      </p>

      <Show when={phones()} fallback={<Show when={!error()}><p class="muted"><span class="spinner" aria-hidden="true" /> {t('common.loading')}</p></Show>}>
        {(list) => (
          <Show when={list().length} fallback={<p class="muted">{t('phones.none')}</p>}>
            <ul class="phone-list" aria-label={t('phones.listAria')}>
              <For each={list()}>{(ph) => <PhoneRow phone={ph} busy={busy() === 'unpair:' + ph.id} onUnpair={() => unpair(ph.id)} />}</For>
            </ul>
            <div>
              <button type="button" class="btn sm" disabled={!!busy()} onClick={() => void test()}>
                <Show when={busy() === 'test'} fallback={<Icon name="bell" size={14} />}>
                  <span class="spinner" aria-hidden="true" />
                </Show>
                {t('phones.test')}
              </button>
            </div>
          </Show>
        )}
      </Show>
    </section>
  );
}