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
  images?: { data?: string; mediaType?: string; url?: string }[];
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
