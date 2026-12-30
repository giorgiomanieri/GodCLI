package transcript

import "testing"

func TestCodexFailure(t *testing.T) {
	for raw, want := range map[string]struct {
		message string
		refused bool
	}{
		`null`: {},
		`{"message":"We couldn't read it.","codex_error_info":"bad_request"}`:                                           {"We couldn't read it.", true},
		`{"message":"{\"error\":{\"message\":\"No.\",\"type\":\"invalid_request_error\"}}","codex_error_info":"other"}`: {"No.", true},
		`{"message":"Too many","codex_error_info":{"http_connection_failed":{"http_status_code":429}}}`:                 {"Too many", false},
	} {
		if m, r := CodexFailure([]byte(raw)); m != want.message || r != want.refused {
			t.Errorf("%s: %q %v", raw, m, r)
		}
	}
	line := []byte(`{"timestamp":"2026-12-30T14:58:29Z","type":"event_msg","payload":{"type":"task_complete","last_agent_message":null,"error":{"message":"No.","codex_error_info":"bad_request"}}}`)
	if m, err := normalizeCodexLine(line, "s", 0); err != nil || len(m) != 1 || m[0].Status != "error" || m[0].Summary != "No." {
		t.Fatalf("%+v %v", m, err)
	}
}
