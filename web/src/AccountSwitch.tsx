import { createSignal, For, Show } from 'solid-js';

import { agentCfg, type Account } from '@/agentcfg';
import { ApiError } from '@/api';
import { openAgents } from '@/dialogs';
import { errorText } from '@/format';
import { t } from '@/i18n';
import { Icon } from '@/icons';
import { usePopover } from '@/popover';
import { providerLabel, type Provider, type Session } from '@/types';

type AccountProvider = 'claude' | 'codex';
const ACCOUNT_PROVIDERS: AccountProvider[] = ['claude', 'codex'];
const hasAccounts = (p: Provider): p is AccountProvider => p === 'claude' || p === 'codex';

/** The marks of the two agents with accounts, drawn small in the sidebar's foot and menus. */
export function AgentMark(props: { provider: AccountProvider; size?: number }) {
  const s = () => props.size ?? 17;
  return props.provider === 'claude' ? (
    <svg class="agent-mark" width={s()} height={s()} viewBox="0 0 512 509.64" aria-hidden="true">
      <path fill="#D77655" d="M115.612 0h280.775C459.974 0 512 52.026 512 115.612v278.415c0 63.587-52.026 115.612-115.613 115.612H115.612C52.026 509.639 0 457.614 0 394.027V115.612C0 52.026 52.026 0 115.612 0z" />
      <path
        fill="#FCF2EE"
        d="M142.27 316.619l73.655-41.326 1.238-3.589-1.238-1.996-3.589-.001-12.31-.759-42.084-1.138-36.498-1.516-35.361-1.896-8.897-1.895-8.34-10.995.859-5.484 7.482-5.03 10.717.935 23.683 1.617 35.537 2.452 25.782 1.517 38.193 3.968h6.064l.86-2.451-2.073-1.517-1.618-1.517-36.776-24.922-39.81-26.338-20.852-15.166-11.273-7.683-5.687-7.204-2.451-15.721 10.237-11.273 13.75.935 3.513.936 13.928 10.716 29.749 23.027 38.848 28.612 5.687 4.727 2.275-1.617.278-1.138-2.553-4.271-21.13-38.193-22.546-38.848-10.035-16.101-2.654-9.655c-.935-3.968-1.617-7.304-1.617-11.374l11.652-15.823 6.445-2.073 15.545 2.073 6.547 5.687 9.655 22.092 15.646 34.78 24.265 47.291 7.103 14.028 3.791 12.992 1.416 3.968 2.449-.001v-2.275l1.997-26.641 3.69-32.707 3.589-42.084 1.239-11.854 5.863-14.206 11.652-7.683 9.099 4.348 7.482 10.716-1.036 6.926-4.449 28.915-8.72 45.294-5.687 30.331h3.313l3.792-3.791 15.342-20.372 25.782-32.227 11.374-12.789 13.27-14.129 8.517-6.724 16.1-.001 11.854 17.617-5.307 18.199-16.581 21.029-13.75 17.819-19.716 26.54-12.309 21.231 1.138 1.694 2.932-.278 44.536-9.479 24.062-4.347 28.714-4.928 12.992 6.066 1.416 6.167-5.106 12.613-30.71 7.583-36.018 7.204-53.636 12.689-.657.48.758.935 24.164 2.275 10.337.556h25.301l47.114 3.514 12.309 8.139 7.381 9.959-1.238 7.583-18.957 9.655-25.579-6.066-59.702-14.205-20.474-5.106-2.83-.001v1.694l17.061 16.682 31.266 28.233 39.152 36.397 1.997 8.999-5.03 7.102-5.307-.758-34.401-25.883-13.27-11.651-30.053-25.302-1.996-.001v2.654l6.926 10.136 36.574 54.975 1.895 16.859-2.653 5.485-9.479 3.311-10.414-1.895-21.408-30.054-22.092-33.844-17.819-30.331-2.173 1.238-10.515 113.261-4.929 5.788-11.374 4.348-9.478-7.204-5.03-11.652 5.03-23.027 6.066-30.052 4.928-23.886 4.449-29.674 2.654-9.858-.177-.657-2.173.278-22.37 30.71-34.021 45.977-26.919 28.815-6.445 2.553-11.173-5.789 1.037-10.337 6.243-9.2 37.257-47.392 22.47-29.371 14.508-16.961-.101-2.451h-.859l-98.954 64.251-17.618 2.275-7.583-7.103.936-11.652 3.589-3.791 29.749-20.474-.101.102.024.101z"
      />
    </svg>
  ) : (
    <svg class="agent-mark" width={s()} height={s()} viewBox="100 100 520 520" aria-hidden="true">
      <path
        fill="currentColor"
        d="M304.246 294.611V249.028C304.246 245.189 305.687 242.309 309.044 240.392L400.692 187.612C413.167 180.415 428.042 177.058 443.394 177.058C500.971 177.058 537.44 221.682 537.44 269.182C537.44 272.54 537.44 276.379 536.959 280.218L441.954 224.558C436.197 221.201 430.437 221.201 424.68 224.558L304.246 294.611ZM518.245 472.145V363.224C518.245 356.505 515.364 351.707 509.608 348.349L389.174 278.296L428.519 255.743C431.877 253.826 434.757 253.826 438.115 255.743L529.762 308.523C556.154 323.879 573.905 356.505 573.905 388.171C573.905 424.636 552.315 458.225 518.245 472.141V472.145ZM275.937 376.182L236.592 353.152C233.235 351.235 231.794 348.354 231.794 344.515V238.956C231.794 187.617 271.139 148.749 324.4 148.749C344.555 148.749 363.264 155.468 379.102 167.463L284.578 222.164C278.822 225.521 275.942 230.319 275.942 237.039V376.186L275.937 376.182ZM360.626 425.122L304.246 393.455V326.283L360.626 294.616L417.002 326.283V393.455L360.626 425.122ZM396.852 570.989C376.698 570.989 357.989 564.27 342.151 552.276L436.674 497.574C442.431 494.217 445.311 489.419 445.311 482.699V343.552L485.138 366.582C488.495 368.499 489.936 371.379 489.936 375.219V480.778C489.936 532.117 450.109 570.985 396.852 570.985V570.989ZM283.134 463.99L191.486 411.211C165.094 395.854 147.343 363.229 147.343 331.562C147.343 294.616 169.415 261.509 203.48 247.593V356.991C203.48 363.71 206.361 368.508 212.117 371.866L332.074 441.437L292.729 463.99C289.372 465.907 286.491 465.907 283.134 463.99ZM277.859 542.68C223.639 542.68 183.813 501.895 183.813 451.514C183.813 447.675 184.294 443.836 184.771 439.997L279.295 494.698C285.051 498.056 290.812 498.056 296.568 494.698L417.002 425.127V470.71C417.002 474.549 415.562 477.429 412.204 479.346L320.557 532.126C308.081 539.323 293.206 542.68 277.854 542.68H277.859ZM396.852 599.776C454.911 599.776 503.37 558.513 514.41 503.812C568.149 489.896 602.696 439.515 602.696 388.176C602.696 354.587 588.303 321.962 562.392 298.45C564.791 288.373 566.231 278.296 566.231 268.224C566.231 199.611 510.571 148.267 446.274 148.267C433.322 148.267 420.846 150.184 408.37 154.505C386.775 133.392 357.026 119.958 324.4 119.958C266.342 119.958 217.883 161.22 206.843 215.921C153.104 229.837 118.557 280.218 118.557 331.557C118.557 365.146 132.95 397.771 158.861 421.283C156.462 431.36 155.022 441.437 155.022 451.51C155.022 520.123 210.682 571.466 274.978 571.466C287.931 571.466 300.407 569.549 312.883 565.228C334.473 586.341 364.222 599.776 396.852 599.776Z"
      />
    </svg>
  );
}

