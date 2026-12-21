package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
)

// answeredQuestion is one question card the user answered, as the chat shows it again.
type answeredQuestion struct {
	ID         string            `json:"id"`
	Questions  json.RawMessage   `json:"questions"`
	Answers    map[string]string `json:"answers"`
	AskedAt    time.Time         `json:"askedAt"`
	AnsweredAt time.Time         `json:"answeredAt"`
}

// saveAnswered keeps the questions of an AskUserQuestion request and the answers given to them.
func saveAnswered(ctx context.Context, db *sql.DB, req chat.PermissionRequest, updated json.RawMessage) {
	if db == nil || req.ToolName != "AskUserQuestion" || req.SessionID == "" {
		return
	}
	var in struct {
		Questions json.RawMessage   `json:"questions"`
		Answers   map[string]string `json:"answers"`
	}
	if json.Unmarshal(updated, &in) != nil || len(in.Answers) == 0 {
		return
	}
	if len(in.Questions) == 0 {
		var orig struct {
			Questions json.RawMessage `json:"questions"`
		}
		_ = json.Unmarshal(req.Input, &orig)
		in.Questions = orig.Questions
	}
	if len(in.Questions) == 0 || len(in.Questions) > 256<<10 {
		return
	}
	answers, _ := json.Marshal(in.Answers)
	_, _ = db.ExecContext(ctx, `INSERT INTO chat_answered_questions (id, provider, session_id, questions, answers, asked_at, answered_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		req.ID, req.Provider, req.SessionID, string(in.Questions), string(answers), req.CreatedAt.UnixMilli(), time.Now().UnixMilli())
}

// answeredFor lists a session's answered questions, oldest first.
func answeredFor(ctx context.Context, db *sql.DB, provider, sessionID string) ([]answeredQuestion, error) {
	out := []answeredQuestion{}
	rows, err := db.QueryContext(ctx, `SELECT id, questions, answers, asked_at, answered_at FROM chat_answered_questions
		WHERE provider = ? AND session_id = ? ORDER BY asked_at LIMIT 500`, provider, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var q answeredQuestion
		var questions, answers string
		var asked, answered int64
		if rows.Scan(&q.ID, &questions, &answers, &asked, &answered) != nil {
			continue
		}
		q.Questions = json.RawMessage(questions)
		_ = json.Unmarshal([]byte(answers), &q.Answers)
		q.AskedAt, q.AnsweredAt = time.UnixMilli(asked).UTC(), time.UnixMilli(answered).UTC()
		out = append(out, q)
	}
	return out, rows.Err()
}

func (c *chatRoutes) answeredQuestions(w http.ResponseWriter, r *http.Request) {
	if c.db == nil {
		writeJSON(w, http.StatusOK, []answeredQuestion{})
		return
	}
	list, err := answeredFor(r.Context(), c.db, r.PathValue("provider"), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "questions not readable")
		return
	}
	writeJSON(w, http.StatusOK, list)
}
