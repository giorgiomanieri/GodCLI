package extras

import (
	"context"
	"strings"
	"testing"
	"time"
)

func newMessages(t *testing.T) (*Messages, *fakeSender, *Activity) {
	t.Helper()
	db := openDB(t)
	cwd := t.TempDir()
	addSession(t, db, "claude", "s1", cwd)
	addSession(t, db, "codex", "c1", cwd)
	act := NewActivity()
	f := &fakeSender{terminal: map[string]string{"claude:s1": "t1"}}
	m := NewMessages(db, &Sessions{DB: db}, act, f)
	return m, f, act
}

// dispatchWait runs one dispatch and waits for its sends to finish.
func dispatchWait(t *testing.T, m *Messages) {
	t.Helper()
	m.Dispatch(context.Background())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		n := len(m.sending)
		m.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("dispatch did not finish")
}

func TestQueueCRUDAndOrder(t *testing.T) {
	m, _, _ := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	a, err := m.Enqueue(ctx, 1, k, " primo ", nil)
	if err != nil || a.Text != "primo" {
		t.Fatalf("enqueue: %+v %v", a, err)
	}
	b, _ := m.Enqueue(ctx, 1, k, "secondo", nil)
	c, _ := m.Enqueue(ctx, 1, k, "terzo", nil)
	if _, err := m.Enqueue(ctx, 1, k, "   ", nil); err != ErrEmpty {
		t.Fatalf("empty: %v", err)
	}
	if _, err := m.Enqueue(ctx, 1, k, strings.Repeat("x", MaxText+1), nil); err != ErrTooLong {
		t.Fatalf("too long: %v", err)
	}
	if _, err := m.Enqueue(ctx, 1, Key{"claude", "unknown"}, "x", nil); err != ErrNoSession {
		t.Fatalf("unknown session: %v", err)
	}
	list, err := m.Reorder(ctx, 1, k, []int64{c.ID, a.ID, b.ID})
	if err != nil || list[0].Text != "terzo" || list[2].Text != "secondo" {
		t.Fatalf("reorder: %+v %v", list, err)
	}
	for _, bad := range [][]int64{{a.ID, b.ID}, {a.ID, a.ID, b.ID}, {a.ID, b.ID, 999}} {
		if _, err := m.Reorder(ctx, 1, k, bad); err != ErrBadOrder {
			t.Fatalf("bad order %v: %v", bad, err)
		}
	}
	if q, err := m.EditQueued(ctx, 1, b.ID, "secondo bis"); err != nil || q.Text != "secondo bis" {
		t.Fatalf("edit: %+v %v", q, err)
	}
	if _, err := m.EditQueued(ctx, 2, b.ID, "other user"); err != ErrNotFound {
		t.Fatalf("other user's item: %v", err)
	}
	if err := m.DeleteQueued(ctx, 1, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteQueued(ctx, 1, a.ID); err != ErrNotFound {
		t.Fatalf("second delete: %v", err)
	}
	list, _ = m.Queue(ctx, 1, k)
	if len(list) != 2 {
		t.Fatalf("after delete: %+v", list)
	}
}

func TestQueueFull(t *testing.T) {
	m, _, _ := newMessages(t)
	k := Key{"claude", "s1"}
	for i := 0; i < MaxQueue; i++ {
		if _, err := m.Enqueue(context.Background(), 1, k, "x", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Enqueue(context.Background(), 1, k, "x", nil); err != ErrQueueFull {
		t.Fatalf("full: %v", err)
	}
}

func TestQueueGoesOneMessagePerTurnInOrder(t *testing.T) {
	m, f, act := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	act.Handle(event("activity", "claude", "s1", "working"))
	m.Enqueue(ctx, 1, k, "uno", nil)
	m.Enqueue(ctx, 1, k, "due", nil)
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatalf("sent while working: %v", f.texts())
	}
	act.Handle(event("activity", "claude", "s1", "idle"))
	dispatchWait(t, m)
	if got := f.texts(); len(got) != 1 || got[0] != "uno" {
		t.Fatalf("first turn: %v", got)
	}
	// Just sent: the next waits for that turn, even before its first hook.
	dispatchWait(t, m)
	if len(f.texts()) != 1 {
		t.Fatalf("sent twice in one turn: %v", f.texts())
	}
	if f.sends[0].Cwd == "" {
		t.Fatal("the session's folder should go with the message")
	}
	act.Handle(event("activity", "claude", "s1", "working"))
	act.Handle(event("activity", "claude", "s1", "idle"))
	dispatchWait(t, m)
	if got := f.texts(); len(got) != 2 || got[1] != "due" {
		t.Fatalf("second turn: %v", got)
	}
	if list, _ := m.Queue(ctx, 1, k); len(list) != 0 {
		t.Fatalf("queue not empty: %+v", list)
	}
}

// A message that came while the session asked something goes as soon as the person answers, in the
// same turn; the others still wait for its end.
func TestQueueAfterAnAnswer(t *testing.T) {
	m, f, act := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	woken := 0
	act.OnResumed = func(Key) { woken++ }
	act.Handle(event("activity", "claude", "s1", "working"))
	act.Handle(event("activity", "claude", "s1", "waiting"))
	m.Enqueue(ctx, 1, k, "a fine turno", nil)
	m.EnqueueAfterAnswer(ctx, 1, k, "uno")
	m.EnqueueAfterAnswer(ctx, 1, k, "due")
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatalf("sent while it asks: %v", f.texts())
	}
	if list, _ := m.Queue(ctx, 1, k); len(list) != 3 || list[0].AfterAnswer || !list[1].AfterAnswer {
		t.Fatalf("list: %+v", list)
	}
	act.Handle(event("activity", "claude", "s1", "working"))
	if woken != 1 {
		t.Fatalf("woken %d", woken)
	}
	for range 3 {
		dispatchWait(t, m)
	}
	if got := f.texts(); len(got) != 2 || got[0] != "uno" || got[1] != "due" {
		t.Fatalf("after the answer: %v", got)
	}
	act.Handle(event("activity", "claude", "s1", "idle"))
	dispatchWait(t, m)
	if got := f.texts(); len(got) != 3 || got[2] != "a fine turno" {
		t.Fatalf("at the end: %v", got)
	}
}

// A message of another session waits for the end of the turn only so long; the person's own do.
func TestQueueLimit(t *testing.T) {
	m, f, act := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	at := time.Now()
	m.now = func() time.Time { return at }
	act.Handle(event("activity", "claude", "s1", "working"))
	m.Enqueue(ctx, 1, k, "mio", nil)
	m.EnqueueLimited(ctx, 1, k, "altra sessione")
	at = at.Add(AfterTurnLimit - time.Second)
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatalf("too early: %v", f.texts())
	}
	at = at.Add(time.Second)
	// Not into a permission it waits on.
	act.Handle(event("activity", "claude", "s1", "waiting"))
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatalf("while it waits: %v", f.texts())
	}
	act.Handle(event("activity", "claude", "s1", "working"))
	dispatchWait(t, m)
	dispatchWait(t, m)
	if got := f.texts(); len(got) != 1 || got[0] != "altra sessione" {
		t.Fatalf("after the limit: %v", got)
	}
}

