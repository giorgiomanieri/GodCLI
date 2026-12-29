package extras

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
)

// Limits of the message features.
const (
	MaxText        = 100000
	MaxQueue       = 50
	MaxScheduled   = 200
	MaxAhead       = 366 * 24 * time.Hour
	MaxDraftKey    = 600
	LateAfter      = time.Minute
	sendTimeout    = 90 * time.Second
	failurePause   = time.Minute
	dispatchPeriod = 5 * time.Second
	// AfterTurnLimit is how long a message of another session waits for the end of a turn: one
	// may last hours. Then it goes into the running turn.
	AfterTurnLimit = 2 * time.Minute
)

// Errors of the message features; the routes turn them into codes.
var (
	ErrEmpty      = errors.New("the message is empty")
	ErrTooLong    = errors.New("the message is too long")
	ErrQueueFull  = errors.New("too many queued messages for this session")
	ErrTooMany    = errors.New("too many scheduled messages")
	ErrBadTime    = errors.New("the time is in the past or more than a year ahead")
	ErrNotFound   = errors.New("not found")
	ErrNotPending = errors.New("the message was already sent or cancelled")
	ErrBadOrder   = errors.New("the order must list every queued message once")
)

// Sender is what the block needs of the chat runtime.
type Sender interface {
	Send(ctx context.Context, r chat.SendRequest) (string, string, error)
	TerminalOf(provider, sessionID string) string
}

// Queued is a message waiting for the session's turn to end.
type Queued struct {
	ID        int64    `json:"id"`
	Provider  string   `json:"provider"`
	SessionID string   `json:"sessionId"`
	Text      string   `json:"text"`
	Images    []string `json:"images"`
	CreatedAt string   `json:"createdAt"`
	// AfterAnswer: it goes into the running turn as soon as the session no longer waits for the person.
	AfterAnswer bool `json:"afterAnswer,omitempty"`
	// Limited: it goes at the end of the turn, or into it after AfterTurnLimit.
	Limited bool `json:"limited,omitempty"`
}

// Scheduled is a message to send at a time.
type Scheduled struct {
	ID        int64  `json:"id"`
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	At        string `json:"at"`
	// Status is pending, sending, sent, failed or cancelled.
	Status string `json:"status"`
	// Late: its time passed while GodCLI was closed; it went at the start.
	Late      bool   `json:"late"`
	Error     string `json:"error,omitempty"`
	CreatedAt string `json:"createdAt"`
	SentAt    string `json:"sentAt,omitempty"`
}

// Messages keeps the queued, scheduled and draft messages and sends them.
type Messages struct {
	DB       *sql.DB
	Sessions *Sessions
	Activity *Activity
	Chat     Sender
	// Broadcast tells the interfaces something changed (nil: nobody).
	Broadcast func(map[string]any)

	now  func() time.Time
	wake chan struct{}

	mu       sync.Mutex
	sending  map[Key]bool
	failures map[Key]failure
	// midTurn holds the queued messages that may go into a running turn, and from when (zero: as
	// soon as the session waits for nobody). In memory: after a restart no turn runs, and they go
	// as the others.
	midTurn map[int64]time.Time
}

type failure struct {
	until time.Time
	err   string
}

// NewMessages returns the service; call Run to send.
func NewMessages(db *sql.DB, sessions *Sessions, activity *Activity, sender Sender) *Messages {
	m := &Messages{DB: db, Sessions: sessions, Activity: activity, Chat: sender, now: time.Now,
		wake: make(chan struct{}, 1), sending: map[Key]bool{}, failures: map[Key]failure{}, midTurn: map[int64]time.Time{}}
	return m
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func iso(msec int64) string {
	if msec == 0 {
		return ""
	}
	return time.UnixMilli(msec).UTC().Format(time.RFC3339)
}

func (m *Messages) announce(topic string, k Key, extra map[string]any) {
	if m.Broadcast == nil {
		return
	}
	e := map[string]any{"type": "extras", "topic": topic, "provider": k.Provider, "sessionId": k.Session}
	for a, b := range extra {
		e[a] = b
	}
	m.Broadcast(e)
}

// Wake makes the sender look for messages to send now.
func (m *Messages) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func cleanText(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return "", ErrEmpty
	}
	if len(s) > MaxText {
		return "", ErrTooLong
	}
	return s, nil
}

