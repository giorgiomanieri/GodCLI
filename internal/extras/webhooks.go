package extras

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/notify"
)

// Webhook limits and kinds.
const (
	MaxWebhooks = 10
	// KindTest is the kind of the test delivery.
	KindTest = "test"
)

// WebhookKinds are the notifications a webhook can receive (as in settings.Notifications).
var WebhookKinds = []string{notify.Permission, notify.Attention, notify.TurnDone}

// ErrBadKinds is returned for an empty or unknown list of kinds.
var ErrBadKinds = errors.New("kinds must list permission, attention and/or turnDone")

// Webhook is an outgoing webhook as the interface sees it: never the secret.
type Webhook struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	Kinds      []string `json:"kinds"`
	Active     bool     `json:"active"`
	CreatedAt  string   `json:"createdAt"`
	LastAt     string   `json:"lastAt,omitempty"`
	LastStatus int      `json:"lastStatus,omitempty"`
	LastError  string   `json:"lastError,omitempty"`
	secret     string
}

// Webhooks keeps the webhooks and delivers the chat's notifications to them.
type Webhooks struct {
	DB     *sql.DB
	Client *http.Client
	// Owner is the user whose sessions the chat's notifications are about
	// (nil: the first user, the one GodCLI's own window signs in).
	Owner   func(ctx context.Context) (int64, error)
	tracker *notify.Tracker
	now     func() time.Time
}

func (w *Webhooks) owner(ctx context.Context) (int64, error) {
	if w.Owner != nil {
		return w.Owner(ctx)
	}
	var id int64
	err := w.DB.QueryRowContext(ctx, `SELECT id FROM users ORDER BY id LIMIT 1`).Scan(&id)
	return id, err
}

// NewWebhooks returns the webhooks service.
func NewWebhooks(db *sql.DB) *Webhooks {
	return &Webhooks{DB: db, Client: SafeClient(10 * time.Second), tracker: notify.NewTracker(), now: time.Now}
}

