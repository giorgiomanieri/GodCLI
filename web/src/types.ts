export type Project = { path: string; name: string; sessionCount: number; lastActivity: string };

export type Session = {
  provider: 'claude' | 'codex';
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
