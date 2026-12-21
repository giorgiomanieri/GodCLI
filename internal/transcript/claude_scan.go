package transcript

import "bytes"

// Row classes the index keeps.
const (
	rkOther      uint8 = iota // not part of the conversation (other session, snapshots, queue rows, junk)
	rkConv                    // user, assistant, attachment or system row
	rkProgress                // progress row: only linked through, never shown
	rkLastPrompt              // last-prompt stamp naming the leaf the CLI exits on
)

// Row flags.
const (
	fSidechain       uint8 = 1 << iota // isSidechain
	fUserPrompt                        // a row the user typed (not a tool result or injected note)
	fCompactBoundary                   // system/compact_boundary
	fExplicit                          // last-prompt stamped with explicit:true
	fAssistant                         // type assistant
)

var internalPrefixes = [][]byte{
	[]byte("<system-reminder>"),
	[]byte("Caveat:"),
	[]byte("[Request interrupted"),
	[]byte("Base directory for this skill:"),
	// A message another session sent through Claude Code (cross-session messaging): not the person's.
	[]byte("<cross-session-message"),
}

var (
	compactPrefix     = []byte("This session is being continued from a previous conversation")
	tagFilesInput     = []byte("<files_input>")
	tagCommand        = []byte("<command-")
	tagLocalStdout    = []byte("<local-command-stdout>")
	tagPasted         = []byte("<pasted_content")
	updatesThinkingKV = []byte("updates")
)