/** What a menu row says about an account: its e-mail, else its name. */
const accountLabel = (a: Account) => a.email || (a.default ? t('agentcfg.acc.default') : a.name);
const accountDetail = (a: Account) =>
  a.signedIn ? [a.default && a.email ? t('agentcfg.acc.default') : !a.default && a.email ? a.name : '', a.plan, a.organization].filter(Boolean).join(' · ') : t('agentcfg.switch.signedOut');

// The accounts of each agent, shared by the foot's menus and the session menu.
const lists: Record<AccountProvider, ReturnType<typeof createSignal<Account[]>>> = {
  claude: createSignal<Account[]>([]),
  codex: createSignal<Account[]>([]),
};
async function refresh(p: AccountProvider) {
  const r = await agentCfg.accounts(p);
  lists[p][1](r.accounts);
}

function AccountRows(props: { accounts: Account[]; current: string; busy: boolean; onPick: (a: Account) => void }) {
  return (
    <For each={props.accounts}>
      {(a) => (
        <button
          type="button"
          role="menuitemradio"
          data-item
          class="menu-item account-item"
          aria-checked={a.name === props.current}
          disabled={props.busy || (!a.signedIn && a.name !== props.current)}
          onClick={() => props.onPick(a)}
        >
          <Icon name="check" size={14} class="menu-check" />
          <span class="grow account-text">
            <span class="account-name">{accountLabel(a)}</span>
            <Show when={accountDetail(a)}>{(d) => <span class="account-detail">{d()}</span>}</Show>
          </span>
        </button>
      )}
    </For>
  );
}

