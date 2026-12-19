export type Project = { path: string; name: string; sessionCount: number; lastActivity: string };

export type Provider = 'claude' | 'codex';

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

export type ActivityState = 'working' | 'idle' | 'waiting';

/** What POST /chat/send answers. */
export type SendResult = { provider: Provider; sessionId: string; terminalId: string };

export const providerLabel: Record<Provider, string> = { claude: 'Claude', codex: 'Codex' };
