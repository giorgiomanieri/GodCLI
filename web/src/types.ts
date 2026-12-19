export type Project = { path: string; name: string; sessionCount: number; lastActivity: string };

export type Provider = 'claude' | 'codex';

export const PROVIDERS: Provider[] = ['claude', 'codex'];

export type Session = {
  provider: Provider;
  id: string;
  title: string;
  cwd: string;
  model: string;
  firstTimestamp: string;
  lastActivity: string;
};

export type MessageImage = { data?: string; mediaType?: string; url?: string };

export type ToolResult = { content?: unknown; isError?: boolean };

export type Message = {
  id: string;
  timestamp: string;
  provider: string;
  kind: string;
  role?: string;
  content?: string;
  model?: string;
  toolName?: string;
  toolInput?: unknown;
  toolResult?: ToolResult;
  isError?: boolean;
  images?: MessageImage[];
  /** The subagent a Task/Agent tool call started (Claude). */
  agentId?: string;
  summary?: string;
};

export type Page = { messages: Message[]; total: number; hasMore: boolean; offset: number; limit: number };

/** A tool call waiting for the user's decision. */
export type PermissionRequest = {
  id: string;
  provider: Provider;
  sessionId: string;
  toolName: string;
  input: Record<string, unknown>;
  suggestions?: unknown[];
  createdAt: string;
};

/** The body of POST /chat/permissions/{id}. */
export type PermissionAnswer = {
  allow: boolean;
  updatedInput?: Record<string, unknown>;
  alwaysAllow?: boolean;
  message?: string;
};

export type ActivityState = 'working' | 'idle' | 'waiting';

/** What POST /chat/send answers. */
export type SendResult = { provider: Provider; sessionId: string; terminalId: string };

/** One terminal of the server, as GET and POST /api/terminals give it. */
export type TerminalInfo = { id: string; kind: string; dir: string; exited: boolean };

export const providerLabel: Record<Provider, string> = { claude: 'Claude', codex: 'Codex' };

export const otherProvider = (p: Provider): Provider => (p === 'claude' ? 'codex' : 'claude');

/** A model an agent offers, as GET /api/agents gives it. */
export type ModelInfo = { id: string; label: string; efforts: string[]; defaultEffort: string };

/** One agent CLI: whether it is installed, its version and its models. */
export type AgentInfo = {
  provider: Provider;
  installed: boolean;
  version: string;
  latest: string;
  updateAvailable: boolean;
  models: ModelInfo[];
  defaultModel: string;
};

/** The model and effort a CLI is started with; empty strings leave the CLI's defaults. */
export type ModelChoice = { model: string; effort: string };

/** An uploaded image, as POST /api/assets answers. */
export type Asset = { name: string; path: string; url: string; mediaType: string };

export type LinkReason = 'clear' | 'switch';
export type SessionLink = { provider: Provider; sessionId: string; reason: LinkReason; at: string };
export type SessionLinks = { previous: SessionLink[]; next: SessionLink[] };

export type SwitchMode = 'handoff' | 'transcript';
export type SwitchResult = { handoffId: string; handoff: string };

/** A subagent of a Claude session. */
export type SubagentInfo = { agentId: string; description: string; toolUseId: string; total: number; lastTimestamp: string };
