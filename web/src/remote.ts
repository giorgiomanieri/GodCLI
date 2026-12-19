import { api, ApiError } from '@/api';
import { errorText, isRecord } from '@/format';
import { t, type Key } from '@/i18n';

/** Where the Cloudflare tunnel stands (docs/REMOTE.md, "Management routes"). */
export type TunnelState = 'not-installed' | 'signed-out' | 'no-address' | 'off' | 'connecting' | 'on';

export type TunnelStatus = {
  state: TunnelState;
  hostname?: string;
  actionUrl?: string;
  canInstall: boolean;
  isInstalling: boolean;
  hasInstallFailed: boolean;
  lastError?: string;
};

export type Phone = { id: string; name: string; createdAt: string | number; lastSeenAt?: string | number | null; hasNotifications: boolean };

export type Pairing = { uri: string; expiresAt: number };

/** Where Tailscale stands on this computer (docs/TAILSCALE.md). */
export type TailscaleState = 'not-installed' | 'not-running' | 'signed-out' | 'needs-approval' | 'stopped' | 'starting' | 'no-https' | 'off' | 'on';

export type TailscaleStatus = {
  state: TailscaleState;
  machine?: string;
  hostname?: string;
  tailnet?: string;
  ips?: string[];
  url?: string;
  actionUrl?: string;
  portBusy: boolean;
  downloadUrl: string;
  lastError?: string;
};

/** How the phone reaches GodCLI; the choice is remembered on this computer. */
export type RemoteMethod = 'cloudflare' | 'tailscale';
const METHOD_KEY = 'godcli.remote.method';
export function savedMethod(): RemoteMethod {
  try {
    return localStorage.getItem(METHOD_KEY) === 'tailscale' ? 'tailscale' : 'cloudflare';
  } catch {
    return 'cloudflare';
  }
}
export function saveMethod(m: RemoteMethod) {
  try {
    localStorage.setItem(METHOD_KEY, m);
  } catch {
    /* not saved: the choice lasts until the panel closes */
  }
}

/** The routes answer the value itself; a {"data": …} envelope, as the phone-only routes use, is opened too. */
function unwrap<T>(body: unknown): T {
  return (isRecord(body) && 'data' in body && Object.keys(body).length === 1 ? body.data : body) as T;
}

const call = async <T>(path: string, init: RequestInit & { json?: unknown } = {}): Promise<T> => unwrap<T>(await api<unknown>(path, init));

/** Seconds are read as seconds, milliseconds as milliseconds. */
const toMs = (n: number) => (n < 1e12 ? n * 1000 : n);

export const remoteApi = {
  tunnel: () => call<TunnelStatus>('/remote/tunnel'),
  install: () => call<TunnelStatus>('/remote/tunnel/install', { method: 'POST' }),
  signIn: (useOtherDomain: boolean) => call<TunnelStatus>('/remote/tunnel/signin', { method: 'POST', json: { useOtherDomain } }),
  createAddress: (name: string) => call<TunnelStatus>('/remote/tunnel/address', { method: 'POST', json: { name } }),
  enable: () => call<TunnelStatus>('/remote/tunnel/enable', { method: 'POST' }),
  disable: () => call<TunnelStatus>('/remote/tunnel/disable', { method: 'POST' }),
  remove: () => call<TunnelStatus>('/remote/tunnel', { method: 'DELETE' }),
  phones: async () => (await call<Phone[] | null>('/phones')) ?? [],
  pair: async (): Promise<Pairing> => {
    const p = await call<Pairing>('/phones/pairing', { method: 'POST' });
    return { uri: p.uri, expiresAt: toMs(Number(p.expiresAt)) };
  },
  unpair: async (id: string) => (await call<Phone[] | null>('/phones/' + encodeURIComponent(id), { method: 'DELETE' })) ?? [],
  test: async () => Number((await call<{ sent: number }>('/phones/test', { method: 'POST' }))?.sent ?? 0),
};