func TestFailedQueuedSendGoesBack(t *testing.T) {
	m, f, _ := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	m.Enqueue(ctx, 1, k, "uno", nil)
	f.fail = errSend
	dispatchWait(t, m)
	list, _ := m.Queue(ctx, 1, k)
	if len(list) != 1 || list[0].Text != "uno" || m.QueueError(k) == "" {
		t.Fatalf("after failure: %+v %q", list, m.QueueError(k))
	}
	// Paused after a failure: not tried again at once.
	f.fail = nil
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatal("tried again without a pause")
	}
}

func TestScheduledSendsWhenDueAndIdle(t *testing.T) {
	m, f, act := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	s, err := m.Schedule(ctx, 1, k, "buongiorno", now.Add(time.Hour))
	if err != nil || s.Status != "pending" || s.At != "2026-12-19T11:00:00Z" {
		t.Fatalf("schedule: %+v %v", s, err)
	}
	if _, err := m.Schedule(ctx, 1, k, "x", now.Add(-time.Hour)); err != ErrBadTime {
		t.Fatalf("past: %v", err)
	}
	if _, err := m.Schedule(ctx, 1, k, "x", now.Add(2*MaxAhead)); err != ErrBadTime {
		t.Fatalf("far: %v", err)
	}
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatal("sent before its time")
	}
	now = now.Add(61 * time.Minute)
	act.Handle(event("activity", "claude", "s1", "working"))
	dispatchWait(t, m)
	if len(f.texts()) != 0 {
		t.Fatal("sent while the session works")
	}
	act.Handle(event("activity", "claude", "s1", "idle"))
	dispatchWait(t, m)
	if got := f.texts(); len(got) != 1 || got[0] != "buongiorno" {
		t.Fatalf("sent: %v", got)
	}
	got, _ := m.scheduled(ctx, 1, s.ID)
	if got.Status != "sent" || got.SentAt == "" || got.Late {
		t.Fatalf("after send: %+v", got)
	}
	if list, _ := m.ScheduledFor(ctx, 1, k); len(list) != 0 {
		t.Fatalf("a message sent on time is not listed: %+v", list)
	}
}