// --- queue ---

// Queue lists a session's queued messages in order.
func (m *Messages) Queue(ctx context.Context, userID int64, k Key) ([]Queued, error) {
	rows, err := m.DB.QueryContext(ctx, `SELECT id, text, images, created_at FROM extras_queue
		WHERE user_id = ? AND provider = ? AND session_id = ? ORDER BY position, id`, userID, k.Provider, k.Session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Queued{}
	for rows.Next() {
		q := Queued{Provider: k.Provider, SessionID: k.Session, Images: []string{}}
		var images string
		var created int64
		if err := rows.Scan(&q.ID, &q.Text, &images, &created); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(images), &q.Images)
		q.CreatedAt = iso(created)
		m.mu.Lock()
		if from, ok := m.midTurn[q.ID]; ok {
			q.AfterAnswer, q.Limited = from.IsZero(), !from.IsZero()
		}
		m.mu.Unlock()
		out = append(out, q)
	}
	return out, rows.Err()
}

// QueueError is the last reason a session's queue could not be sent ("" if none).
func (m *Messages) QueueError(k Key) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failures[k].err
}

// Enqueue adds a message at the end of a session's queue.
func (m *Messages) Enqueue(ctx context.Context, userID int64, k Key, text string, images []string) (Queued, error) {
	text, err := cleanText(text)
	if err != nil {
		return Queued{}, err
	}
	if len(images) > 10 {
		return Queued{}, errors.New("at most 10 images per message")
	}
	if images == nil {
		images = []string{}
	}
	cwd, err := m.Sessions.Cwd(ctx, k.Provider, k.Session)
	if err != nil {
		return Queued{}, err
	}
	var n, last int64
	if err := m.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(position), 0) FROM extras_queue WHERE provider = ? AND session_id = ?`,
		k.Provider, k.Session).Scan(&n, &last); err != nil {
		return Queued{}, err
	}
	if n >= MaxQueue {
		return Queued{}, ErrQueueFull
	}
	data, _ := json.Marshal(images)
	now := ms(m.now())
	res, err := m.DB.ExecContext(ctx, `INSERT INTO extras_queue (user_id, provider, session_id, cwd, text, images, position, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, userID, k.Provider, k.Session, cwd, text, string(data), last+1, now)
	if err != nil {
		return Queued{}, err
	}
	id, _ := res.LastInsertId()
	m.announce("queue", k, nil)
	m.Wake()
	return Queued{ID: id, Provider: k.Provider, SessionID: k.Session, Text: text, Images: images, CreatedAt: iso(now)}, nil
}

// EnqueueAfterAnswer is Enqueue for a message to a session that waits for the person: it goes into
// the running turn once they have answered, not at its end.
func (m *Messages) EnqueueAfterAnswer(ctx context.Context, userID int64, k Key, text string) (Queued, error) {
	return m.enqueueMidTurn(ctx, userID, k, text, time.Time{})
}

// EnqueueLimited is Enqueue for a message that waits for the end of the turn, but no longer than
// AfterTurnLimit.
func (m *Messages) EnqueueLimited(ctx context.Context, userID int64, k Key, text string) (Queued, error) {
	return m.enqueueMidTurn(ctx, userID, k, text, m.now().Add(AfterTurnLimit))
}

func (m *Messages) enqueueMidTurn(ctx context.Context, userID int64, k Key, text string, from time.Time) (Queued, error) {
	q, err := m.Enqueue(ctx, userID, k, text, nil)
	if err != nil {
		return q, err
	}
	m.mu.Lock()
	m.midTurn[q.ID] = from
	m.mu.Unlock()
	q.AfterAnswer, q.Limited = from.IsZero(), !from.IsZero()
	m.announce("queue", k, nil)
	m.Wake() // answered meanwhile
	return q, nil
}

