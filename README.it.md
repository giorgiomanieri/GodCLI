<p align="center">
  <img src="docs/logo.svg" width="96" alt="GodCLI logo">
</p>

<h1 align="center">GodCLI</h1>

<p align="center">
  <b>Claude Code e Codex in un'unica finestra di chat.</b><br>
  Un piccolo programma per Windows, le tue vere CLI sotto il cofano, il telefono come telecomando.
</p>

<p align="center">
  <a href="https://github.com/giorgiomanieri/GodCLI/releases/latest">Scarica</a> ·
  <a href="#funzionalità">Funzionalità</a> ·
  <a href="#accesso-remoto-dal-telefono">Telefono</a> ·
  <a href="#sicurezza">Sicurezza</a> ·
  <a href="README.md">English</a>
</p>

![GodCLI con una sessione di Claude](docs/screenshots/claude.png)

GodCLI è un'interfaccia desktop per gli agenti da riga di comando **Claude Code** e **Codex**.
Avvia i veri programmi `claude` e `codex` in terminali che gestisce da sé e ne mostra il lavoro
come una chat pulita: messaggi, passaggi degli strumenti, differenze nei file, richieste di
permesso e domande, tutto con pulsanti al posto dei tasti. Impostazioni, server MCP, hook, skill
e account restano esattamente come li usano le CLI, perché sono le CLI a fare il lavoro.

È un unico eseguibile da 22,0 MB (server Go + finestra WebView2), senza Node.js né altro da
installare. Tutto resta sul tuo computer; non viene inviato nulla da nessuna parte, se non dalle
CLI stesse.

## Indice

