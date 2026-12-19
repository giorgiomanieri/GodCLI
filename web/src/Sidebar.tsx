import { createEffect, createResource, createSignal, For, Show } from 'solid-js';

import { api } from '@/api';
import { useEvent } from '@/events';
import { providerLabel, type Provider, type Project, type Session } from '@/types';

const PROVIDERS: Provider[] = ['claude', 'codex'];

function ago(iso: string): string {
  const ms = Date.now() - Date.parse(iso);
  if (!Number.isFinite(ms)) return '';
  const m = Math.round(ms / 60000);
  if (m < 60) return `${m} min`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} h`;
  return `${Math.round(h / 24)} g`;
}

type RowProps = {
  project: Project;
  selected?: Session;
  onSelect: (s: Session) => void;
  onNew: (cwd: string, provider: Provider) => void;
};

function ProjectRow(props: RowProps) {
  const [open, setOpen] = createSignal(false);
  const [choosing, setChoosing] = createSignal(false);
  const [sessions, { refetch }] = createResource(
    () => (open() ? props.project.path : undefined),
    (path) => api<Session[]>(`/projects/sessions?path=${encodeURIComponent(path)}`),
  );
  // A session started anywhere may belong here: reload the list if it is shown.
  useEvent('session_started', () => open() && void refetch());
  // Opening the row of a new conversation shows it there.
  createEffect(() => props.selected && !props.selected.id && props.selected.cwd === props.project.path && setOpen(true));
  return (
    <li class="project">
      <div class="project-row">
        <button class="project-head" aria-expanded={open()} onClick={() => setOpen(!open())} title={props.project.path}>
          <span class="chevron" aria-hidden="true">{open() ? '▾' : '▸'}</span>
          <span class="project-name">{props.project.name}</span>
          <span class="muted">{props.project.sessionCount}</span>
        </button>
        <button
          class="icon-button"
          aria-label={`Nuova sessione in ${props.project.name}`}
          title="Nuova sessione"
          aria-expanded={choosing()}
          onClick={() => setChoosing(!choosing())}
        >
          +
        </button>
      </div>
      <Show when={choosing()}>
        <div class="new-session" role="group" aria-label="Nuova sessione con">
          <For each={PROVIDERS}>
            {(p) => (
              <button
                onClick={() => {
                  setChoosing(false);
                  props.onNew(props.project.path, p);
                }}
              >
                <span class={`dot ${p}`} /> {providerLabel[p]}
              </button>
            )}
          </For>
        </div>
      </Show>
      <Show when={open()}>
        <ul class="sessions">
          <Show when={props.selected && !props.selected.id && props.selected.cwd === props.project.path}>
            <li>
              <button classList={{ session: true, active: true }}>
                <span class={`dot ${props.selected!.provider}`} />
                <span class="session-title">Nuova sessione</span>
              </button>
            </li>
          </Show>
          <For each={sessions()}>
            {(s) => (
              <li>
                <button
                  classList={{ session: true, active: props.selected?.id === s.id }}
                  onClick={() => props.onSelect(s)}
                  title={s.title}
                >
                  <span class={`dot ${s.provider}`} />
                  <span class="session-title">{s.title || s.id.slice(0, 8)}</span>
                  <span class="muted">{ago(s.lastActivity)}</span>
                </button>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </li>
  );
}

/** Projects, each opening its sessions. */
export function Sidebar(props: { selected?: Session; onSelect: (s: Session) => void; onNew: (cwd: string, provider: Provider) => void }) {
  const [projects] = createResource(() => api<Project[]>('/projects'));
  return (
    <nav class="project-list">
      <Show when={projects()} fallback={<p class="muted">Cerco le sessioni…</p>}>
        <ul>
          <For each={projects()}>{(p) => <ProjectRow project={p} selected={props.selected} onSelect={props.onSelect} onNew={props.onNew} />}</For>
        </ul>
      </Show>
    </nav>
  );
}
