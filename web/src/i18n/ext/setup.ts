/** GodCLI installing by itself what a new computer lacks. */
export const it = {
  'setup.title': 'Preparo questo computer',
  'setup.hint': 'Installo da solo quello che serve agli agenti. Puoi già usare GodCLI.',
  'setup.ready': 'Tutto pronto',
  'setup.signIn': 'Alla prima sessione Claude e Codex ti chiedono solo di accedere al tuo account.',
  'setup.partly': 'Manca ancora qualcosa',
  'setup.failedHint': 'GodCLI riprova da solo fra qualche minuto.',
  'setup.waiting': 'in attesa',
  'setup.installing': 'installazione in corso…',
  'setup.done': 'installato',
  'setup.failed': 'non installato',
  'setup.retry': 'Riprova ora',
  'setup.chrome': 'Collega il tuo Chrome',
} as const;

type D = Record<keyof typeof it, string>;

export const en: D = {
  'setup.title': 'Getting this computer ready',
  'setup.hint': 'Installing what the agents need. You can already use GodCLI.',
  'setup.ready': 'All ready',
  'setup.signIn': 'At the first session Claude and Codex only ask you to sign in to your account.',
  'setup.partly': 'Something is still missing',
  'setup.failedHint': 'GodCLI tries again by itself in a few minutes.',
  'setup.waiting': 'waiting',
  'setup.installing': 'installing…',
  'setup.done': 'installed',
  'setup.failed': 'not installed',
  'setup.retry': 'Try again now',
  'setup.chrome': 'Connect your Chrome',
};

export const fr: D = {
  'setup.title': 'Préparation de cet ordinateur',
  'setup.hint': 'Installation de ce dont les agents ont besoin. Vous pouvez déjà utiliser GodCLI.',
  'setup.ready': 'Tout est prêt',
  'setup.signIn': 'À la première session, Claude et Codex demandent seulement de vous connecter à votre compte.',
  'setup.partly': 'Il manque encore quelque chose',
  'setup.failedHint': 'GodCLI réessaie tout seul dans quelques minutes.',
  'setup.waiting': 'en attente',
  'setup.installing': 'installation en cours…',
  'setup.done': 'installé',
  'setup.failed': 'non installé',
  'setup.retry': 'Réessayer maintenant',
  'setup.chrome': 'Connecter votre Chrome',
};

export const es: D = {
  'setup.title': 'Preparando este ordenador',
  'setup.hint': 'Instalo lo que necesitan los agentes. Ya puedes usar GodCLI.',
  'setup.ready': 'Todo listo',
  'setup.signIn': 'En la primera sesión Claude y Codex solo te piden acceder a tu cuenta.',
  'setup.partly': 'Aún falta algo',
  'setup.failedHint': 'GodCLI lo intenta de nuevo solo en unos minutos.',
  'setup.waiting': 'en espera',
  'setup.installing': 'instalando…',
  'setup.done': 'instalado',
  'setup.failed': 'no instalado',
  'setup.retry': 'Reintentar ahora',
  'setup.chrome': 'Conectar tu Chrome',
};

export const de: D = {
  'setup.title': 'Dieser Computer wird vorbereitet',
  'setup.hint': 'Installiert wird, was die Agenten brauchen. Du kannst GodCLI schon nutzen.',
  'setup.ready': 'Alles bereit',
  'setup.signIn': 'Bei der ersten Sitzung fragen Claude und Codex nur nach der Anmeldung in deinem Konto.',
  'setup.partly': 'Es fehlt noch etwas',
  'setup.failedHint': 'GodCLI versucht es in einigen Minuten von selbst erneut.',
  'setup.waiting': 'wartet',
  'setup.installing': 'wird installiert…',
  'setup.done': 'installiert',
  'setup.failed': 'nicht installiert',
  'setup.retry': 'Jetzt erneut versuchen',
  'setup.chrome': 'Dein Chrome verbinden',
};