export const tailscaleApi = {
  status: () => call<TailscaleStatus>('/remote/tailscale'),
  enable: () => call<TailscaleStatus>('/remote/tailscale/enable', { method: 'POST' }),
  disable: () => call<TailscaleStatus>('/remote/tailscale/disable', { method: 'POST' }),
  /** A pairing code whose QR carries Tailscale's address of this computer. */
  pair: async (): Promise<Pairing> => {
    const p = await call<Pairing>('/remote/tailscale/pairing', { method: 'POST' });
    return { uri: p.uri, expiresAt: toMs(Number(p.expiresAt)) };
  },
};

/** True while Tailscale's state is about to change by itself (the user is on one of its pages, or it is starting). */
export const isTailscaleTransient = (s: TailscaleStatus | undefined) =>
  !!s && (s.state === 'starting' || s.state === 'not-running' || s.state === 'signed-out' || s.state === 'needs-approval' || s.state === 'stopped' || (s.state === 'off' && !!s.actionUrl));

/** True when the server does not have this route yet (an older GodCLI). */
export const isMissing = (e: unknown) => e instanceof ApiError && e.status === 404;

/** True when remote access is asked about from a phone: it is set up on the computer only. */
export const isLocalOnly = (e: unknown) => e instanceof ApiError && e.code === 'REMOTE_LOCAL_ONLY';

/** Why the panel cannot be used at all, or '' when it can. */
export const unavailableText = (e: unknown) => (isLocalOnly(e) ? t('remote.localOnly') : isMissing(e) ? t('remote.unavailable') : '');

const CODES: Record<string, Key> = {
  CLOUDFLARE_INVALID_NAME: 'remote.err.invalidName',
  CLOUDFLARE_NAME_TAKEN: 'remote.err.nameTaken',
  CLOUDFLARE_WRONG_DOMAIN: 'remote.err.wrongDomain',
  CLOUDFLARE_COMMAND_FAILED: 'remote.err.commandFailed',
  PHONE_NO_ADDRESS: 'remote.err.noAddress',
  TAILSCALE_NOT_INSTALLED: 'tailscale.err.notInstalled',
  TAILSCALE_NOT_CONNECTED: 'tailscale.err.notConnected',
  TAILSCALE_NO_HTTPS: 'tailscale.err.noHttps',
  TAILSCALE_PORT_BUSY: 'tailscale.err.portBusy',
  TAILSCALE_NOT_ON: 'tailscale.err.notOn',
  TAILSCALE_COMMAND_FAILED: 'tailscale.err.commandFailed',
};

/** A failure told in plain words: by its code when known, else the server's message. */
export function remoteError(e: unknown): string {
  const u = unavailableText(e);
  if (u) return u;
  if (e instanceof ApiError && CODES[e.code]) return t(CODES[e.code], { message: e.message });
  return errorText(e);
}

/** True while the state is about to change by itself, so it is worth asking again soon. */
export const isTransient = (s: TunnelStatus | undefined) => !!s && (s.isInstalling || s.state === 'connecting' || (s.state === 'signed-out' && !!s.actionUrl));

/** True once the tunnel has an address (phones can then be paired). */
export const hasAddress = (s: TunnelStatus | undefined) => !!s?.hostname && (s.state === 'off' || s.state === 'connecting' || s.state === 'on');

/** Opens a page in this computer's browser; in a browser elsewhere, in a new tab. */
export function openExternal(url: string) {
  void api('/open', { method: 'POST', json: { url } }).catch(() => window.open(url, '_blank', 'noopener'));
}

/** What the user typed as an address, without "https://", paths or capitals. */
export const cleanAddress = (raw: string) =>
  raw
    .trim()
    .replace(/^[a-z]+:\/\//i, '')
    .replace(/[/?#].*$/, '')
    .toLowerCase();

/** A time from the server (ISO text, unix seconds or ms) as ISO text; empty when missing or unreadable. */
export function toIso(v: string | number | null | undefined): string {
  if (v === undefined || v === null || v === '' || v === 0) return '';
  const d = new Date(typeof v === 'number' ? toMs(v) : v);
  return Number.isNaN(d.getTime()) || d.getFullYear() < 2000 ? '' : d.toISOString();
}

/** "4:05" for 245 seconds. */
export const clock = (seconds: number) => Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0');