func isInternalRaw(s []byte) bool {
	for _, p := range internalPrefixes {
		if bytes.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// claudeProbe holds what the scanner finds in the top level of one Claude row.
type claudeProbe struct {
	typ, uuid, parent, sessionID, subtype []byte
	message, attachment                   []byte
	leaf                                  []byte
	hasMessage                            bool
	isMeta, isSidechain, isCompact        bool
	explicit, updates                     bool
}

func isTrue(v []byte) bool { return string(v) == "true" }

func probeClaude(line []byte) (p claudeProbe, ok bool) {
	ok = eachField(line, func(k, v []byte) bool {
		switch string(k) {
		case "type":
			p.typ, _ = strInner(v)
		case "uuid":
			p.uuid, _ = strInner(v)
		case "parentUuid":
			p.parent, _ = strInner(v)
		case "sessionId":
			p.sessionID, _ = strInner(v)
		case "subtype":
			p.subtype, _ = strInner(v)
		case "leafUuid":
			p.leaf, _ = strInner(v)
		case "message":
			if !isNull(v) {
				p.hasMessage = true
				p.message = v
			}
		case "attachment":
			p.attachment = v
		case "isMeta":
			p.isMeta = isTrue(v)
		case "isSidechain":
			p.isSidechain = isTrue(v)
		case "isCompactSummary":
			p.isCompact = isTrue(v)
		case "explicit":
			p.explicit = isTrue(v)
		case "thinkingDisplay":
			if s, o := strInner(v); o && bytes.Equal(s, updatesThinkingKV) {
				p.updates = true
			}
		}
		return true
	})
	return p, ok
}

// classifyClaude fills r for one line of a Claude transcript and appends the tool-result
// references of the line to ix.results.
func (ix *Index) classifyClaude(line []byte, r *row) {
	p, ok := probeClaude(line)
	if !ok || string(p.sessionID) != ix.sessionID {
		return
	}
	typ := string(p.typ)
	// A row with a message that is neither user nor assistant is not a turn.
	if p.hasMessage && typ != "user" && typ != "assistant" {
		return
	}
	switch {
	case typ == "progress" && len(p.uuid) > 0:
		r.kind = rkProgress
		r.a = hash64(p.uuid)
		if len(p.parent) > 0 {
			r.b = hash64(p.parent)
		}
		return
	case typ == "last-prompt" && len(p.leaf) > 0:
		r.kind = rkLastPrompt
		r.b = hash64(p.leaf)
		if p.explicit {
			r.flags |= fExplicit
		}
		return
	case typ != "user" && typ != "assistant" && typ != "attachment" && typ != "system":
		return
	}
	r.kind = rkConv
	if len(p.uuid) > 0 {
		r.a = hash64(p.uuid)
	}
	if len(p.parent) > 0 {
		r.b = hash64(p.parent)
	}
	if p.isSidechain {
		r.flags |= fSidechain
	}

	count, exact := 0, true
	switch typ {
	case "user":
		count, exact = ix.countClaudeUser(&p, r)
	case "assistant":
		r.flags |= fAssistant
		count, exact = countClaudeAssistant(&p)
	case "system":
		switch string(p.subtype) {
		case "compact_boundary":
			r.flags |= fCompactBoundary
			count = 1
		case "status":
			exact = false
		}
	case "attachment":
		if len(p.attachment) > 0 {
			eachField(p.attachment, func(k, v []byte) bool {
				if string(k) == "type" {
					if s, _ := strInner(v); string(s) == "queued_command" || string(s) == "file" {
						exact = false
					}
					return false
				}
				return true
			})
		}
	}
	if !exact {
		msgs, _ := normalizeClaudeRow(line, ix.sessionID, 0)
		count = countVisible(msgs)
	}
	if count > 0xffff {
		count = 0xffff
	}
	r.msgs = uint16(count)
}

// countClaudeUser counts the messages of a user row and records the tool results it carries. It
// also sets fUserPrompt. exact is false when only the full normalizer can say.
func (ix *Index) countClaudeUser(p *claudeProbe, r *row) (count int, exact bool) {
	if !p.hasMessage {
		return 0, true
	}
	var role, content []byte
	eachField(p.message, func(k, v []byte) bool {
		switch string(k) {
		case "role":
			role, _ = strInner(v)
		case "content":
			content = v
		}
		return true
	})
	if len(content) == 0 || isNull(content) {
		return 0, true
	}
	// A string row is a prompt when non-empty; an array one when it has text or an image part.
	if !p.isMeta && !p.isCompact {
		if s, ok := strInner(content); ok && len(s) > 0 {
			r.flags |= fUserPrompt
		}
	}
	if string(role) != "user" || p.isMeta {
		return 0, true
	}
	if s, ok := strInner(content); ok {
		switch {
		case len(s) == 0:
			return 0, true
		case p.isCompact, bytes.HasPrefix(s, compactPrefix), bytes.Contains(s, tagCommand),
			bytes.Contains(s, tagLocalStdout), bytes.Contains(s, tagFilesInput):
			return 0, false
		case isInternalRaw(s):
			return 0, true
		}
		return 1, true
	}
	if content[0] != '[' {
		return 0, true
	}
	nText, hasImage, userPartSeen, exact := 0, false, false, true
	firstText := true
	eachElem(content, func(part []byte) bool {
		var typ, text, tuid []byte
		var src []byte
		eachField(part, func(k, v []byte) bool {
			switch string(k) {
			case "type":
				typ, _ = strInner(v)
			case "text":
				text, _ = strInner(v)
			case "tool_use_id":
				tuid, _ = strInner(v)
			case "source":
				src = v
			}
			return true
		})
		switch string(typ) {
		case "tool_result":
			if len(tuid) > 0 {
				ix.results = append(ix.results, resultRef{hash64(tuid), int32(len(ix.rows))})
			}
		case "text":
			userPartSeen = true
			if len(text) == 0 {
				return true
			}
			if firstText && bytes.HasPrefix(text, compactPrefix) {
				exact = false
			}
			firstText = false
			if bytes.Contains(text, tagFilesInput) {
				exact = false
			} else if !isInternalRaw(text) {
				nText++
			}
		case "image":
			userPartSeen = true
			var st []byte
			dataIsStr := false
			eachField(src, func(k, v []byte) bool {
				switch string(k) {
				case "type":
					st, _ = strInner(v)
				case "data":
					_, dataIsStr = strInner(v)
				}
				return true
			})
			if string(st) == "base64" && dataIsStr {
				hasImage = true
			}
		}
		return true
	})
	if userPartSeen && !p.isMeta && !p.isCompact {
		r.flags |= fUserPrompt
	}
	if p.isCompact {
		exact = false
	}
	if !exact {
		return 0, false
	}
	if nText > 0 {
		return nText, true
	}
	if hasImage {
		return 1, true
	}
	return 0, true
}

func countClaudeAssistant(p *claudeProbe) (count int, exact bool) {
	if !p.hasMessage {
		return 0, true
	}
	var role, content []byte
	eachField(p.message, func(k, v []byte) bool {
		switch string(k) {
		case "role":
			role, _ = strInner(v)
		case "content":
			content = v
		}
		return true
	})
	if string(role) != "assistant" || len(content) == 0 || isNull(content) {
		return 0, true
	}
	if s, ok := strInner(content); ok {
		if len(s) > 0 {
			return 1, true
		}
		return 0, true
	}
	if content[0] != '[' {
		return 0, true
	}
	exact = true
	eachElem(content, func(part []byte) bool {
		var typ, text, thinking []byte
		eachField(part, func(k, v []byte) bool {
			switch string(k) {
			case "type":
				typ, _ = strInner(v)
			case "text":
				text, _ = strInner(v)
			case "thinking":
				thinking, _ = strInner(v)
			}
			return true
		})
		switch string(typ) {
		case "text":
			if len(text) > 0 {
				count++
			}
		case "tool_use":
			count++
		case "thinking":
			if p.updates {
				exact = false
			} else if len(thinking) > 0 {
				count++
			}
		}
		return true
	})
	return count, exact
}
