import { api } from '@/api';

/** The browser settings and what the server found (docs/BROWSER.md). */
export type BrowserStatus = {
  enabled: boolean;
  visible: boolean;
  idleMinutes: number;
  /** The program found ("Google Chrome", "Microsoft Edge"), empty when none is installed. */
  browser: string;
  installUrl: string;
  /** False through the tunnel (a phone): only watching and stopping. */
  local: boolean;
  sessions: number;
  maxSessions: number;
  extension: ChromeExtension;
};

/** GodCLI's extension in the person's own Chrome (docs/BROWSER.md). */
export type ChromeExtension = { connected: boolean; installed: boolean; path: string };

export type BrowserSession = {
  id: string;
  profile: string;
  owner: string;
  url: string;
  title: string;
  tabs: number;
  visible: boolean;
  /** In the person's own Chrome, through the extension. */
  chrome: boolean;
  busy: boolean;
  dialog?: string;
  createdAt: string;
  lastUsedAt: string;
};

export type BrowserFrame = { image: string; width: number; height: number; url: string; title: string; at: string; stale: boolean };

/** An element picked in the design mode (internal/browser/inspect.go). */
export type BrowserElement = {
  selector: string;
  tag: string;
  text: string;
  html: string;
  styles: Record<string, string>;
  x: number;
  y: number;
  width: number;
  height: number;
  url: string;
};

export type BrowserProfile = { name: string; updatedAt: string; inUse: boolean };

export type BrowserInput =
  | { type: 'click'; x: number; y: number }
  | { type: 'scroll'; x: number; y: number; dy: number }
  | { type: 'text'; text: string }
  | { type: 'key'; key: string };

export const browserStatus = () => api<BrowserStatus>('/browser/settings');
export const saveBrowserSettings = (patch: Partial<Pick<BrowserStatus, 'enabled' | 'visible' | 'idleMinutes'>>) =>
  api<BrowserStatus>('/browser/settings', { method: 'PUT', json: patch });
export const installExtension = () => api<ChromeExtension>('/browser/extension', { method: 'POST', json: {} });
export const browserSessions = () => api<{ sessions: BrowserSession[] }>('/browser/sessions').then((r) => r.sessions);
export const startBrowserSession = (profileName: string, url: string) =>
  api<BrowserSession>('/browser/sessions', { method: 'POST', json: { profileName, url } });
export const browserFrame = (id: string) => api<BrowserFrame>(`/browser/sessions/${id}/frame`);
export const browserInput = (id: string, input: BrowserInput) => api<null>(`/browser/sessions/${id}/input`, { method: 'POST', json: input });
export const browserNavigate = (id: string, url: string) => api<{ url: string; title: string }>(`/browser/sessions/${id}/navigate`, { method: 'POST', json: { url } });
export const inspectBrowser = (id: string, x: number, y: number) => api<BrowserElement>(`/browser/sessions/${id}/inspect`, { method: 'POST', json: { x, y } });
export const stopBrowserSession = (id: string) => api<null>(`/browser/sessions/${id}`, { method: 'DELETE' });
export const browserProfiles = () => api<{ profiles: BrowserProfile[] }>('/browser/profiles').then((r) => r.profiles);
export const deleteBrowserProfile = (name: string) => api<null>(`/browser/profiles/${encodeURIComponent(name)}`, { method: 'DELETE' });