func cleanKinds(list []string) ([]string, error) {
	ok := map[string]bool{}
	for _, k := range WebhookKinds {
		ok[k] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, k := range list {
		if !ok[k] {
			return nil, ErrBadKinds
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return nil, ErrBadKinds
	}
	return out, nil
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "whsec_" + hex.EncodeToString(b)
}

const hookCols = `id, name, url, secret, kinds, active, created_at, last_at, last_status, last_error`

func (w *Webhooks) scan(rows *sql.Rows) ([]Webhook, error) {
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		var h Webhook
		var kinds string
		var active int
		var created, last int64
		if err := rows.Scan(&h.ID, &h.Name, &h.URL, &h.secret, &kinds, &active, &created, &last, &h.LastStatus, &h.LastError); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(kinds), &h.Kinds)
		h.Active = active != 0
		h.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
		if last != 0 {
			h.LastAt = time.Unix(last, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// List returns the user's webhooks.
func (w *Webhooks) List(ctx context.Context, userID int64) ([]Webhook, error) {
	rows, err := w.DB.QueryContext(ctx, `SELECT `+hookCols+` FROM extras_webhooks WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	return w.scan(rows)
}

func (w *Webhooks) get(ctx context.Context, userID, id int64) (Webhook, error) {
	rows, err := w.DB.QueryContext(ctx, `SELECT `+hookCols+` FROM extras_webhooks WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return Webhook{}, err
	}
	list, err := w.scan(rows)
	if err != nil {
		return Webhook{}, err
	}
	if len(list) == 0 {
		return Webhook{}, ErrNotFound
	}
	return list[0], nil
}

// WebhookInput is what create and update read.
type WebhookInput struct {
	Name         *string   `json:"name"`
	URL          *string   `json:"url"`
	Kinds        *[]string `json:"kinds"`
	Active       *bool     `json:"active"`
	RotateSecret bool      `json:"rotateSecret"`
}

// Create adds a webhook and returns its secret, shown only now.
func (w *Webhooks) Create(ctx context.Context, userID int64, in WebhookInput) (Webhook, string, error) {
	if in.URL == nil {
		return Webhook{}, "", ErrBadURL
	}
	u, err := CheckURL(*in.URL)
	if err != nil {
		return Webhook{}, "", err
	}
	name := "Webhook"
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		if name, err = cleanName(*in.Name); err != nil {
			return Webhook{}, "", err
		}
	}
	kinds := WebhookKinds
	if in.Kinds != nil {
		if kinds, err = cleanKinds(*in.Kinds); err != nil {
			return Webhook{}, "", err
		}
	}
	var n int
	if err := w.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM extras_webhooks WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return Webhook{}, "", err
	}
	if n >= MaxWebhooks {
		return Webhook{}, "", errors.New("too many webhooks")
	}
	secret := newSecret()
	data, _ := json.Marshal(kinds)
	res, err := w.DB.ExecContext(ctx, `INSERT INTO extras_webhooks (user_id, name, url, secret, kinds, active, created_at) VALUES (?, ?, ?, ?, ?, 1, ?)`,
		userID, name, u.String(), secret, string(data), w.now().Unix())
	if err != nil {
		return Webhook{}, "", err
	}
	id, _ := res.LastInsertId()
	h, err := w.get(ctx, userID, id)
	return h, secret, err
}

// Update changes a webhook; with RotateSecret it returns the new secret.
func (w *Webhooks) Update(ctx context.Context, userID, id int64, in WebhookInput) (Webhook, string, error) {
	h, err := w.get(ctx, userID, id)
	if err != nil {
		return h, "", err
	}
	if in.Name != nil {
		if h.Name, err = cleanName(*in.Name); err != nil {
			return h, "", err
		}
	}
	if in.URL != nil {
		u, err := CheckURL(*in.URL)
		if err != nil {
			return h, "", err
		}
		h.URL = u.String()
	}
	if in.Kinds != nil {
		if h.Kinds, err = cleanKinds(*in.Kinds); err != nil {
			return h, "", err
		}
	}
	if in.Active != nil {
		h.Active = *in.Active
	}
	secret := ""
	if in.RotateSecret {
		secret = newSecret()
		h.secret = secret
	}
	data, _ := json.Marshal(h.Kinds)
	active := 0
	if h.Active {
		active = 1
	}
	if _, err := w.DB.ExecContext(ctx, `UPDATE extras_webhooks SET name = ?, url = ?, kinds = ?, active = ?, secret = ? WHERE id = ? AND user_id = ?`,
		h.Name, h.URL, string(data), active, h.secret, id, userID); err != nil {
		return h, "", err
	}
	h, err = w.get(ctx, userID, id)
	return h, secret, err
}

// Delete removes a webhook.
func (w *Webhooks) Delete(ctx context.Context, userID, id int64) error {
	res, err := w.DB.ExecContext(ctx, `DELETE FROM extras_webhooks WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Payload is the JSON body of a delivery.
type Payload struct {
	Event     string `json:"event"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Provider  string `json:"provider,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	At        string `json:"at"`
}

// Sign is the X-GodCLI-Signature of a body: "sha256=" and the hex HMAC-SHA256,
// with the secret as key, of the timestamp, a dot and the body.
func Sign(secret, timestamp string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(timestamp))
	m.Write([]byte("."))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Delivery is the outcome of one delivery.
type Delivery struct {
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (w *Webhooks) deliver(ctx context.Context, h Webhook, p Payload) Delivery {
	body, _ := json.Marshal(p)
	ts := strconv.FormatInt(w.now().Unix(), 10)
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(body))
	var d Delivery
	if err != nil {
		d.Error = "invalid address"
	} else {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "GodCLI-Webhook")
		req.Header.Set("X-GodCLI-Event", p.Event)
		req.Header.Set("X-GodCLI-Delivery", hex.EncodeToString(id))
		req.Header.Set("X-GodCLI-Timestamp", ts)
		req.Header.Set("X-GodCLI-Signature", Sign(h.secret, ts, body))
		resp, err := w.Client.Do(req)
		if err != nil {
			d.Error = "not delivered: " + trimURLError(err)
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			d.Status = resp.StatusCode
			d.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
			if !d.OK {
				d.Error = "the server answered " + strconv.Itoa(resp.StatusCode)
			}
		}
	}
	_, _ = w.DB.ExecContext(context.Background(), `UPDATE extras_webhooks SET last_at = ?, last_status = ?, last_error = ? WHERE id = ?`,
		w.now().Unix(), d.Status, d.Error, h.ID)
	return d
}

// Test sends a test delivery to one webhook and waits for the answer.
func (w *Webhooks) Test(ctx context.Context, userID, id int64) (Delivery, error) {
	h, err := w.get(ctx, userID, id)
	if err != nil {
		return Delivery{}, err
	}
	return w.deliver(ctx, h, Payload{Event: KindTest, Title: "GodCLI", Body: "Test delivery", At: w.now().UTC().Format(time.RFC3339)}), nil
}

// Run reads the chat's events from ch until it closes, and delivers each
// notification to the active webhooks that want its kind.
func (w *Webhooks) Run(ch <-chan []byte) {
	for data := range ch {
		note, ok := w.tracker.FromJSON(data)
		if !ok || note.Kind == notify.Dismiss {
			continue
		}
		w.Notify(note)
	}
}

// Notify delivers one notification in the background, to the owner's webhooks only.
func (w *Webhooks) Notify(note notify.Note) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	owner, err := w.owner(ctx)
	if err != nil {
		return
	}
	rows, err := w.DB.QueryContext(ctx, `SELECT `+hookCols+` FROM extras_webhooks WHERE active = 1 AND user_id = ?`, owner)
	if err != nil {
		return
	}
	list, err := w.scan(rows)
	if err != nil {
		return
	}
	p := Payload{Event: note.Kind, Title: note.Title, Body: note.Body, Provider: note.Provider, SessionID: note.SessionID,
		At: w.now().UTC().Format(time.RFC3339)}
	for _, h := range list {
		wants := false
		for _, k := range h.Kinds {
			wants = wants || k == note.Kind
		}
		if !wants {
			continue
		}
		go func(h Webhook) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if d := w.deliver(ctx, h, p); !d.OK {
				slog.Warn("webhook not delivered", "id", h.ID, "error", d.Error)
			}
		}(h)
	}
}
