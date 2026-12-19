import { createResource } from 'solid-js';

async function health(): Promise<{ ok: boolean }> {
  const res = await fetch('/api/health');
  return res.json();
}

export function App() {
  const [status] = createResource(health);
  return (
    <main class="app">
      <h1>GodCLI</h1>
      <p>{status.loading ? '…' : status()?.ok ? 'Server pronto' : 'Server non raggiungibile'}</p>
    </main>
  );
}