// EditQueued changes a queued message's text.
func (m *Messages) EditQueued(ctx context.Context, userID, id int64, text string) (Queued, error) {
	text, err := cleanText(text)
	if err != nil {
		return Queued{}, err
	}
	var q Queued
	var images string
	var created int64
	err = m.DB.QueryRowContext(ctx, `SELECT provider, session_id, images, created_at FROM extras_queue WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&q.Provider, &q.SessionID, &images, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Queued{}, ErrNotFound
	}
	if err != nil {
		return Queued{}, err
	}
	if _, err := m.DB.ExecContext(ctx, `UPDATE extras_queue SET text = ? WHERE id = ? AND user_id = ?`, text, id, userID); err != nil {
		return Queued{}, err
	}
	q.ID, q.Text, q.CreatedAt = id, text, iso(created)
	_ = json.Unmarshal([]byte(images), &q.Images)
	if q.Images == nil {
		q.Images = []string{}
	}
	m.announce("queue", Key{q.Provider, q.SessionID}, nil)
	return q, nil
}

// DeleteQueued removes a queued message.
func (m *Messages) DeleteQueued(ctx context.Context, userID, id int64) error {
	var k Key
	err := m.DB.QueryRowContext(ctx, `SELECT provider, session_id FROM extras_queue WHERE id = ? AND user_id = ?`, id, userID).Scan(&k.Provider, &k.Session)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := m.DB.ExecContext(ctx, `DELETE FROM extras_queue WHERE id = ? AND user_id = ?`, id, userID); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.midTurn, id)
	m.mu.Unlock()
	m.announce("queue", k, nil)
	return nil
}

// Reorder sets the order of a session's queue; ids must list each queued message once.
func (m *Messages) Reorder(ctx context.Context, userID int64, k Key, ids []int64) ([]Queued, error) {
	cur, err := m.Queue(ctx, userID, k)
	if err != nil {
		return nil, err
	}
	if len(ids) != len(cur) {
		return nil, ErrBadOrder
	}
	have := map[int64]bool{}
	for _, q := range cur {
		have[q.ID] = true
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !have[id] || seen[id] {
			return nil, ErrBadOrder
		}
		seen[id] = true
	}
	tx, err := m.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE extras_queue SET position = ? WHERE id = ? AND user_id = ?`, i+1, id, userID); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m.announce("queue", k, nil)
	return m.Queue(ctx, userID, k)
}

// --- scheduled ---

