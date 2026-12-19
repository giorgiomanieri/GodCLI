import { createResource, createSignal, For, Show } from 'solid-js';

import { api } from '@/api';
import type { Project, Session } from '@/types';

function ago(iso: string): string {
  const ms = Date.now() - Date.parse(iso);
  if (!Number.isFinite(ms)) return '';
  const m = Math.round(ms / 60000);
  if (m < 60) return `${m} min`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} h`;
  return `${Math.round(h / 24)} g`;
}

function ProjectRow(props: { project: Project; selected?: Session; onSelect: (s: Session) => void }) {
  const [open, setOpen] = createSignal(false);
  const [sessions] = createResource(
    () => (open() ? props.project.path : undefined),
    (path) => api<Session[]>(`/projects/sessions?path=${encodeURIComponent(path)}`),
  );
  return (
    <li class="project">
      <button class="project-head" onClick={() => setOpen(!open())} title={props.project.path}>
        <span class="chevron">{open() ? '▾' : '▸'}</span>
        <span class="project-name">{props.project.name}</span>
        <span class="muted">{props.project.sessionCount}</span>
      </button>
      <Show when={open()}>
        <ul class="sessions">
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
export function Sidebar(props: { selected?: Session; onSelect: (s: Session) => void }) {
  const [projects] = createResource(() => api<Project[]>('/projects'));
  return (
    <nav class="project-list">
      <Show when={projects()} fallback={<p class="muted">Cerco le sessioni…</p>}>
        <ul>
          <For each={projects()}>{(p) => <ProjectRow project={p} selected={props.selected} onSelect={props.onSelect} />}</For>
        </ul>
      </Show>
    </nav>
  );
}
