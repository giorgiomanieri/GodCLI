export type Project = {
  path: string;
  /** What to show: the custom name when set, else the folder name. */
  name: string;
  customName?: string;
  sessionCount: number;
  lastActivity: string;
  pinned?: boolean;
  archived?: boolean;
  /** When it went to the trash (Unix ms). */
  trashedAt?: number;
};

export type Provider = 'claude' | 'codex' | 'cursor' | 'opencode' | 'ollama' | 'api';

export const PROVIDERS: Provider[] = ['claude', 'codex', 'ollama', 'api', 'cursor', 'opencode'];

export type Session = {
  provider: Provider;
  id: string;
  title: string;
  cwd: string;
  model: string;
  firstTimestamp: string;
  lastActivity: string;
  customTitle?: string;
  pinned?: boolean;
  archived?: boolean;
  /** When it went to the trash (Unix ms). */
  trashedAt?: number;
};

/** `path`: a file on disk the message names (an upload in the assets folder is served by GET /api/assets/{name}). */
export type MessageImage = { data?: string; mediaType?: string; url?: string; path?: string };

export type ToolResult = { content?: unknown; isError?: boolean };

export type Message = {
  /** Only on a local echo: sent into a running turn, read at the agent's next tool call. */
  steer?: boolean;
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
  /** Tokens of the response this message belongs to: input, output, cache read, cache creation. */
  responseUsage?: Record<string, unknown>;
};

/** Tokens in the context window after the newest response. */
export type ContextInfo = { used: number; total: number };
/** When the newest response was made and how long its prompt cache lives. */
export type CacheInfo = { lastRequestAt: number; ttlMs: number };

export type Page = {
  messages: Message[];
  total: number;
  hasMore: boolean;
  offset: number;
  limit: number;
  context?: ContextInfo;
  cache?: CacheInfo;
  serverNow?: number;
};

/** One result of GET /api/search; the matched words of snippet sit between U+E000 and U+E001. */
export type SearchHit = {
  provider: Provider;
  id: string;
  title: string;
  cwd: string;
  projectName: string;
  lastActivity: string;
  archived: boolean;
  snippet: string;
};
export type SearchResponse = { results: SearchHit[]; indexing: boolean };

/** What GET /api/archived gives. */
export type ArchivedList = { projects: Project[]; sessions: Session[]; keepDays?: number };
/** What POST /api/trash/empty gives. */
export type TrashPurged = { sessions: number; projects: number; kept: number };

/** A tool call waiting for the user's decision. */
export type PermissionRequest = {
  id: string;
  provider: Provider;
  sessionId: string;
  toolName: string;
  input: Record<string, unknown>;
  suggestions?: unknown[];
  createdAt: string;
  /** The session went on without the answer: it will reach it as a message. */
  later?: boolean;
  /** Unanswered for 5 minutes: the session this one is nested under was asked too. */
  delegated?: boolean;
};

/** A question card the user answered (GET /sessions/{provider}/{id}/questions), shown again in the chat. */
export type AnsweredQuestion = { id: string; questions: unknown; answers: Record<string, string>; askedAt: string; answeredAt: string };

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

export const providerLabel: Record<Provider, string> = { claude: 'Claude', codex: 'Codex', cursor: 'Cursor', opencode: 'OpenCode', ollama: 'Ollama', api: 'API' };

export const otherProvider = (p: Provider): Provider => (p === 'claude' ? 'codex' : 'claude');

/** The agents a conversation with p can move to, the usual one first. */
export const switchTargets = (p: Provider): Provider[] => [otherProvider(p), ...PROVIDERS.filter((x) => x !== p && x !== otherProvider(p))];

/** Agents run one process per message (Cursor, OpenCode): no terminal, no /clear. */
export const isPerTurn = (p: Provider): boolean => p === 'cursor' || p === 'opencode' || p === 'ollama' || p === 'api';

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
  /** The official page to install the CLI from. */
  installUrl: string;
  /** One process per message (Cursor, OpenCode). */
  perTurn: boolean;
};

/** The model and effort a CLI is started with; empty strings leave the CLI's defaults. */
export type ModelChoice = { model: string; effort: string };

/** An uploaded image, as POST /api/assets answers. */
export type Asset = { name: string; path: string; url: string; mediaType: string };

export type LinkReason = 'clear' | 'switch';
export type SessionLink = { provider: Provider; sessionId: string; reason: LinkReason; at: string };
export type SessionLinks = { previous: SessionLink[]; next: SessionLink[] };

export type SwitchMode = 'handoff' | 'transcript' | 'haiku';
export type SwitchResult = { handoffId: string; handoff: string };

/** A subagent of a Claude session. */
export type SubagentInfo = {
  agentId: string;
  description: string;
  toolUseId: string;
  total: number;
  lastTimestamp: string;
  /** Its transcript does not say it ended (an older server does not say). */
  running?: boolean;
  /** The states of its steps (daFare, inCorso, fatto), when it keeps a plan. */
  steps?: string[];
  /** The session that does the work, when it is one of its own: a Codex started from the shell. */
  provider?: Provider;
  sessionId?: string;
};