func scanScheduled(rows *sql.Rows) ([]Scheduled, error) {
	defer rows.Close()
	out := []Scheduled{}
	for rows.Next() {
		var s Scheduled
		var due, created, sent int64
		var late int
		if err := rows.Scan(&s.ID, &s.Provider, &s.SessionID, &s.Text, &due, &s.Status, &late, &s.Error, &created, &sent); err != nil {
			return nil, err
		}
		s.At, s.CreatedAt, s.SentAt, s.Late = iso(due), iso(created), iso(sent), late != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

const scheduledCols = `id, provider, session_id, text, due_at, status, late, error, created_at, sent_at`

// ScheduledFor lists a session's pending messages, and those that went late or
// failed and were not dismissed yet; with an empty key, every pending one.
func (m *Messages) ScheduledFor(ctx context.Context, userID int64, k Key) ([]Scheduled, error) {
	var rows *sql.Rows
	var err error
	if k.Session == "" {
		rows, err = m.DB.QueryContext(ctx, `SELECT `+scheduledCols+` FROM extras_scheduled
			WHERE user_id = ? AND status IN ('pending', 'sending') ORDER BY due_at LIMIT 500`, userID)
	} else {
		rows, err = m.DB.QueryContext(ctx, `SELECT `+scheduledCols+` FROM extras_scheduled
			WHERE user_id = ? AND provider = ? AND session_id = ?
			AND (status IN ('pending', 'sending') OR (seen = 0 AND (status = 'failed' OR (status = 'sent' AND late = 1))))
			ORDER BY due_at LIMIT 500`, userID, k.Provider, k.Session)
	}
	if err != nil {
		return nil, err
	}
	return scanScheduled(rows)
}

func (m *Messages) scheduled(ctx context.Context, userID, id int64) (Scheduled, error) {
	rows, err := m.DB.QueryContext(ctx, `SELECT `+scheduledCols+` FROM extras_scheduled WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return Scheduled{}, err
	}
	list, err := scanScheduled(rows)
	if err != nil {
		return Scheduled{}, err
	}
	if len(list) == 0 {
		return Scheduled{}, ErrNotFound
	}
	return list[0], nil
}

func (m *Messages) checkTime(at time.Time) error {
	now := m.now()
	if at.Before(now.Add(-time.Minute)) || at.After(now.Add(MaxAhead)) {
		return ErrBadTime
	}
	return nil
}

// Schedule records a message to send to a session at a time.
func (m *Messages) Schedule(ctx context.Context, userID int64, k Key, text string, at time.Time) (Scheduled, error) {
	text, err := cleanText(text)
	if err != nil {
		return Scheduled{}, err
	}
	if err := m.checkTime(at); err != nil {
		return Scheduled{}, err
	}
	cwd, err := m.Sessions.Cwd(ctx, k.Provider, k.Session)
	if err != nil {
		return Scheduled{}, err
	}
	var n int
	if err := m.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM extras_scheduled WHERE user_id = ? AND status = 'pending'`, userID).Scan(&n); err != nil {
		return Scheduled{}, err
	}
	if n >= MaxScheduled {
		return Scheduled{}, ErrTooMany
	}
	res, err := m.DB.ExecContext(ctx, `INSERT INTO extras_scheduled (user_id, provider, session_id, cwd, text, due_at, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 'pending', ?)`, userID, k.Provider, k.Session, cwd, text, ms(at), ms(m.now()))
	if err != nil {
		return Scheduled{}, err
	}
	id, _ := res.LastInsertId()
	m.announce("scheduled", k, nil)
	m.Wake()
	return m.scheduled(ctx, userID, id)
}

// EditScheduled changes a pending message's text and/or time.
func (m *Messages) EditScheduled(ctx context.Context, userID, id int64, text *string, at *time.Time) (Scheduled, error) {
	s, err := m.scheduled(ctx, userID, id)
	if err != nil {
		return s, err
	}
	if s.Status != "pending" {
		return s, ErrNotPending
	}
	if text != nil {
		t, err := cleanText(*text)
		if err != nil {
			return s, err
		}
		if _, err := m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET text = ? WHERE id = ? AND status = 'pending'`, t, id); err != nil {
			return s, err
		}
	}
	if at != nil {
		if err := m.checkTime(*at); err != nil {
			return s, err
		}
		if _, err := m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET due_at = ?, late = 0 WHERE id = ? AND status = 'pending'`, ms(*at), id); err != nil {
			return s, err
		}
	}
	m.announce("scheduled", Key{s.Provider, s.SessionID}, nil)
	m.Wake()
	return m.scheduled(ctx, userID, id)
}

// CancelScheduled cancels a pending message, or dismisses the notice of one
// that went late or failed.
func (m *Messages) CancelScheduled(ctx context.Context, userID, id int64) error {
	s, err := m.scheduled(ctx, userID, id)
	if err != nil {
		return err
	}
	switch s.Status {
	case "pending":
		res, err := m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET status = 'cancelled' WHERE id = ? AND status = 'pending'`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotPending
		}
	case "sending":
		return ErrNotPending
	default:
		if _, err := m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET seen = 1 WHERE id = ?`, id); err != nil {
			return err
		}
	}
	m.announce("scheduled", Key{s.Provider, s.SessionID}, nil)
	return nil
}

// --- drafts ---

