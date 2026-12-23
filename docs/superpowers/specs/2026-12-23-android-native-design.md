# App Android nativa (disegno approvato il 23/12)

## Perché
L'app di oggi mostra la pagina web del computer. Serve un'app vera, stile chat, minimale, che dia tutto lo schermo alla conversazione. Il computer resta necessario: le sessioni girano lì.

## Approcci considerati
1. Schermate native che usano le API di GodCLI (scelto): tastiera, scorrimento e tasto indietro da app vera; più lavoro, ogni modifica grafica richiede un APK.
2. Pagina mobile dedicata dentro la WebView: meno lavoro, ma resta una pagina.

## Schermate
- Chat: barra sottile (menu, nome sessione, led). Solo testo dei messaggi (utente in fumetto a destra, risposta a tutta larghezza, markdown). Niente comandi, strumenti, compiti, terminale, schede. "Sta lavorando" con indicatore. Invia; Ferma solo mentre lavora; si può inviare durante il turno. Tocco su un messaggio: solo l'ora (con la data se di un altro giorno), secondo tocco la nasconde; link e immagini aprono il loro contenuto.
- Domande (AskUserQuestion): riquadro nella chat, testo intero, una domanda alla volta (Avanti/Indietro), "Altra risposta", immagini/filmati solo se nominati dall'agente nella domanda (GET /api/question-images, come web/src/questionImages.ts). Autorizzazioni: Consenti/No con "Mostra dettagli". Dopo la risposta il riquadro resta con le scelte (GET /api/sessions/{p}/{id}/questions). Anche le domande del terminale (/api/chat/questions/{id}).
- Barra laterale: sessioni per progetto, annidate con freccia, linea verticale e conteggio; il led del gruppo chiuso prende quello di una figlia (arancione prima di viola); archiviate nascoste; cerca, nuova sessione (+, scelta del progetto); in fondo Utilizzo e ingranaggio.
- Led: viola lampeggiante = lavora; arancione lampeggiante = aspetta te; verde = pronta; grigio = chiusa o nuova.
- Utilizzo: solo i limiti del piano per Claude Code e Codex (percentuale, barra, quando riparte).
- Immagini/filmati nella chat: miniature grandi, filmato riproducibile; a tutto schermo con scorrimento, zoom, scarica. I file citati nel blocco `allegati` diventano schede o miniature, mai testo grezzo.
- Allegati: tasto + (fotocamera, foto e filmati, file), miniature rimovibili prima dell'invio; resta la condivisione da altre app.
- Editor immagini: ritaglia (libero, 1:1, 4:3, 16:9), penna, freccia, riquadro, evidenziatore, testo, sfocatura, pixel, colori, annulla/ripristina, "Fatto". Si apre dall'allegato e con la matita su un'immagine ricevuta.
- Impostazioni: computer collegato e collega un altro, notifiche, blocco app, Aspetto (Sistema/Chiaro/Scuro), versione e aggiornamenti.
- Niente microfono.

## Vincoli
Kotlin, viste Android (niente WebView), minSdk 26. Restano abbinamento col QR, chiave nel keystore, notifiche push che aprono la sessione giusta, blocco app, autoaggiornamento, testi in it/en/fr/de/es. Palette viola chiara e scura di web/src/styles.css. Tasto indietro: chiude menu, foglio, editor o schermo intero prima di uscire.

## Passi
1. Client API + WebSocket eventi, con modelli e test unitari sul parsing.
2. Chat e barra laterale.
3. Domande e autorizzazioni.
4. Allegati, visore, editor.
5. Utilizzo e impostazioni; rimozione del codice WebView; versionCode 3, versionName 2.0.
