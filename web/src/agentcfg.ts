import { createSignal } from 'solid-js';

import { api } from '@/api';
import type { Provider } from '@/types';

/** One folder an agent keeps its login, settings and sessions in (docs/AGENTS.md). */
export type Account = {
  provider: Provider;
  name: string;
  default: boolean;
  dir: string;
  active: boolean;
  signedIn: boolean;
  method?: 'subscription' | 'apiKey';
  email?: string;
  plan?: string;
  organization?: string;
};
export type Accounts = { accounts: Account[]; active: string };

export type RuleScope = 'user' | 'project' | 'local';
export type ClaudeRules = { scope: RuleScope; path: string; exists: boolean; allow: string[]; ask: string[]; deny: string[]; defaultMode: string };
export type CodexPolicy = { path: string; exists: boolean; approvalPolicy: string; sandboxMode: string };
export type Permissions = { account: string; claude?: ClaudeRules[]; codex?: CodexPolicy };

export const DEFAULT_MODES = ['', 'default', 'acceptEdits', 'plan', 'dontAsk'] as const;
export const APPROVAL_POLICIES = ['', 'untrusted', 'on-failure', 'on-request', 'never'] as const;
export const SANDBOX_MODES = ['', 'read-only', 'workspace-write', 'danger-full-access'] as const;

export type KV = { key: string; value: string };
export type McpTransport = 'stdio' | 'http' | 'sse';
export type McpServer = {
  name: string;
  scope: 'user' | 'project';
  transport: McpTransport;
  command?: string;
  args?: string[];
  env?: KV[];
  url?: string;
  headers?: KV[];
  bearerTokenEnv?: string;
  enabled: boolean;
  canToggle: boolean;
};
export type McpList = { account: string; servers: McpServer[]; files: Record<string, string> };
export type McpInput = {
  scope: 'user' | 'project';
  project?: string;
  name: string;
  transport: McpTransport;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
};

export type SkillScope = 'user' | 'project' | 'plugin' | 'system';
export type Skill = { name: string; description: string; scope: SkillScope; plugin?: string; path: string; deletable: boolean };
/** trash: "recycle" (Windows Recycle Bin) or "delete" (gone for good). */
export type Skills = { skills: Skill[]; trash: 'recycle' | 'delete' };

export type Mod = { id: string; name: string; marketplace: string; version: string; description: string; enabled: boolean; scope: string; interface: boolean };
export type HookStatus = {
  file: string;
  present: boolean;
  valid: boolean;
  command: string;
  program: string;
  programFound: boolean;
  events: { name: string; timeout: number; async: boolean }[];
};
export type CodeMode = { enabled: boolean; general: boolean; generalSet: boolean; session: boolean | null; sessionId?: string; needsGit?: boolean };

const base = (p: Provider) => '/agents/' + p;
const q = (params: Record<string, string | undefined>) => {
  const s = Object.entries(params)
    .filter((e): e is [string, string] => !!e[1])
    .map(([k, v]) => k + '=' + encodeURIComponent(v))
    .join('&');
  return s ? '?' + s : '';
};
const seg = encodeURIComponent;

