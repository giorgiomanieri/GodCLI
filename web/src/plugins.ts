import { api } from '@/api';

/** Where a plugin stands: off, waiting for its build to be confirmed, or (with a server) its server's state. */
export type PluginStatus = 'disabled' | 'build_needed' | 'ready' | 'broken' | 'starting' | 'running' | 'failed' | 'stopped';

/** A build the plugin declares: the exact program and arguments, and whether it is approved for the current version. */
export type PluginBuild = { command: string[]; approved: boolean };

export type Plugin = {
  name: string;
  displayName: string;
  version: string;
  description: string;
  /** The git URL it came from, without credentials. */
  source: string;
  enabled: boolean;
  hasServer: boolean;
  build: PluginBuild | null;
  status: PluginStatus;
  error?: string;
  installedAt: string;
  updatedAt: string;
};

export type BuildResult = { ok: boolean; exitCode: number; output: string; plugin: Plugin };

const base = (name: string) => `/plugins/${encodeURIComponent(name)}`;

export const listPlugins = () => api<{ plugins: Plugin[] }>('/plugins').then((r) => r.plugins);
export const installPlugin = (url: string) => api<Plugin>('/plugins', { method: 'POST', json: { url } });
export const setPluginEnabled = (name: string, enabled: boolean) => api<Plugin>(base(name), { method: 'PATCH', json: { enabled } });
export const updatePlugin = (name: string) => api<Plugin>(base(name) + '/update', { method: 'POST' });
export const uninstallPlugin = (name: string) => api<null>(base(name), { method: 'DELETE' });
/** Runs the declared build: command must be exactly the one shown to the user. */
export const runPluginBuild = (name: string, command: string[]) => api<BuildResult>(base(name) + '/build', { method: 'POST', json: { confirm: true, command } });
/** The address of the plugin's page, valid for 12 hours. */
export const pluginFrameUrl = (name: string) => api<{ url: string }>(base(name) + '/frame').then((r) => r.url);

/** Methods the frame may use through the bridge. */
export const RPC_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'] as const;
export type RpcMethod = (typeof RPC_METHODS)[number];

/** Largest body the bridge sends on (the server refuses more). */
const MAX_RPC_BODY = 10 * 1024 * 1024;

/** A path the frame may ask for: relative, plain characters, no "." or ".." segments; a query string is allowed. */
export function rpcPathOk(path: string): boolean {
  if (path.length > 2048) return false;
  const [p] = path.split('?', 1);
  if (!/^[A-Za-z0-9._~!$&'()*+,;=:@%/-]*$/.test(p) || p.startsWith('/') || p.includes('\\')) return false;
  return p.split('/').every((s) => {
    let d = s;
    try {
      d = decodeURIComponent(s);
    } catch {
      return false;
    }
    return d !== '.' && d !== '..' && !d.includes('/') && !d.includes('\\');
  });
}

/** Sends one request of the frame to the plugin's server through GodCLI; never throws. */
export async function pluginRpc(name: string, method: RpcMethod, path: string, body: unknown): Promise<{ status: number; body: unknown }> {
  let payload: string | undefined;
  let type: string | undefined;
  if (body !== undefined && body !== null && method !== 'GET') {
    payload = typeof body === 'string' ? body : JSON.stringify(body);
    type = typeof body === 'string' ? 'text/plain; charset=utf-8' : 'application/json';
    if (payload.length > MAX_RPC_BODY) return { status: 413, body: { error: 'body too large' } };
  }
  try {
    const res = await fetch(`/api${base(name)}/rpc/${path}`, {
      method,
      credentials: 'same-origin',
      headers: type ? { 'Content-Type': type } : undefined,
      body: payload,
    });
    const text = await res.text();
    let out: unknown = text;
    if (res.headers.get('Content-Type')?.includes('application/json')) {
      try {
        out = JSON.parse(text);
      } catch {
        /* not JSON after all: pass the text */
      }
    }
    return { status: res.status, body: out };
  } catch {
    return { status: 0, body: { error: 'network error' } };
  }
}
