package transcript

import "bytes"

var (
	tagMemCitation  = []byte("<oai-mem-citation")
	tagProposedPlan = []byte("<proposed_plan>")
)

// codexIgnoredTools are orchestration calls whose rows never reach the transcript.
func codexIgnoredTool(name string) bool {
	switch name {
	case "wait", "followup_task", "interrupt_agent", "list_agents", "send_message", "wait_agent":
		return true
	}
	return false
}

type codexProbe struct {
	typ, ptype, role, kind, name, callID, id, reason []byte
	message, content, summary, action, item, info    []byte
	// failed: the turn ended with an error.
	failed bool
}

func probeCodex(line []byte) (p codexProbe, ok bool) {
	var payload []byte
	ok = eachField(line, func(k, v []byte) bool {
		switch string(k) {
		case "type":
			p.typ, _ = strInner(v)
		case "payload":
			payload = v
		}
		return true
	})
	if !ok || len(payload) == 0 || payload[0] != '{' {
		return p, false
	}
	ok = eachField(payload, func(k, v []byte) bool {
		switch string(k) {
		case "type":
			p.ptype, _ = strInner(v)
		case "role":
			p.role, _ = strInner(v)
		case "kind":
			p.kind, _ = strInner(v)
		case "name":
			p.name, _ = strInner(v)
		case "call_id":
			p.callID, _ = strInner(v)
		case "id":
			p.id, _ = strInner(v)
		case "reason":
			p.reason, _ = strInner(v)
		case "message":
			p.message = v
		case "content":
			p.content = v
		case "summary":
			p.summary = v
		case "action":
			p.action = v
		case "item":
			p.item = v
		case "info":
			p.info = v
		case "error":
			p.failed = !isNull(v)
		}
		return true
	})
	return p, ok
}

// codexTextState reports whether the text parts of content hold visible text. exact is false when
// the answer needs the full decoder.
func codexTextState(content []byte, anyType bool) (has, special, exact bool) {
	exact = true
	if s, ok := strInner(content); ok {
		b, o := rawBlank(s)
		return !b && o, bytes.Contains(s, tagMemCitation) || bytes.Contains(s, tagProposedPlan), o
	}
	if len(content) == 0 || content[0] != '[' {
		return false, false, true
	}
	eachElem(content, func(part []byte) bool {
		var typ, text []byte
		eachField(part, func(k, v []byte) bool {
			switch string(k) {
			case "type":
				typ, _ = strInner(v)
			case "text":
				text, _ = strInner(v)
			}
			return true
		})
		if t := string(typ); !anyType && t != "input_text" && t != "output_text" && t != "text" {
			return true
		}
		b, o := rawBlank(text)
		if !o {
			exact = false
		}
		if !b {
			has = true
		}
		if bytes.Contains(text, tagMemCitation) || bytes.Contains(text, tagProposedPlan) {
			special = true
		}
		return true
	})
	return has, special, exact
}

// classifyCodex fills r for one line of a Codex rollout.
func (ix *Index) classifyCodex(line []byte, r *row) {
	p, ok := probeCodex(line)
	if !ok {
		return
	}
	r.kind = rkConv
	count, exact := 0, true
	switch string(p.typ) {
	case "event_msg":
		switch string(p.ptype) {
		case "user_message":
			if len(p.kind) == 0 || string(p.kind) == "plain" {
				if s, isStr := strInner(p.message); isStr {
					b, o := rawBlank(s)
					if !o || bytes.Contains(s, tagFilesInput) {
						exact = false
					} else if !b {
						count = 1
					}
				}
			}
		case "item_completed":
			// Only a user message and a web search become messages; the other items (commands,
			// reasoning, replies) repeat what the response items already say.
			var itype []byte
			eachField(p.item, func(k, v []byte) bool {
				if string(k) == "type" {
					itype, _ = strInner(v)
					return false
				}
				return true
			})
			if t := string(itype); t == "UserMessage" || t == "Extension" {
				exact = false
			}
		case "patch_apply_end":
			if len(p.callID) > 0 {
				ix.results = append(ix.results, resultRef{hash64(p.callID), int32(len(ix.rows))})
			}
		case "token_count":
			if len(p.info) > 0 && !isNull(p.info) {
				ix.tokenRow = len(ix.rows) + 1
			}
		case "turn_aborted", "context_compacted":
			count = 1
		case "task_complete":
			exact = !p.failed
		}
	case "response_item":
		switch string(p.ptype) {
		case "message":
			if string(p.role) == "assistant" {
				has, special, ex := codexTextState(p.content, false)
				switch {
				case !ex || special:
					exact = false
				case has:
					count = 1
				}
			}
		case "reasoning":
			has, _, ex := codexTextState(p.summary, true)
			if !ex {
				exact = false
			} else if has {
				count = 1
			}
		case "web_search_call":
			eachField(p.action, func(k, v []byte) bool {
				if string(k) == "query" {
					if s, ok := strInner(v); ok && len(s) > 0 {
						count = 1
					}
					return false
				}
				return true
			})
		case "function_call", "custom_tool_call":
			switch name := string(p.name); {
			case name == "apply_patch" || name == "exec":
				exact = false
			case !codexIgnoredTool(name):
				count = 1
			}
		case "local_shell_call":
			count = 1
		case "function_call_output", "custom_tool_call_output":
			if len(p.callID) > 0 {
				ix.results = append(ix.results, resultRef{hash64(p.callID), int32(len(ix.rows))})
			}
		}
	}
	if !exact {
		msgs, _ := normalizeCodexLine(line, "", 0)
		count = countVisible(msgs)
	}
	if count > 0xffff {
		count = 0xffff
	}
	r.msgs = uint16(count)
}