func TestEditCancelAndDismiss(t *testing.T) {
	m, f, _ := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	s, _ := m.Schedule(ctx, 1, k, "x", time.Now().Add(time.Hour))
	nt, at := "nuovo", time.Now().Add(2*time.Hour)
	e, err := m.EditScheduled(ctx, 1, s.ID, &nt, &at)
	if err != nil || e.Text != "nuovo" {
		t.Fatalf("edit: %+v %v", e, err)
	}
	if err := m.CancelScheduled(ctx, 1, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.EditScheduled(ctx, 1, s.ID, &nt, nil); err != ErrNotPending {
		t.Fatalf("edit cancelled: %v", err)
	}
	// A failed one is listed until dismissed.
	f.fail = errSend
	s2, _ := m.Schedule(ctx, 1, k, "y", time.Now())
	dispatchWait(t, m)
	list, _ := m.ScheduledFor(ctx, 1, k)
	if len(list) != 1 || list[0].Status != "failed" || list[0].Error == "" {
		t.Fatalf("failed listed: %+v", list)
	}
	if err := m.CancelScheduled(ctx, 1, s2.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := m.ScheduledFor(ctx, 1, k); len(list) != 0 {
		t.Fatalf("dismissed still listed: %+v", list)
	}
}

func TestLateAtStartAndInterruptedSends(t *testing.T) {
	m, f, _ := newMessages(t)
	ctx := context.Background()
	k := Key{"claude", "s1"}
	s, _ := m.Schedule(ctx, 1, k, "mentre era spento", time.Now())
	m.DB.Exec(`UPDATE extras_scheduled SET due_at = ? WHERE id = ?`, time.Now().Add(-2*time.Hour).UnixMilli(), s.ID)
	cut, _ := m.Schedule(ctx, 1, k, "a metà", time.Now().Add(time.Hour))
	m.DB.Exec(`UPDATE extras_scheduled SET status = 'sending' WHERE id = ?`, cut.ID)
	if n := m.Start(ctx); n != 1 {
		t.Fatalf("late: %d", n)
	}
	if got, _ := m.scheduled(ctx, 1, cut.ID); got.Status != "failed" {
		t.Fatalf("a send cut by the exit is not retried: %+v", got)
	}
	var events []map[string]any
	m.Broadcast = func(e map[string]any) { events = append(events, e) }
	dispatchWait(t, m)
	if got := f.texts(); len(got) != 1 {
		t.Fatalf("late message: %v", got)
	}
	list, _ := m.ScheduledFor(ctx, 1, k)
	if len(list) != 2 {
		t.Fatalf("listed: %+v", list)
	}
	late := false
	for _, e := range events {
		if e["late"] == true {
			late = true
		}
	}
	if !late {
		t.Fatalf("no late notice: %v", events)
	}
}

func TestRenamedAfterClear(t *testing.T) {
	m, _, act := newMessages(t)
	ctx := context.Background()
	m.Enqueue(ctx, 1, Key{"claude", "s1"}, "x", nil)
	act.OnRenamed = m.Renamed
	act.Handle([]byte(`{"type":"session_started","provider":"claude","sessionId":"s2","previousSessionId":"s1","reason":"clear"}`))
	if list, _ := m.Queue(ctx, 1, Key{"claude", "s2"}); len(list) != 1 {
		t.Fatalf("queue did not follow the new id: %+v", list)
	}
}

func TestDrafts(t *testing.T) {
	m, _, _ := newMessages(t)
	ctx := context.Background()
	if err := m.SaveDraft(ctx, 1, "claude:s1", "ciao"); err != nil {
		t.Fatal(err)
	}
	if text, at, _ := m.Draft(ctx, 1, "claude:s1"); text != "ciao" || at == "" {
		t.Fatalf("draft: %q %q", text, at)
	}
	if text, _, _ := m.Draft(ctx, 2, "claude:s1"); text != "" {
		t.Fatal("another user's draft")
	}
	m.SaveDraft(ctx, 1, "claude:s1", "  ")
	if text, _, _ := m.Draft(ctx, 1, "claude:s1"); text != "" {
		t.Fatal("empty draft kept")
	}
	if err := m.SaveDraft(ctx, 1, strings.Repeat("k", MaxDraftKey+1), "x"); err == nil {
		t.Fatal("long key accepted")
	}
}

func TestActivity(t *testing.T) {
	a := NewActivity()
	k := Key{"claude", "s1"}
	now := time.Now()
	a.now = func() time.Time { return now }
	if a.Busy(k) {
		t.Fatal("unknown session busy")
	}
	a.Sent(k)
	if !a.Busy(k) || a.Working(k) {
		t.Fatal("just sent")
	}
	now = now.Add(SendGrace + time.Second)
	if a.Busy(k) {
		t.Fatal("grace not over")
	}
	idle := 0
	a.OnIdle = func(Key) { idle++ }
	a.Handle(event("activity", "claude", "s1", "waiting"))
	if !a.Busy(k) {
		t.Fatal("waiting on a permission is busy")
	}
	a.Handle(event("activity", "claude", "s1", "idle"))
	a.Handle(event("activity", "claude", "s1", "idle"))
	a.Handle(event("activity", "claude", "s1", "bogus"))
	a.Handle([]byte("not json"))
	if a.Turns(k) != 1 || idle != 1 {
		t.Fatalf("turns %d idle %d", a.Turns(k), idle)
	}
	a.Handle(event("activity", "claude", "s1", "working"))
	a.Forget(k)
	if a.Busy(k) || a.Turns(k) != 1 {
		t.Fatal("forget")
	}
}
