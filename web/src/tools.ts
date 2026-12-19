import { clip, isRecord, shortPath } from '@/format';
import { t } from '@/i18n';
import type { IconName } from '@/icons';
import type { Message } from '@/types';

/** A tool's input as an object, whether it came as one or as JSON text. */
export function parseInput(value: unknown): Record<string, unknown> {
  if (typeof value === 'string') {
    try {
      const parsed: unknown = JSON.parse(value);
      return isRecord(parsed) ? parsed : { value };
    } catch {
      return { value };
    }
  }
  return isRecord(value) ? value : {};
}

export function toolIcon(name: string): IconName {
  const n = name.toLowerCase();
  if (/web|fetch|url|browser/.test(n)) return 'globe';
  if (/bash|shell|exec|command|powershell/.test(n)) return 'terminal';
  if (/edit|write|patch|notebook/.test(n)) return 'edit';
  if (/grep|glob|search|find/.test(n)) return 'search';
  if (/read|view|^ls$/.test(n)) return 'file';
  if (/todo|plan/.test(n)) return 'list';
  if (/task|agent/.test(n)) return 'bot';
  return 'tool';
}

const SHELLS = /^(bash|sh|zsh|pwsh|powershell|cmd)(\.exe)?$/i;

function commandText(cmd: unknown): string {
  if (typeof cmd === 'string') return cmd;
  if (!Array.isArray(cmd)) return '';
  const parts = cmd.filter((x): x is string => typeof x === 'string');
  // ["bash", "-lc", "npm test"] reads best as "npm test".
  if (parts.length >= 3 && SHELLS.test(parts[0]) && /^-\w*c$/i.test(parts[1])) return parts.slice(2).join(' ');
  return parts.join(' ');
}

/** The short target of a tool call: its file, command, pattern or address. */
export function toolTarget(input: Record<string, unknown>, cwd: string): string {
  const path = input.file_path ?? input.path ?? input.notebook_path;
  if (typeof path === 'string' && path) return shortPath(path, cwd);
  const cmd = commandText(input.command ?? input.cmd);
  if (cmd) return clip(cmd, 90);
  for (const k of ['pattern', 'url', 'query', 'description', 'prompt', 'value']) {
    const v = input[k];
    if (typeof v === 'string' && v.trim()) return clip(v, 90);
  }
  return '';
}

export function toolLabel(m: Message, cwd: string): { name: string; target: string; icon: IconName } {
  const name = m.toolName || t('common.tool');
  return { name, target: toolTarget(parseInput(m.toolInput), cwd), icon: toolIcon(name) };
}