/** One agent's button in the sidebar's foot: its mark, and a menu to change the account new sessions start with. */
function AccountMenu(props: { provider: AccountProvider }) {
  const pop = usePopover();
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const accounts = () => lists[props.provider][0]();
  const active = () => accounts().find((a) => a.active);
  const name = () => providerLabel[props.provider];
  const title = () => t('agentcfg.switch.title', { agent: name(), who: active() ? accountLabel(active()!) : '…' });
  void refresh(props.provider).catch(() => {});

  const toggle = () => {
    setError('');
    if (!pop.open()) void refresh(props.provider).catch((e: unknown) => setError(errorText(e)));
    pop.toggle();
  };
  const pick = async (a: Account) => {
    if (a.active) return pop.close();
    setBusy(true);
    setError('');
    try {
      const r = await agentCfg.setActive(props.provider, a.name);
      lists[props.provider][1](r.accounts);
      pop.close();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="menu-anchor" ref={pop.root}>
      <button type="button" class="icon-btn account-btn" ref={pop.trigger} aria-haspopup="menu" aria-expanded={pop.open()} onClick={toggle} aria-label={title()} title={title()}>
        <AgentMark provider={props.provider} />
      </button>
      <Show when={pop.open()}>
        <div class="menu account-menu" role="menu" aria-label={title()} onKeyDown={pop.onKeyDown}>
          <p class="menu-title">{t('agentcfg.switch.newSessions', { agent: name() })}</p>
          <AccountRows accounts={accounts()} current={active()?.name ?? ''} busy={busy()} onPick={(a) => void pick(a)} />
          <Show when={error()}>
            <p class="menu-error" role="alert">{error()}</p>
          </Show>
          <div class="menu-sep" role="separator" />
          <button
            type="button"
            role="menuitem"
            data-item
            class="menu-item"
            onClick={() => {
              pop.close(false);
              openAgents();
            }}
          >
            <Icon name="settings" size={15} />
            <span class="grow">{t('agentcfg.switch.manage')}</span>
          </button>
        </div>
      </Show>
    </div>
  );
}

/** The Claude and Codex buttons of the sidebar's foot. */
export function AccountMenus() {
  return <For each={ACCOUNT_PROVIDERS}>{(p) => <AccountMenu provider={p} />}</For>;
}

/**
 * In the session's "⋯" menu: the accounts of its agent, the one it resumes
 * with checked. Picking another moves the conversation there; the next message
 * goes on with that account's login.
 */
export function SessionAccountItems(props: { session: Session; onDone: () => void }) {
  const [current, setCurrent] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const p = props.session.provider;
  if (!hasAccounts(p) || !props.session.id) return null;
  void refresh(p).catch(() => {});
  agentCfg
    .sessionAccount(p, props.session.id)
    .then((r) => setCurrent(r.account))
    .catch(() => {});

  const pick = async (a: Account) => {
    if (a.name === current()) return props.onDone();
    setBusy(true);
    setError('');
    try {
      const r = await agentCfg.moveSession(p, props.session.id, a.name);
      setCurrent(r.account);
      props.onDone();
    } catch (e) {
      setError(e instanceof ApiError && e.code === 'SESSION_BUSY' ? t('agentcfg.switch.busy') : errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Show when={lists[p][0]().length > 1}>
      <div class="menu-sep" role="separator" />
      <p class="menu-title">{t('agentcfg.switch.session')}</p>
      <AccountRows accounts={lists[p][0]()} current={current()} busy={busy() || !current()} onPick={(a) => void pick(a)} />
      <Show when={error()}>
        <p class="menu-error" role="alert">{error()}</p>
      </Show>
    </Show>
  );
}