// Draft returns what was typed in a composer and not sent ("" if nothing).
func (m *Messages) Draft(ctx context.Context, userID int64, key string) (string, string, error) {
	var text string
	var updated int64
	err := m.DB.QueryRowContext(ctx, `SELECT text, updated_at FROM extras_drafts WHERE user_id = ? AND key = ?`, userID, key).Scan(&text, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return text, iso(updated), err
}

// SaveDraft keeps a composer's text; an empty text deletes the draft.
func (m *Messages) SaveDraft(ctx context.Context, userID int64, key, text string) error {
	if key == "" || len(key) > MaxDraftKey {
		return errors.New("invalid draft key")
	}
	if len(text) > MaxText {
		return ErrTooLong
	}
	if strings.TrimSpace(text) == "" {
		_, err := m.DB.ExecContext(ctx, `DELETE FROM extras_drafts WHERE user_id = ? AND key = ?`, userID, key)
		return err
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO extras_drafts (user_id, key, text, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id, key) DO UPDATE SET text = excluded.text, updated_at = excluded.updated_at`, userID, key, text, ms(m.now()))
	return err
}

// --- sending ---

// Renamed moves what waits for a session to its new id (after /clear).
func (m *Messages) Renamed(from, to Key) {
	ctx := context.Background()
	_, _ = m.DB.ExecContext(ctx, `UPDATE extras_queue SET session_id = ? WHERE provider = ? AND session_id = ?`, to.Session, from.Provider, from.Session)
	_, _ = m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET session_id = ? WHERE provider = ? AND session_id = ? AND status = 'pending'`,
		to.Session, from.Provider, from.Session)
	m.announce("queue", to, nil)
	m.announce("scheduled", to, nil)
}

// Start prepares the tables after a start: a send cut by the last exit is not
// tried again (it may have gone), and messages whose time passed while GodCLI
// was closed are marked late. It returns how many are late.
func (m *Messages) Start(ctx context.Context) int {
	_, _ = m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET status = 'failed', error = 'interrupted by the last exit' WHERE status = 'sending'`)
	res, err := m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET late = 1 WHERE status = 'pending' AND due_at < ?`, ms(m.now().Add(-LateAfter)))
	_, _ = m.DB.ExecContext(ctx, `DELETE FROM extras_drafts WHERE updated_at < ?`, ms(m.now().Add(-90*24*time.Hour)))
	_, _ = m.DB.ExecContext(ctx, `DELETE FROM extras_scheduled WHERE status IN ('sent', 'cancelled', 'failed') AND created_at < ?`, ms(m.now().Add(-30*24*time.Hour)))
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		slog.Warn("scheduled messages are late: their time passed while GodCLI was closed", "count", n)
	}
	return int(n)
}

// Run sends the due messages until ctx ends.
func (m *Messages) Run(ctx context.Context) {
	m.Start(ctx)
	t := time.NewTicker(dispatchPeriod)
	defer t.Stop()
	m.Dispatch(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wake:
		}
		m.Dispatch(ctx)
	}
}

type job struct {
	k         Key
	scheduled int64
	queued    int64
}

// Dispatch starts sending, for each idle session, its next due message:
// a scheduled one first, then the head of its queue. One at a time per session.
// A session that works gets the messages that only waited for an answer of the person, or that
// waited for the end of its turn long enough.
func (m *Messages) Dispatch(ctx context.Context) {
	now := m.now()
	jobs := map[Key]*job{}
	ripe := map[Key]int64{} // the first message of each queue that goes mid-turn
	rows, err := m.DB.QueryContext(ctx, `SELECT id, provider, session_id FROM extras_scheduled WHERE status = 'pending' AND due_at <= ? ORDER BY due_at, id`, ms(now))
	if err == nil {
		for rows.Next() {
			var id int64
			var k Key
			if rows.Scan(&id, &k.Provider, &k.Session) == nil && jobs[k] == nil {
				jobs[k] = &job{k: k, scheduled: id}
			}
		}
		rows.Close()
	}
	rows, err = m.DB.QueryContext(ctx, `SELECT id, provider, session_id FROM extras_queue ORDER BY position, id`)
	if err == nil {
		for rows.Next() {
			var id int64
			var k Key
			if rows.Scan(&id, &k.Provider, &k.Session) != nil {
				continue
			}
			if jobs[k] == nil {
				jobs[k] = &job{k: k, queued: id}
			}
			m.mu.Lock()
			if from, ok := m.midTurn[id]; ok && ripe[k] == 0 && !now.Before(from) {
				ripe[k] = id
			}
			m.mu.Unlock()
		}
		rows.Close()
	}
	for k, j := range jobs {
		if m.Chat != nil && m.Chat.TerminalOf(k.Provider, k.Session) == "" && !m.recentlySent(k) {
			// Its CLI is not open: nothing can be running there.
			m.Activity.Forget(k)
		}
		midTurn := ripe[k] != 0 && (m.Activity.InTurn(k) || m.freed(k))
		if midTurn {
			j = &job{k: k, queued: ripe[k]}
		}
		m.mu.Lock()
		f := m.failures[k]
		blocked := m.sending[k] || now.Before(f.until)
		if !blocked && (midTurn || !m.Activity.Busy(k)) {
			m.sending[k] = true
		} else {
			blocked = true
		}
		m.mu.Unlock()
		if blocked {
			continue
		}
		go func(j *job) {
			defer func() {
				m.mu.Lock()
				delete(m.sending, j.k)
				more := len(m.midTurn) > 0
				m.mu.Unlock()
				if more {
					m.Wake()
				}
			}()
			if j.scheduled != 0 {
				m.sendScheduled(ctx, j.k, j.scheduled)
			} else {
				m.sendQueued(ctx, j.k, j.queued)
			}
		}(j)
	}
}