- [Funzionalità](#funzionalità)
- [Schermate](#schermate)
- [Installazione](#installazione)
- [Accesso remoto dal telefono](#accesso-remoto-dal-telefono)
- [Aggiornamenti](#aggiornamenti)
- [Sicurezza](#sicurezza)
- [Prestazioni](#prestazioni)
- [Compilare dal codice sorgente](#compilare-dal-codice-sorgente)
- [Pubblicare una versione](#pubblicare-una-versione)
- [Licenza](#licenza)

## Funzionalità

### Progetti e sessioni
- **Tutte le sessioni che hai mai avuto**, da `~/.claude/projects` e `~/.codex/sessions`,
  raggruppate per cartella di progetto nella barra laterale, dalla più recente, con l'ora
  dell'ultima attività.
- **Ricerca istantanea**: filtra progetti e sessioni mentre scrivi, oppure apri la tavolozza
  dei comandi (**Ctrl+K**) per andare a qualsiasi sessione, progetto o comando.
- **Schermata iniziale** con le sessioni recenti di ogni progetto e un clic per avviare una
  nuova sessione Claude o Codex in una cartella a tua scelta.
- **Ordine**: rinomina, fissa in alto e archivia sessioni e progetti dal menu di ogni riga
  (o con il clic destro); gli elementi archiviati restano in **Archiviati**, pronti da
  ripristinare. Eliminare una sessione cancella per sempre la sua conversazione, dopo una conferma.
- **Ricerca nelle conversazioni**: da due lettere in su, la barra laterale e la palette trovano
  anche le parole dentro tutti i messaggi, ignorando gli accenti, con il passaggio evidenziato.
  L'indice si costruisce in background e resta aggiornato.
- **Contesto e cache a colpo d'occhio**: l'intestazione mostra quanto è pieno il contesto e
  quanto resta alla cache; ogni risposta mostra i suoi token in entrata e in uscita.
- **Impostazioni** (ingranaggio o Ctrl+,): cinque tavolozze chiare e scure, un colore di
  accento a scelta, caratteri, dimensione del testo e larghezza della chat; quali notifiche
  arrivano al computer e al telefono. Salvate sul computer, valgono su ogni dispositivo.
- **Vive nella tray**: un solo GodCLI alla volta, chiudere la finestra lo lascia nella tray,
  avvio con Windows a scelta, notifiche di Windows che aprono la sessione giusta.
  "Installa GodCLI" lo copia tra i programmi con una voce nel menu Start, e si disinstalla
  dalle app installate di Windows come ogni altro programma.
- **Schede**: tieni aperte più sessioni; ogni scheda indica se sta lavorando o aspetta la tua
  risposta. Ctrl+N ne apre una nuova, Ctrl+W o il clic centrale la chiude.
- **Le trascrizioni lunghe si aprono subito**: le trascrizioni si leggono dalla fine, una
  pagina alla volta, e nella pagina ci sono solo i messaggi visibili. Le parti precedenti si
  caricano mentre scorri verso l'alto, comprese quelle prima di un `/clear`.

### La chat
- **Vere CLI, chat sopra**: i nuovi messaggi vengono digitati nel vero `claude` o `codex`
  interattivo in esecuzione in un terminale; la chat rispecchia la trascrizione, gli hook e lo
  schermo.
- **Passaggi degli strumenti raggruppati e leggibili**: letture, ricerche, modifiche, comandi e
  piani si riducono a una sola riga ("5 passaggi · Read · Grep · Edit · Bash") che si apre in
  ogni passaggio, con il comando, il suo output e le differenze di ogni modifica.
- **Markdown** con blocchi di codice, tabelle, elenchi e link, e un pulsante per copiare i
  messaggi.
- **Schede di permesso**: quando l'agente vuole eseguire un comando o modificare un file, hai
  *Consenti*, *Consenti sempre* e *Nega* (con un motivo facoltativo), con il comando o le
  differenze esatti.
- **Schede di domanda**: quando l'agente ti chiede qualcosa, le sue scelte diventano pulsanti
  (scelta singola o multipla, più una risposta libera).
- **Domande del terminale nella chat**: i menu di accesso, la scelta del tema
  e ogni altro menu che la CLI mostra sullo schermo diventano
  una scheda con pulsanti o un campo di testo. I link di accesso e i codici del dispositivo
  hanno un pulsante per copiarli. Non serve mai guardare il terminale, ma è a un clic di
  distanza (interruttore **Chat / Terminal**) quando vuoi.
  La fiducia nella cartella della sessione e, per Codex, i nuovi hook e la sandbox predefinita
  li conferma GodCLI: una nuova sessione non si ferma a chiedere.
- **Campo di scrittura**: Invio invia, Maiusc+Invio va a capo, gli elenchi puntati e numerati
  continuano da soli, `/clear` svuota il contesto, e modello e livello di ragionamento si
  scelgono da un menu.
- **Allegati e immagini**: trascina o incolla file e schermate; le immagini nella trascrizione
  si vedono nel testo e si aprono a grandezza naturale.
- **Subagenti**: il lavoro dei subagenti è elencato sotto il passaggio che l'ha avviato e si
  apre con i suoi messaggi.
- **Stato in tempo reale**: *Inattivo*, *In lavoro*, *In attesa di te* su ogni sessione e
  scheda, così vedi subito quale ha bisogno di una risposta.

### Quattro agenti, un solo posto
- **Claude Code, Codex, Cursor e OpenCode affiancati**, ognuno con il suo colore, nella stessa
  lista; un agente non installato mostra il link alla sua pagina ufficiale.
- **Cambio di agente con passaggio di consegne**: sposta una conversazione da un agente a un
  altro; GodCLI scrive un riassunto del lavoro fatto finora e avvia l'altro agente con quello,
  nella stessa cartella.
- **Pannello Agenti**: vedi quali CLI sono installate e la loro versione, installale o
  aggiornale con un clic, e guarda i modelli offerti da ciascuna.
- **Account**: più account Claude e Codex, ognuno in una cartella sua; le nuove sessioni
  partono con quello attivo, quelle vecchie riprendono con l'account con cui sono nate.
- **Permessi, server MCP e skill** di ogni agente, per te o per un progetto, modificati sul
  posto senza toccare il resto della configurazione della CLI (resta una copia .bak).
- **Code Mode** di Claude, per tutte le nuove sessioni o una sessione alla volta, e i **mod**
  di Claude attivati e disattivati dal pannello.
- **Server MCP delle sessioni**: ogni sessione può elencare progetti e sessioni, aprirne o
  avviarne un'altra e consegnarle un messaggio (niente eliminazioni).

### Area di lavoro
- **File**: l'albero del progetto con un filtro, nuovi file e cartelle, rinomina, Cestino,
  caricamenti, copia percorso e *Mostra in Esplora risorse*.
- **Editor**: CodeMirror con i colori della sintassi, Ctrl+S, segno delle modifiche non salvate,
  avviso se il file cambia sul disco, anteprime di Markdown e immagini. I percorsi nella chat
  aprono il file alla riga giusta.
- **Ricerca**: Ctrl+P apre un file per nome, Ctrl+Maiusc+F cerca nel contenuto (con ripgrep se
  c'è), rispettando .gitignore.
- **Compiti**: la bacheca task-master del progetto (Alt+4), con trascinamento tra le colonne,
  elenco ordinabile, il prossimo compito da fare e *Avvia in chat*; configurazione e lettura del
  PRD usano il task-master che hai installato.
- **Git**: modifiche con le differenze colorate, prepara, togli, scarta, commit, cronologia a
  pagine con le differenze di ogni commit, rami, fetch, pull in avanzamento rapido e push (mai
  forzato). GodCLI non esegue hook di git né comandi presi dalla configurazione del repository.

### Altro nella chat
- **Messaggi in coda**: scrivi mentre l'agente lavora; i messaggi aspettano sopra il campo, si
  modificano e si riordinano, e partono in ordine a fine turno. Le bozze ti seguono tra i
  dispositivi.
- **Messaggi programmati** per una data e un'ora; uno scaduto mentre GodCLI era chiuso parte
  all'avvio successivo, segnato come in ritardo.
- **Domande a lato**: chiedi qualcosa su una sessione senza interromperla; l'agente risponde in
  sola lettura e la domanda non entra nella conversazione.
- **Voce**: dettatura e lettura ad alta voce delle risposte con qualsiasi servizio compatibile
  OpenAI.
- **Coda dei lavori**: che cosa fa ogni sessione di un progetto e che cosa aspetta te, con pausa
  e ripresa di ogni compito.
- **Chiavi API e API per agenti**: i programmi su questo computer possono avviare un messaggio in
  una sessione e leggerne la risposta. I **webhook** inviano le notifiche, firmate con
  HMAC-SHA256.
- **Plugin** installati da un indirizzo git, mostrati in un riquadro isolato, con un loro server.
- **Browser per gli agenti**: Claude e Codex possono aprire e guidare il Chrome o l'Edge già
  installati (navigare, leggere la pagina, cliccare, scrivere, compilare moduli, caricare file,
  catture), ogni sessione con un profilo separato dal tuo. Il pannello Browser mostra la pagina
  dal vivo; puoi cliccare e scrivere, per esempio per accedere tu stesso, e fermare ogni sessione.
- **Editor di immagini prima dell'invio**: ritaglia, ruota, disegna, frecce, rettangoli,
  evidenziatore, testo, sfoca o pixela ciò che deve restare privato, con annulla. Il
  visualizzatore ingrandisce, sposta, copia e scarica, e passa tra le immagini di un messaggio.

### Telefono, notifiche e aggiornamenti
- **Accesso remoto** tramite un tunnel Cloudflare sul tuo dominio, configurato da un pannello
  in tre passaggi, oppure tramite **Tailscale**, visibile solo nella tua tailnet (mai Funnel);
  vedi [più sotto](#accesso-remoto-dal-telefono).
- **Importazione da CodeCLI e CloudCLI**: nomi, fissati, archivio, progetti aggiunti, aspetto,
  lingua, messaggi programmati non ancora inviati, webhook e impostazioni della voce, letti senza
  toccare i file del vecchio programma. Rifarla non aggiunge nulla.
- **App Android** abbinata con un codice QR, con **notifiche push** quando un agente chiede un
  permesso, ha bisogno di te o finisce un turno lungo.
- **Aggiornamenti automatici** del programma e dell'app Android, firmati e verificati.

### Comodità
- **Tema chiaro e scuro**, che segue Windows.
- **Cinque lingue**: English, Italiano, Français, Español, Deutsch.
- **Pensato per la tastiera**: tavolozza Ctrl+K, Ctrl+N nuova sessione, **?** mostra tutte le
  scorciatoie.
- **Adattabile**: la stessa interfaccia funziona nella finestra, in un browser e su un telefono.

## Schermate

| | |
|---|---|
| ![Schermata iniziale](docs/screenshots/home.png) | ![Sessione Codex, tema chiaro](docs/screenshots/codex-light.png) |
| **Schermata iniziale**: ogni progetto e sessione recente. | **Codex** nel tema chiaro, con i passaggi aperti. |
| ![Tavolozza dei comandi](docs/screenshots/palette.png) | ![Accesso remoto](docs/screenshots/remote.png) |
| **Tavolozza dei comandi** (Ctrl+K): sessioni, progetti, comandi. | **Accesso remoto**: configurazione del tunnel in tre passaggi. |
| ![File](docs/screenshots/files.png) | ![Git](docs/screenshots/git.png) |
| **File**: l'albero del progetto e l'editor. | **Git**: modifiche, cronologia e rami. |

*Le schermate usano progetti inventati.*

## Installazione

1. Scarica `godcli-windows-amd64.exe` dall'
   [ultima versione](https://github.com/giorgiomanieri/GodCLI/releases/latest).
2. Eseguilo: installa GodCLI per il tuo utente Windows, con un collegamento sul desktop e uno
   nel menu Start, e lo apre. Windows potrebbe chiedere una conferma, perché il programma non è
   firmato con un certificato Microsoft.
3. Al primo avvio, crea l'account locale che protegge GodCLI (esiste solo su questo computer).

Requisiti:
- Windows 10 o 11 (64 bit). WebView2 fa parte di Windows 11; su Windows 10 si installa con
  Edge.
- Il tuo account Claude e/o ChatGPT. Quello che serve agli agenti e manca (Git per Windows,
  [Claude Code](https://code.claude.com/docs/en/setup), [Codex](https://github.com/openai/codex))
  GodCLI lo scarica dai produttori al primo avvio e lo installa da solo, senza diritti di
  amministratore.

I dati si trovano in `%USERPROFILE%\\.godcli` (un database SQLite, gli allegati, le
impostazioni). Opzioni: `--portable` avvia GodCLI da dove si trova, senza
installarlo; `GODCLI_SETUP=0` non installa nulla per gli agenti; `--server` avvia solo il server (http://127.0.0.1:3021); `GODCLI_HOME` e
`GODCLI_PORT` cambiano la cartella e la porta.

## Accesso remoto dal telefono

GodCLI si può raggiungere dal telefono ovunque, senza aprire porte sul router:

1. Apri **Accesso remoto** (icona del telefono in fondo alla barra laterale).
2. **Installa** `cloudflared` (un clic, tramite winget), **accedi** a Cloudflare e scegli un
   **indirizzo** sotto un dominio tuo registrato lì, come `godcli.example.com`.
3. Installa **GodCLI per Android** (`GodCLI-Android.apk` dalla versione pubblicata) e inquadra
   il codice QR mostrato nel pannello. Il codice di abbinamento vale 5 minuti.

Cosa ottiene il telefono:
- L'interfaccia completa: sessioni, chat, schede di permesso, domande del terminale.
- **Notifiche** quando un agente chiede un permesso, aspetta te o finisce un turno più lungo di
  20 secondi; scompaiono da sole appena rispondi sul computer.

Ogni telefono abbinato è elencato nel pannello con la sua ultima attività e si può scollegare in
qualsiasi momento. I dettagli tecnici sono in [docs/REMOTE.md](docs/REMOTE.md).

## Aggiornamenti

- **Computer**: GodCLI controlla le versioni su GitHub pochi secondi dopo l'avvio e poi ogni
  6 ore. Una nuova versione viene scaricata in background e **verificata con una firma
  Ed25519** prima di essere tenuta. Un avviso propone *Riavvia ora*; altrimenti viene
  installata quando chiudi GodCLI. L'eseguibile precedente viene conservato fino al prossimo
  avvio.
- **Telefono**: l'app controlla all'avvio (al massimo una volta all'ora), scarica il nuovo APK,
  ne verifica lo SHA-256, e Android lo installa solo se è firmato con lo stesso certificato. Si
  può disattivare nelle impostazioni dell'app.

## Sicurezza

- Il server ascolta **solo su 127.0.0.1**. La finestra accede con un token di avvio monouso;
  qualsiasi browser richiede la password dell'account (5 tentativi errati → pausa di 1 minuto).
- I **telefoni** raggiungono GodCLI solo tramite il tunnel e un accesso separato: senza la
  chiave di un telefono abbinato ogni richiesta riceve un 404 vuoto. Attraverso il tunnel, i
  percorsi interni (hook, avvio, creazione dell'account) e le impostazioni dell'accesso remoto
  sono rifiutati, e i cookie della finestra non sono accettati. Le chiavi dei telefoni sono
  salvate come hash.
- **Content-Security-Policy rigorosa**, WebSocket della stessa origine, e ogni percorso di file
  che l'API tocca viene controllato rispetto alle cartelle dei progetti.
- **Gli aggiornamenti sono firmati**: il programma rifiuta ogni eseguibile non firmato con la
  chiave di pubblicazione, e scarica solo da GitHub.
- GodCLI non risponde mai da solo alle domande delle CLI, alle richieste di permesso o agli
  accessi: te li mostra soltanto.

## Prestazioni

| | CodeCLI 1.57 (Electron + Node) | GodCLI |
|---|---|---|
| RAM con la finestra aperta | ~1,1 GB | ~236 MB (server ~55 MB + WebView2) |
| Download | ~180 MB di installatore | 22,0 MB di eseguibile |
| Dipendenze in esecuzione | Node.js, node_modules | nessuna |

Le trascrizioni non vengono mai caricate per intero: GodCLI tiene solo un indice di posizioni e
legge la pagina che stai guardando.

## Compilare dal codice sorgente

Servono Go 1.27+ e Node.js (solo per compilare l'interfaccia).

```bash
cd web && npm ci && npm run build && cd ..
go build -trimpath -ldflags "-s -w -H windowsgui" -o bin/godcli.exe ./cmd/godcli
go test ./...
```

L'app Android è in `android/` (Kotlin, Gradle); `node scripts/build-android.mjs` compila l'APK
firmato. L'interfaccia è Solid + TypeScript (`web/`), incorporata nell'eseguibile.

| Cartella | Cosa contiene |
|---|---|
| `cmd/godcli` | punto di ingresso, finestra, icona |
| `internal/chat` | sessioni sulle vere CLI, hook, permessi, domande del terminale |
| `internal/screen` | emulatore di terminale che legge menu, campi e link dallo schermo |
| `internal/transcript`, `internal/catalog` | trascrizioni lette a pagine, indice di progetti e sessioni |
| `internal/terminals` | terminali ConPTY |
| `internal/cloudrun` | comandi eseguiti nella sessione cloud di Claude di un progetto ([doc](docs/CLOUD-RUNS.md)) |
| `internal/remote`, `internal/phones` | tunnel Cloudflare, abbinamento dei telefoni, Web Push |
| `internal/update` | aggiornamento automatico firmato |
| `internal/server` | API HTTP e WebSocket, accesso dal tunnel |
| `web/` | l'interfaccia |
| `android/` | l'app per il telefono |

## Pubblicare una versione

`node scripts/release.mjs 0.2.0 --notes "Cosa è cambiato"` collauda, compila e firma
l'eseguibile, compila l'app Android e pubblica una versione su GitHub con
`godcli-windows-amd64.exe`, il suo `.sig`, `GodCLI-Android.apk`, `GodCLI-Android.json` e
`SHA256SUMS.txt`. La chiave di pubblicazione sta fuori dal repository
(`~/.godcli-signing`, creata da `scripts/release-key.mjs`).

## Licenza

GodCLI è software libero con licenza **GNU AGPL-3.0-or-later**: vedi [LICENSE](LICENSE) e
[NOTICE](NOTICE). Claude Code e Codex sono prodotti di Anthropic e OpenAI; GodCLI è un progetto
indipendente e non è affiliato a nessuna delle due.
