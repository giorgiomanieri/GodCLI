package extras

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Voice limits.
const (
	MaxAudio      = 25 << 20
	MaxSpeechText = 4096
)

var (
	modelRe   = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]{1,100}$`)
	formats   = map[string]bool{"mp3": true, "opus": true, "aac": true, "flac": true, "wav": true, "pcm": true}
	audioMime = regexp.MustCompile(`^audio/[a-z0-9.+-]{1,40}(;.*)?$`)
	// ErrVoiceOff is returned while no provider is configured.
	ErrVoiceOff = errors.New("voice is not configured")
)

// VoiceConfig is the voice provider as the interface sees it: the key only as "set".
type VoiceConfig struct {
	BaseURL    string `json:"baseUrl"`
	APIKeySet  bool   `json:"apiKeySet"`
	STTModel   string `json:"sttModel"`
	TTSEnabled bool   `json:"ttsEnabled"`
	TTSModel   string `json:"ttsModel"`
	TTSVoice   string `json:"ttsVoice"`
	TTSFormat  string `json:"ttsFormat"`
	// Configured: dictation can work (a base URL is set).
	Configured bool `json:"configured"`
}

// VoicePatch changes some fields; nil ones stay.
type VoicePatch struct {
	BaseURL     *string `json:"baseUrl"`
	APIKey      *string `json:"apiKey"`
	ClearAPIKey bool    `json:"clearApiKey"`
	STTModel    *string `json:"sttModel"`
	TTSEnabled  *bool   `json:"ttsEnabled"`
	TTSModel    *string `json:"ttsModel"`
	TTSVoice    *string `json:"ttsVoice"`
	TTSFormat   *string `json:"ttsFormat"`
}

// Voice talks to an OpenAI-compatible speech provider (/audio/transcriptions, /audio/speech).
type Voice struct {
	DB     *sql.DB
	Client *http.Client
	// Public is the client for a provider set up from a phone, and for calls a
	// phone makes: it never reaches this computer or its network.
	Public *http.Client
	now    func() time.Time
}

// NewVoice returns the voice service.
func NewVoice(db *sql.DB) *Voice {
	return &Voice{DB: db, Client: SafeClient(90 * time.Second), Public: PublicClient(90 * time.Second), now: time.Now}
}

type voiceRow struct {
	VoiceConfig
	key string
	// remote: the base URL was set from a phone.
	remote bool
}

func defaultVoice() voiceRow {
	return voiceRow{VoiceConfig: VoiceConfig{STTModel: "whisper-1", TTSModel: "tts-1", TTSVoice: "alloy", TTSFormat: "mp3"}}
}

func (v *Voice) load(ctx context.Context, userID int64) (voiceRow, error) {
	r := defaultVoice()
	var tts, remote int
	err := v.DB.QueryRowContext(ctx, `SELECT base_url, api_key, stt_model, tts_enabled, tts_model, tts_voice, tts_format, set_remote FROM extras_voice WHERE user_id = ?`, userID).
		Scan(&r.BaseURL, &r.key, &r.STTModel, &tts, &r.TTSModel, &r.TTSVoice, &r.TTSFormat, &remote)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.TTSEnabled = tts != 0
	r.remote = remote != 0
	r.APIKeySet = r.key != ""
	r.Configured = r.BaseURL != ""
	return r, nil
}

// Get returns the configuration, without the key.
func (v *Voice) Get(ctx context.Context, userID int64) (VoiceConfig, error) {
	r, err := v.load(ctx, userID)
	return r.VoiceConfig, err
}

func setName(dst *string, src *string, field string) error {
	if src == nil {
		return nil
	}
	s := strings.TrimSpace(*src)
	if !modelRe.MatchString(s) {
		return fmt.Errorf("invalid %s", field)
	}
	*dst = s
	return nil
}

// origin is a URL's scheme, host and port ("" for no URL): the key is sent
// to one origin only.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// Update applies a patch and returns the new configuration. A new base URL
// on another scheme, host or port drops the saved key, unless the patch
// brings one: it was given for the old provider. From a phone (FromRemote)
// the base URL may not be on this computer or its network.
func (v *Voice) Update(ctx context.Context, userID int64, p VoicePatch) (VoiceConfig, error) {
	r, err := v.load(ctx, userID)
	if err != nil {
		return r.VoiceConfig, err
	}
	newKey := p.APIKey != nil && strings.TrimSpace(*p.APIKey) != ""
	if p.BaseURL != nil {
		s := strings.TrimRight(strings.TrimSpace(*p.BaseURL), "/")
		if s != "" {
			check := func(s string) error { _, err := CheckURL(s); return err }
			if isRemote(ctx) {
				check = func(s string) error { _, err := CheckPublicURL(ctx, s); return err }
			}
			if err := check(s); err != nil {
				return r.VoiceConfig, err
			}
		}
		if origin(s) != origin(r.BaseURL) && !newKey {
			r.key = ""
		}
		if s != r.BaseURL {
			r.remote = isRemote(ctx)
		}
		r.BaseURL = s
	}
	if p.ClearAPIKey {
		r.key = ""
	}
	if newKey {
		k := strings.TrimSpace(*p.APIKey)
		if len(k) > 500 || strings.ContainsAny(k, " \t\r\n\x00") {
			return r.VoiceConfig, errors.New("invalid API key")
		}
		r.key = k
	}
	for _, f := range []struct {
		dst  *string
		src  *string
		name string
	}{{&r.STTModel, p.STTModel, "speech-to-text model"}, {&r.TTSModel, p.TTSModel, "text-to-speech model"}, {&r.TTSVoice, p.TTSVoice, "voice"}} {
		if err := setName(f.dst, f.src, f.name); err != nil {
			return r.VoiceConfig, err
		}
	}
	if p.TTSFormat != nil {
		if !formats[*p.TTSFormat] {
			return r.VoiceConfig, errors.New("invalid audio format")
		}
		r.TTSFormat = *p.TTSFormat
	}
	if p.TTSEnabled != nil {
		r.TTSEnabled = *p.TTSEnabled
	}
	tts, remote := 0, 0
	if r.TTSEnabled {
		tts = 1
	}
	if r.remote {
		remote = 1
	}
	_, err = v.DB.ExecContext(ctx, `INSERT INTO extras_voice (user_id, base_url, api_key, stt_model, tts_enabled, tts_model, tts_voice, tts_format, set_remote, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET base_url = excluded.base_url, api_key = excluded.api_key, stt_model = excluded.stt_model,
		tts_enabled = excluded.tts_enabled, tts_model = excluded.tts_model, tts_voice = excluded.tts_voice, tts_format = excluded.tts_format,
		set_remote = excluded.set_remote, updated_at = excluded.updated_at`,
		userID, r.BaseURL, r.key, r.STTModel, tts, r.TTSModel, r.TTSVoice, r.TTSFormat, remote, v.now().Unix())
	if err != nil {
		return r.VoiceConfig, err
	}
	return v.Get(ctx, userID)
}

func (v *Voice) request(ctx context.Context, r voiceRow, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	if r.BaseURL == "" {
		return nil, ErrVoiceOff
	}
	client := v.Client
	if r.remote || isRemote(ctx) {
		// Set up or called from a phone: never this computer or its network.
		client = v.Public
		if client == nil {
			client = PublicClient(90 * time.Second)
		}
		if _, err := CheckPublicURL(ctx, r.BaseURL); err != nil {
			return nil, err
		}
	} else if _, err := CheckURL(r.BaseURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, r.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if r.key != "" {
		req.Header.Set("Authorization", "Bearer "+r.key)
	}
	req.Header.Set("User-Agent", "GodCLI")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the voice provider cannot be reached: %s", trimURLError(err))
	}
	return resp, nil
}

// trimURLError keeps the reason of a transport error without repeating the URL.
func trimURLError(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return Cut(s, 200)
}

// ProviderError is a failure the provider answered with.
type ProviderError struct {
	Status  int
	Message string
}

func (e *ProviderError) Error() string { return e.Message }

// providerError keeps the status and, from a JSON body, the error's message:
// never the body itself, which could be any page the address serves.
func providerError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return &ProviderError{Status: resp.StatusCode, Message: "the voice provider refused the request: check the API key"}
	}
	msg := http.StatusText(resp.StatusCode)
	var j struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(data, &j) == nil && j.Error != nil {
		switch e := j.Error.(type) {
		case string:
			msg = e
		case map[string]any:
			if m, ok := e["message"].(string); ok {
				msg = m
			}
		}
	}
	msg = strings.Join(strings.Fields(msg), " ")
	return &ProviderError{Status: resp.StatusCode, Message: Cut(fmt.Sprintf("the voice provider answered %d: %s", resp.StatusCode, msg), 300)}
}

// TestResult says whether the provider answers.
type TestResult struct {
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Test calls GET /models with the saved key.
func (v *Voice) Test(ctx context.Context, userID int64) TestResult {
	r, err := v.load(ctx, userID)
	if err != nil {
		return TestResult{Error: "database error"}
	}
	resp, err := v.request(ctx, r, http.MethodGet, "/models", nil, "")
	if err != nil {
		return TestResult{Error: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return TestResult{Status: resp.StatusCode, Error: providerError(resp).Error()}
	}
	return TestResult{OK: true, Status: resp.StatusCode}
}

// Transcribe turns a recording into text.
func (v *Voice) Transcribe(ctx context.Context, userID int64, filename, mimeType string, audio []byte) (string, error) {
	if len(audio) == 0 || len(audio) > MaxAudio {
		return "", errors.New("the recording is empty or larger than 25 MB")
	}
	if !audioMime.MatchString(mimeType) {
		mimeType = "audio/webm"
	}
	r, err := v.load(ctx, userID)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(map[string][]string)
	if filename == "" || strings.ContainsAny(filename, "\"\\/\r\n") || len(filename) > 100 {
		filename = "audio.webm"
	}
	h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename)}
	h["Content-Type"] = []string{strings.SplitN(mimeType, ";", 2)[0]}
	part, err := w.CreatePart(h)
	if err != nil {
		return "", err
	}
	part.Write(audio)
	_ = w.WriteField("model", r.STTModel)
	w.Close()
	resp, err := v.request(ctx, r, http.MethodPost, "/audio/transcriptions", &buf, w.FormDataContentType())
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", providerError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		Text *string `json:"text"`
	}
	if json.Unmarshal(data, &out) != nil || out.Text == nil {
		return "", &ProviderError{Status: resp.StatusCode, Message: "the voice provider did not answer with a transcription"}
	}
	return strings.TrimSpace(*out.Text), nil
}

// Speak reads text aloud; the caller copies and closes the body.
func (v *Voice) Speak(ctx context.Context, userID int64, text string) (*http.Response, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, ErrEmpty
	}
	text = Cut(text, MaxSpeechText)
	r, err := v.load(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !r.TTSEnabled {
		return nil, errors.New("reading aloud is turned off")
	}
	body, _ := json.Marshal(map[string]string{"model": r.TTSModel, "voice": r.TTSVoice, "input": text, "response_format": r.TTSFormat})
	resp, err := v.request(ctx, r, http.MethodPost, "/audio/speech", bytes.NewReader(body), "application/json")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, providerError(resp)
	}
	// Only audio is passed on, never a page the address serves.
	if ct := strings.ToLower(resp.Header.Get("Content-Type")); !audioMime.MatchString(ct) && !strings.HasPrefix(ct, "application/octet-stream") {
		resp.Body.Close()
		return nil, &ProviderError{Status: resp.StatusCode, Message: "the voice provider did not answer with audio"}
	}
	return resp, nil
}
