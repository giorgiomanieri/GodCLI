package transcript

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// This file ports CodeCLI's readers of Codex tool calls whose input needs parsing: apply_patch
// bodies, which become one Edit/Write card per file, and the scripts of the code-mode "exec" tool,
// which become the shell commands, patches, searches and plans they run.

// fileChange is one file of a patch.
type fileChange struct {
	path       string
	changeType string // add, update, delete
	oldText    string
	newText    string
}

// unifiedDiffToTexts rebuilds the before and after text of the hunks of one file.
func unifiedDiffToTexts(diff string) (string, string) {
	var oldL, newL []string
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, "\\ No newline"):
		case strings.HasPrefix(line, "+"):
			newL = append(newL, line[1:])
		case strings.HasPrefix(line, "-"):
			oldL = append(oldL, line[1:])
		default:
			ctx := strings.TrimPrefix(line, " ")
			oldL = append(oldL, ctx)
			newL = append(newL, ctx)
		}
	}
	if n, m := len(oldL), len(newL); n > 0 && m > 0 && oldL[n-1] == "" && newL[m-1] == "" {
		oldL, newL = oldL[:n-1], newL[:m-1]
	}
	return strings.Join(oldL, "\n"), strings.Join(newL, "\n")
}

var patchFileRE = regexp.MustCompile(`^\*\*\* (Add|Update|Delete) File:\s*(.+)$`)

// parseCodexPatch splits a "*** Begin Patch" body into one change per file.
func parseCodexPatch(patch string) []fileChange {
	var out []fileChange
	var cur *fileChange
	var body []string
	flush := func() {
		if cur == nil {
			return
		}
		o, n := unifiedDiffToTexts(strings.Join(body, "\n"))
		if cur.changeType != "add" {
			cur.oldText = o
		}
		if cur.changeType != "delete" {
			cur.newText = n
		}
		out = append(out, *cur)
		cur, body = nil, nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		if m := patchFileRE.FindStringSubmatch(line); m != nil {
			flush()
			cur = &fileChange{path: strings.TrimSpace(m[2]), changeType: strings.ToLower(m[1])}
			continue
		}
		if strings.HasPrefix(line, "*** ") {
			continue
		}
		if cur != nil {
			body = append(body, line)
		}
	}
	flush()
	return out
}

// fileChangeMessage is the Edit (or Write, for a new file) card of one patched file.
func fileChangeMessage(ch fileChange, toolID string) Message {
	name := "Edit"
	if ch.changeType == "add" {
		name = "Write"
	}
	in := map[string]any{"file_path": ch.path, "old_string": ch.oldText, "new_string": ch.newText}
	if ch.changeType == "delete" {
		in["deleted"] = true
	}
	return Message{Kind: KindToolUse, ToolName: name, ToolInput: jsonString(mustJSON(in)), ToolID: toolID}
}

// patchTextOf is the patch an apply_patch call carries: the custom tool's input, or the function
// call's {"input": ...} argument.
func patchTextOf(raw json.RawMessage) string {
	s, _ := rawText(raw)
	if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") {
		var a struct {
			Input string `json:"input"`
			Patch string `json:"patch"`
		}
		if json.Unmarshal([]byte(t), &a) == nil {
			if a.Input != "" {
				return a.Input
			}
			return a.Patch
		}
	}
	return s
}

// patchMessages are the cards of a patch: one per file, or one ApplyPatch card when no file
// header can be read.
func patchMessages(patch, callID string) []Message {
	changes := parseCodexPatch(patch)
	if len(changes) == 0 {
		return []Message{{Kind: KindToolUse, ToolName: "ApplyPatch",
			ToolInput: jsonString(mustJSON(map[string]any{"patch": patch, "files": []string{}})), ToolID: callID}}
	}
	out := make([]Message, 0, len(changes))
	for i, ch := range changes {
		out = append(out, fileChangeMessage(ch, callID+"#"+strconv.Itoa(i)))
	}
	return out
}

// ─── exec scripts ───────────────────────────────────────────────────────────

type execOp struct {
	kind          string // shell, stdin, patch, search, plan
	command       string
	justification string
	patch         string
	queries       []string
	todos         []planTodo
}

type planTodo struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