// freed lets a session that waits on a question to the person go on without the answer, so that it
// can read a message. False when it waits on something else, or on nothing.
func (m *Messages) freed(k Key) bool {
	p, ok := m.Chat.(interface {
		PostponeQuestions(provider, sessionID string) bool
	})
	return ok && m.Activity.Working(k) && p.PostponeQuestions(k.Provider, k.Session)
}

func (m *Messages) recentlySent(k Key) bool { return m.Activity.Busy(k) && !m.Activity.Working(k) }

func (m *Messages) deliver(ctx context.Context, k Key, cwd, text string, images []string) error {
	if m.Chat == nil {
		return errors.New("the chat is not available")
	}
	sctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	m.Activity.Sent(k)
	_, _, err := m.Chat.Send(sctx, chat.SendRequest{Provider: k.Provider, SessionID: k.Session, Cwd: cwd, Text: text, Images: images})
	return err
}

func (m *Messages) sendScheduled(ctx context.Context, k Key, id int64) {
	res, err := m.DB.ExecContext(ctx, `UPDATE extras_scheduled SET status = 'sending' WHERE id = ? AND status = 'pending'`, id)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	var cwd, text string
	var late int
	if err := m.DB.QueryRowContext(ctx, `SELECT cwd, text, late FROM extras_scheduled WHERE id = ?`, id).Scan(&cwd, &text, &late); err != nil {
		return
	}
	if err := m.deliver(ctx, k, cwd, text, nil); err != nil {
		_, _ = m.DB.ExecContext(context.Background(), `UPDATE extras_scheduled SET status = 'failed', error = ? WHERE id = ?`, Cut(err.Error(), 300), id)
		m.announce("scheduled", k, map[string]any{"error": err.Error()})
		return
	}
	_, _ = m.DB.ExecContext(context.Background(), `UPDATE extras_scheduled SET status = 'sent', sent_at = ? WHERE id = ?`, ms(m.now()), id)
	m.announce("scheduled", k, map[string]any{"sent": id, "late": late != 0})
}

func (m *Messages) sendQueued(ctx context.Context, k Key, id int64) {
	var userID, created, position int64
	var cwd, text, images string
	err := m.DB.QueryRowContext(ctx, `SELECT user_id, cwd, text, images, created_at, position FROM extras_queue WHERE id = ?`, id).
		Scan(&userID, &cwd, &text, &images, &created, &position)
	if err != nil {
		return
	}
	res, err := m.DB.ExecContext(ctx, `DELETE FROM extras_queue WHERE id = ?`, id)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	var list []string
	_ = json.Unmarshal([]byte(images), &list)
	if err := m.deliver(ctx, k, cwd, text, list); err != nil {
		// Back at the head of the queue; tried again after a pause.
		_, _ = m.DB.ExecContext(context.Background(), `INSERT INTO extras_queue (id, user_id, provider, session_id, cwd, text, images, position, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, userID, k.Provider, k.Session, cwd, text, images, position, created)
		m.mu.Lock()
		m.failures[k] = failure{until: m.now().Add(failurePause), err: Cut(err.Error(), 300)}
		m.mu.Unlock()
		m.announce("queue", k, map[string]any{"error": err.Error()})
		return
	}
	m.mu.Lock()
	delete(m.failures, k)
	delete(m.midTurn, id)
	m.mu.Unlock()
	m.announce("queue", k, map[string]any{"sent": id})
}