export const agentCfg = {
  accounts: (p: Provider) => api<Accounts>(base(p) + '/accounts'),
  addAccount: (p: Provider, name: string) => api<{ account: Account; terminalId?: string }>(base(p) + '/accounts', { method: 'POST', json: { name } }),
  login: (p: Provider, name: string) => api<{ terminalId: string }>(base(p) + '/accounts/' + seg(name) + '/login', { method: 'POST' }),
  setActive: (p: Provider, name: string) => api<Accounts>(base(p) + '/accounts/active', { method: 'PUT', json: { name } }),
  removeAccount: (p: Provider, name: string) => api<null>(base(p) + '/accounts/' + seg(name), { method: 'DELETE' }),
  /** The account a session resumes with: the one whose folder holds its conversation. */
  sessionAccount: (p: Provider, id: string) => api<{ account: string }>(base(p) + '/sessions/' + seg(id) + '/account'),
  /** Moves a session to another account; its CLI stops and the next message resumes it there. 409 SESSION_BUSY during a turn. */
  moveSession: (p: Provider, id: string, name: string) =>
    api<{ account: string; moved: boolean }>(base(p) + '/sessions/' + seg(id) + '/account', { method: 'PUT', json: { name } }),

  permissions: (p: Provider, project?: string) => api<Permissions>(base(p) + '/permissions' + q({ project })),
  setClaudeRules: (r: { scope: RuleScope; project?: string; allow: string[]; ask: string[]; deny: string[]; defaultMode?: string }) =>
    api<ClaudeRules>(base('claude') + '/permissions', { method: 'PUT', json: r }),
  setCodexPolicy: (approvalPolicy: string, sandboxMode: string) => api<CodexPolicy>(base('codex') + '/permissions', { method: 'PUT', json: { approvalPolicy, sandboxMode } }),

  mcp: (p: Provider, project?: string) => api<McpList>(base(p) + '/mcp' + q({ project })),
  addMcp: (p: Provider, input: McpInput) => api<McpList>(base(p) + '/mcp', { method: 'POST', json: input }),
  removeMcp: (p: Provider, scope: string, name: string, project?: string) =>
    api<null>(base(p) + '/mcp/' + seg(scope) + '/' + seg(name) + q({ project }), { method: 'DELETE' }),
  toggleMcp: (p: Provider, name: string, enabled: boolean) => api<McpList>(base(p) + '/mcp/' + seg(name), { method: 'PATCH', json: { enabled } }),

  skills: (p: Provider, project?: string) => api<Skills>(base(p) + '/skills' + q({ project })),
  skill: (p: Provider, s: Skill, project?: string) =>
    api<{ skill: Skill; content: string }>(base(p) + '/skills/' + seg(s.scope) + '/' + seg(s.name) + q({ project, plugin: s.plugin })),
  saveSkill: (p: Provider, s: Skill, content: string, project?: string) =>
    api<null>(base(p) + '/skills/' + seg(s.scope) + '/' + seg(s.name), { method: 'PUT', json: { content, project: project ?? '' } }),
  /** The folder the chat that creates skills runs in, with its instructions. */
  skillCreator: (project: string) => api<{ cwd: string }>(base('claude') + '/skills/creator', { method: 'POST', json: { project } }),
  deleteSkill: (p: Provider, s: Skill, project?: string) => api<null>(base(p) + '/skills/' + seg(s.scope) + '/' + seg(s.name) + q({ project }), { method: 'DELETE' }),
  installFolder: (p: Provider, scope: 'user' | 'project', folder: string, project?: string) =>
    api<Skill>(base(p) + '/skills/install', { method: 'POST', json: { scope, folder, project: project ?? '' } }),
  installZip: (p: Provider, scope: 'user' | 'project', file: File, project?: string) => {
    const form = new FormData();
    form.append('scope', scope);
    form.append('project', project ?? '');
    form.append('file', file);
    return api<Skill>(base(p) + '/skills/install', { method: 'POST', body: form });
  },

  mods: () => api<{ mods: Mod[] }>(base('claude') + '/mods'),
  setMod: (id: string, enabled: boolean) => api<{ mods: Mod[]; waiting: number }>(base('claude') + '/mods/' + seg(id), { method: 'PUT', json: { enabled } }),
  hooks: () => api<HookStatus>(base('claude') + '/hooks'),

  codeMode: (sessionId?: string) => api<CodeMode>('/codemode' + q({ sessionId })),
  installGit: () => api<{ terminalId: string }>('/codemode/git', { method: 'POST' }),
  setCodeMode: (enabled: boolean, sessionId?: string) =>
    api<{ codeMode: CodeMode; waiting: boolean }>('/codemode', { method: 'PUT', json: sessionId ? { enabled, sessionId } : { enabled } }),
};

const [newSessionChoice, setNewSessionChoice] = createSignal<boolean | undefined>();

/**
 * The Code Mode picked for the next new Claude session (undefined: the general
 * choice). The composer sends it as "codeMode" with the first message.
 */
export const codeModeForNewSession = newSessionChoice;
export const setCodeModeForNewSession = setNewSessionChoice;

/** "KEY=value" lines to a record; the first bad line is returned as an error. */
export function parsePairs(text: string, sep: '=' | ':'): { pairs: Record<string, string>; bad?: string } {
  const pairs: Record<string, string> = {};
  for (const raw of text.split('\n')) {
    const line = raw.trim();
    if (!line) continue;
    const i = line.indexOf(sep);
    if (i <= 0) return { pairs, bad: line };
    pairs[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return { pairs };
}

/** Non-empty trimmed lines. */
export const lines = (text: string): string[] =>
  text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);