const jsLiteral = "(\"(?:\\\\.|[^\"\\\\])*\"|'(?:\\\\.|[^'\\\\])*'|`(?:\\\\.|[^`\\\\])*`)"

var (
	execCallRE  = regexp.MustCompile(`tools\.([A-Za-z_0-9]+)\s*\(`)
	literalRE   = regexp.MustCompile("(?s)" + jsLiteral)
	queryRE     = regexp.MustCompile(`(?s)(?:["']q["']|\bq)\s*:\s*` + jsLiteral)
	planEntryRE = regexp.MustCompile(`\{([^{}]*)\}`)
	arrayDeclRE = regexp.MustCompile(`(?s)\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*\[(.*?)\]\s*;`)
	jsEscapeRE  = regexp.MustCompile("\\\\([\\\\'`])")
	propertyREs sync.Map // key -> *regexp.Regexp
)

func propertyRE(key string) *regexp.Regexp {
	if re, ok := propertyREs.Load(key); ok {
		return re.(*regexp.Regexp)
	}
	k := regexp.QuoteMeta(key)
	re := regexp.MustCompile(`(?s)(?:["']` + k + `["']|\b` + k + `)\s*:\s*` + jsLiteral)
	propertyREs.Store(key, re)
	return re
}

// decodeJSLiteral turns a JavaScript string literal into its text; template interpolations stay as written.
func decodeJSLiteral(lit string) string {
	if len(lit) < 2 {
		return lit
	}
	if lit[0] == '"' {
		var s string
		if json.Unmarshal([]byte(lit), &s) == nil {
			return s
		}
		return lit[1 : len(lit)-1]
	}
	s := lit[1 : len(lit)-1]
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\r`, "\r")
	s = strings.ReplaceAll(s, `\t`, "\t")
	return jsEscapeRE.ReplaceAllString(s, "$1")
}

func readStringProperty(src, key string) (string, bool) {
	m := propertyRE(key).FindStringSubmatch(src)
	if m == nil {
		return "", false
	}
	return decodeJSLiteral(m[1]), true
}

// readCallArguments returns the argument source of the call whose "(" is at open, skipping
// parens inside string literals.
func readCallArguments(src string, open int) (string, bool) {
	depth := 0
	var quote byte
	for i := open; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return src[open+1 : i], true
			}
		}
	}
	return "", false
}

func readPatchLiteral(src string) (string, bool) {
	for _, m := range literalRE.FindAllString(src, -1) {
		if d := decodeJSLiteral(m); strings.Contains(d, "*** Begin Patch") {
			return d, true
		}
	}
	return "", false
}

func readMappedCommands(src string) []string {
	var out []string
	for _, m := range arrayDeclRE.FindAllStringSubmatch(src, -1) {
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(m[1]) + `\.map\s*\(`).MatchString(src) {
			continue
		}
		for _, lit := range literalRE.FindAllString(m[2], -1) {
			out = append(out, decodeJSLiteral(lit))
		}
	}
	return out
}

// parseCodexExecScript lists what one exec script does, in source order; empty means nothing
// recognizable (the call is then shown as code).
func parseCodexExecScript(src string) []execOp {
	if !strings.Contains(src, "tools.") {
		return nil
	}
	var ops []execOp
	mapped := false
	for _, loc := range execCallRE.FindAllStringSubmatchIndex(src, -1) {
		name := src[loc[2]:loc[3]]
		args, _ := readCallArguments(src, loc[1]-1)
		switch name {
		case "shell_command", "exec_command":
			cmd, ok := readStringProperty(args, "command")
			if !ok {
				cmd, ok = readStringProperty(args, "cmd")
			}
			if ok && cmd != "" {
				j, _ := readStringProperty(args, "justification")
				ops = append(ops, execOp{kind: "shell", command: cmd, justification: j})
				break
			}
			if !mapped {
				mapped = true
				for _, c := range readMappedCommands(src) {
					ops = append(ops, execOp{kind: "shell", command: c})
				}
			}
		case "write_stdin":
			chars, _ := readStringProperty(args, "chars")
			ops = append(ops, execOp{kind: "stdin", command: chars})
		case "apply_patch":
			p, ok := readPatchLiteral(args)
			if !ok {
				p, ok = readPatchLiteral(src)
			}
			if ok {
				ops = append(ops, execOp{kind: "patch", patch: p})
			}
		case "web__run", "web_search":
			var qs []string
			for _, m := range queryRE.FindAllStringSubmatch(args, -1) {
				qs = append(qs, decodeJSLiteral(m[1]))
			}
			if len(qs) > 0 {
				ops = append(ops, execOp{kind: "search", queries: qs})
			}
		case "update_plan":
			var todos []planTodo
			for _, m := range planEntryRE.FindAllStringSubmatch(args, -1) {
				c, ok := readStringProperty(m[1], "step")
				if !ok {
					c, ok = readStringProperty(m[1], "content")
				}
				if ok && c != "" {
					st, ok := readStringProperty(m[1], "status")
					if !ok {
						st = "pending"
					}
					todos = append(todos, planTodo{c, st})
				}
			}
			if len(todos) > 0 {
				ops = append(ops, execOp{kind: "plan", todos: todos})
			}
		}
	}
	return ops
}

// execMessages are the cards of one exec call, as CodeCLI draws them. The row that represents the
// script's main work keeps the call id and receives its output; the others get suffixed ids.
func execMessages(raw json.RawMessage, callID string) []Message {
	src, _ := rawText(raw)
	ops := parseCodexExecScript(src)
	var shell, stdin, patches, searches, plans []execOp
	for _, op := range ops {
		switch op.kind {
		case "shell":
			shell = append(shell, op)
		case "stdin":
			stdin = append(stdin, op)
		case "patch":
			patches = append(patches, op)
		case "search":
			searches = append(searches, op)
		case "plan":
			plans = append(plans, op)
		}
	}
	if len(ops) > 0 && len(shell) == 0 && len(stdin) > 0 {
		return nil // a bare stdin poll continues a running command
	}
	if len(ops) == 0 {
		return []Message{{Kind: KindToolUse, ToolName: "exec", ToolInput: toolInputOf(raw), ToolID: callID}}
	}
	var out []Message
	owned := false
	next := func() string {
		if !owned {
			owned = true
			return callID
		}
		return callID + "~" + strconv.Itoa(len(out))
	}
	if len(shell) > 0 {
		cmds := make([]string, len(shell))
		desc := ""
		for i, s := range shell {
			cmds[i] = s.command
			if desc == "" {
				desc = s.justification
			}
		}
		in := map[string]string{"command": strings.Join(cmds, "\n")}
		if desc != "" {
			in["description"] = desc
		}
		out = append(out, Message{Kind: KindToolUse, ToolName: "Bash", ToolInput: jsonString(mustJSON(in)), ToolID: next()})
	}
	for _, s := range searches {
		out = append(out, Message{Kind: KindToolUse, ToolName: "WebSearch",
			ToolInput: jsonString(mustJSON(map[string]string{"query": strings.Join(s.queries, " | ")})), ToolID: next()})
	}
	for _, p := range plans {
		out = append(out, Message{Kind: KindToolUse, ToolName: "TodoWrite",
			ToolInput: jsonString(mustJSON(map[string]any{"todos": p.todos})), ToolID: next(), ToolResult: &ToolResult{}})
	}
	if len(patches) > 0 {
		var changes []fileChange
		for _, p := range patches {
			changes = append(changes, parseCodexPatch(p.patch)...)
		}
		for i, ch := range changes {
			id := callID + "#" + strconv.Itoa(i)
			if i == 0 {
				id = next()
			}
			out = append(out, fileChangeMessage(ch, id))
		}
	}
	// Rows with a suffixed id get no output row of their own: they are closed here.
	for i := range out {
		if strings.Contains(out[i].ToolID, "~") && out[i].ToolResult == nil {
			out[i].ToolResult = &ToolResult{}
		}
	}
	return out
}

// localShellCommand is the command line of a local_shell_call action.
func localShellCommand(raw json.RawMessage) string {
	var a struct {
		Command []string `json:"command"`
	}
	if json.Unmarshal(raw, &a) != nil || len(a.Command) == 0 {
		return ""
	}
	if n := len(a.Command); n == 3 && (a.Command[1] == "-lc" || a.Command[1] == "-c" || strings.EqualFold(a.Command[1], "-Command")) {
		return a.Command[2]
	}
	return strings.Join(a.Command, " ")
}
