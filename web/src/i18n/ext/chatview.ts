/** Strings of the chat view extras (lazy rows, hover time, todo list, file links, memory citations, workflow panel). Every language has exactly the keys of `it`. */
export const it = {
  'cv.todo.progress': '{done} di {count} fatti',
  'cv.todo.pending': 'da fare',
  'cv.todo.in_progress': 'in corso',
  'cv.todo.completed': 'fatto',
  'cv.wf.title': 'Workflow',
  'cv.wf.running': 'in corso',
  'cv.wf.launched': 'avviato',
  'cv.wf.done': 'fatto',
  'cv.wf.failed': 'non riuscito',
  'cv.wf.phases': 'Fasi',
  'cv.wf.result': 'Risultato',
  'cv.wf.script': 'Script',
  'cv.memory.used': '{count} memoria usata|{count} memorie usate',
  'cv.path.open': 'Apri nella vista File',
} as const;

type D = Record<keyof typeof it, string>;

export const en: D = {
  'cv.todo.progress': '{done} of {count} done',
  'cv.todo.pending': 'to do',
  'cv.todo.in_progress': 'in progress',
  'cv.todo.completed': 'done',
  'cv.wf.title': 'Workflow',
  'cv.wf.running': 'running',
  'cv.wf.launched': 'launched',
  'cv.wf.done': 'done',
  'cv.wf.failed': 'failed',
  'cv.wf.phases': 'Phases',
  'cv.wf.result': 'Result',
  'cv.wf.script': 'Script',
  'cv.memory.used': '{count} memory used|{count} memories used',
  'cv.path.open': 'Open in the Files view',
};

export const fr: D = {
  'cv.todo.progress': '{done} sur {count} faits',
  'cv.todo.pending': 'à faire',
  'cv.todo.in_progress': 'en cours',
  'cv.todo.completed': 'fait',
  'cv.wf.title': 'Workflow',
  'cv.wf.running': 'en cours',
  'cv.wf.launched': 'lancé',
  'cv.wf.done': 'terminé',
  'cv.wf.failed': 'échec',
  'cv.wf.phases': 'Phases',
  'cv.wf.result': 'Résultat',
  'cv.wf.script': 'Script',
  'cv.memory.used': '{count} mémoire utilisée|{count} mémoires utilisées',
  'cv.path.open': 'Ouvrir dans la vue Fichiers',
};

export const es: D = {
  'cv.todo.progress': '{done} de {count} hechos',
  'cv.todo.pending': 'pendiente',
  'cv.todo.in_progress': 'en curso',
  'cv.todo.completed': 'hecho',
  'cv.wf.title': 'Workflow',
  'cv.wf.running': 'en curso',
  'cv.wf.launched': 'iniciado',
  'cv.wf.done': 'hecho',
  'cv.wf.failed': 'fallido',
  'cv.wf.phases': 'Fases',
  'cv.wf.result': 'Resultado',
  'cv.wf.script': 'Script',
  'cv.memory.used': '{count} memoria usada|{count} memorias usadas',
  'cv.path.open': 'Abrir en la vista Archivos',
};

export const de: D = {
  'cv.todo.progress': '{done} von {count} erledigt',
  'cv.todo.pending': 'offen',
  'cv.todo.in_progress': 'in Arbeit',
  'cv.todo.completed': 'erledigt',
  'cv.wf.title': 'Workflow',
  'cv.wf.running': 'läuft',
  'cv.wf.launched': 'gestartet',
  'cv.wf.done': 'fertig',
  'cv.wf.failed': 'fehlgeschlagen',
  'cv.wf.phases': 'Phasen',
  'cv.wf.result': 'Ergebnis',
  'cv.wf.script': 'Skript',
  'cv.memory.used': '{count} Erinnerung genutzt|{count} Erinnerungen genutzt',
  'cv.path.open': 'In der Dateiansicht öffnen',
};
