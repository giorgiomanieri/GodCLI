package mcpsessions

// Tool is one tool as tools/list describes it.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

const providerDesc = "The agent of the session, as list_sessions gives it (for example claude or codex)."

// modelDesc describes the model a start may choose.
const modelDesc = "The model the agent starts with (for example gpt-6.3-astra for codex, opus for claude). It applies only when this starts the agent; left out, the agent's default."

// Tools are the tools of the sessions MCP server. None of them deletes anything for good.
var Tools = []Tool{
	{
		Name:        "list_projects",
		Description: "Lists the projects of the GodCLI sidebar that are not archived, with the folder (path), name and session count of each.",
		InputSchema: obj(map[string]any{}),
	},
	{
		Name: "list_sessions",
		Description: "Lists the sessions of the GodCLI sidebar, newest first, with the provider, id, title, project folder and last activity of each, " +
			"what it is doing now (state: working, waiting, starting, idle or closed) and whether it runs in GodCLI (open). stuck is there when every turn of a session fails, with the error: do not wait for it. total counts them all.",
		InputSchema: obj(map[string]any{
			"project":         str("Only this project: the path of its folder from list_projects."),
			"includeArchived": boolean("true lists the archived sessions too."),
			"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "At most this many (100 if left out, 200 at most)."},
		}),
	},
	{
		Name: "open_session",
		Description: "Gives a message to a GodCLI session, starting its agent if it is closed and resuming its conversation. " +
			"Use it on your own initiative when work or a message belongs to another session: a closed session is not out of reach. " +
			"Without sessionId it starts a new session in project. The message reaches it as a prompt marked as coming from another session, not from the user. " +
			"Refused for the session you run in. A Claude or Codex session that is working reads the message in its running turn, at its next step (midTurn: true): set afterTurn for what can wait: it reads it when the turn ends, or after 2 minutes if the turn goes on. " +
			"One that asks the person a question reads it at once too; one waiting for a permission gets it as soon as they answer, and another agent that is working when its turn ends (queued: true). In both cases do not send it again. It can take up to a minute; " +
			"an agent still starting after that answers starting: true, and the message reaches it once it is ready (do not send it again).",
		InputSchema: obj(map[string]any{
			"provider":  str(providerDesc),
			"sessionId": str("The session id from list_sessions. Left out, a new session starts."),
			"project":   str("The folder of a new session: a project path from list_projects. Needed without sessionId."),
			"message":   str("What to tell it. It knows nothing of this conversation, so the message must stand alone."),
			"model":     str(modelDesc),
			"title":     str("The name of a new session in the GodCLI sidebar (for example the role it has). Give it: left out, the session is named after its first message."),
			"afterTurn": boolean("true keeps the message until the session's running turn ends, 2 minutes at most. Default false: it reads it while it works."),
		}, "provider", "message"),
	},
	{
		Name: "local_agent",
		Description: "Hands a self-contained task to GodCLI's own agent running on another model (an open-weight model on this computer through Ollama, or a model of an OpenAI-compatible API such as DeepSeek: no plan limits of yours) and returns its final answer. " +
			"Use it for bulk work that does not need the strongest model: searching and reading code, summarising files or logs, listing, simple or repetitive edits. " +
			"It knows nothing of this conversation, so the task must stand alone and say what to return. It is slower than you; it can take minutes. " +
			"By default it only reads; set write to let it change files inside the folder. " +
			"It has file, search and shell tools of its own; give it in mcp_servers only the MCP servers the task needs (each one fills its small context).",
		InputSchema: obj(map[string]any{
			"task":    str("The task, complete in itself, with what the answer must contain."),
			"project": str("The folder it works in: a project path from list_projects. Left out, the folder this session runs in."),
			"write":   boolean("Let it create and change files inside the folder. Default false: read only."),
			"engine": map[string]any{"type": "string", "enum": []string{"ollama", "api"},
				"description": "Where the model runs: ollama (on this computer) or api (an OpenAI-compatible API saved in GodCLI, such as DeepSeek). Left out: Ollama when it is installed, else the API."},
			"model": str("With engine ollama, the Ollama model (for example qwen3:8b; left out, the first downloaded model that takes tools). With engine api, endpoint/model (for example deepseek/deepseek-chat; left out, the first saved one)."),
			"mcp_servers": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
				"description": "MCP servers it may use for this task, by the names you have them (the <server> of your mcp__<server>__<tool> tools), for example [\"blender\"]. Only those the task needs; left out, none. godcli-sessions cannot be given."},
		}, "task"),
	},
	{
		Name: "cloud_run",
		Description: "Runs a shell command (bash, Linux) on Anthropic's cloud machine instead of this computer, for tests, builds and checks that need no Windows, no graphics card and no files outside the project's approved list. " +
			"It works on this folder's last commit; name in files the uncommitted ones to send as they are now. Only files the user approved are sent (cloud_runs lists the patterns). " +
			"Runs of a project go one at a time, about 4 processors and 16 GB. It answers at once with an id, and the result comes to this session as a message when the run ends: do not wait or poll. " +
			"The folder there is new each time. Works only in projects where the user turned cloud runs on; it uses the user's Claude plan a little, so put several commands in one run.",
		InputSchema: obj(map[string]any{
			"command": str("The command, run by bash at the root of the repository. Its exit code and the end of its output come back."),
			"files":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Uncommitted files to send in their present state, relative to the repository's root."},
			"overlay": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Folders inside the project that hold a change kept apart, with the project's own layout inside (such as a delivery folder with Assets/… and prova/… in it), even if git ignores them. " +
				"Their files are laid over the copy, in the order given; those whose place is not among the approved patterns are left out and counted in the result. No new approval from the user is needed."},
			"minutes": map[string]any{"type": "integer", "minimum": 1, "maximum": 180, "description": "The command is stopped after this long (60 if left out)."},
			"report":  boolean("false: no message when it ends (true if left out)."),
		}, "command"),
	},
	{
		Name:        "cloud_runs",
		Description: "Lists the cloud runs of this project, newest first, with the file patterns the user approved; with id, that run and its output; with id and cancel, stops it.",
		InputSchema: obj(map[string]any{
			"id":     str("A run's id, from cloud_run."),
			"cancel": boolean("true stops that run. Only one you asked for."),
		}),
	},
	{
		Name: "answer_permission",
		Description: "Answers a permission request of a session nested under this one, in the user's place. It works only " +
			"for a request GodCLI handed to it in a message. Read the whole command first; when in doubt, refuse.",
		InputSchema: obj(map[string]any{
			"id":     str("The request's id, from GodCLI's message."),
			"allow":  boolean("true lets it run, once; false refuses it."),
			"reason": str("Why; for a refusal, what that session should do instead. It is told this."),
		}, "id", "allow", "reason"),
	},
	{
		Name: "create_nested_session",
		Description: "Creates an autonomous GodCLI session nested under this one and starts it on message. It is a full, independent session the user can open and write to: " +
			"NOT a subagent, and its result does not come back here. Use it when the user asks for a nested or separate session, or on your own initiative when work needs a session of its own and none that exists fits. " +
			"It knows nothing of this conversation, so the message must stand alone. Sessions nest 2 levels deep at most. " +
			"An agent still starting after about a minute answers starting: true; it is filed under this session once it has an id.",
		InputSchema: obj(map[string]any{
			"provider": str("The agent of the new session (for example claude or codex)."),
			"message":  str("Its first task."),
			"title":    str("Its name in the GodCLI sidebar (for example the role it has, such as \"Prove\"). Give it: left out, the session is named after its first message."),
			"project":  str("Its folder: a project path from list_projects. Left out, the folder this session runs in."),
			"model":    str(modelDesc),
		}, "provider", "message"),
	},
	{
		Name:        "rename_project",
		Description: "Changes the name a project has in the GodCLI sidebar. Its folder keeps its name and place. An empty name goes back to the folder's. Use it when the user asks for it.",
		InputSchema: obj(map[string]any{
			"path": str("The folder of the project, from list_projects."),
			"name": str("The new name."),
		}, "path", "name"),
	},
	{
		Name:        "archive_project",
		Description: "Hides a project and its sessions from the GodCLI sidebar, or shows it again. No file or session is deleted. Use it when the user asks for it.",
		InputSchema: obj(map[string]any{
			"path":     str("The folder of the project, from list_projects."),
			"archived": boolean("true hides it (the default), false shows it again."),
		}, "path"),
	},
	{
		Name: "archive_sessions",
		Description: "Hides sessions from the GodCLI sidebar, or shows them again. Nothing is deleted. Each session gets its own result; " +
			"the session you run in and sessions that are working are left as they are. At most 50 at a time. Use it when the user asks for it.",
		InputSchema: obj(map[string]any{
			"sessions": map[string]any{
				"type": "array", "minItems": 1, "maxItems": 50, "description": "The sessions, from list_sessions.",
				"items": obj(map[string]any{"provider": str(providerDesc), "sessionId": str("The session id.")}, "provider", "sessionId"),
			},
			"archived": boolean("true hides them (the default), false shows them again."),
		}, "sessions"),
	},
	{
		Name:        "add_project",
		Description: "Adds an existing folder to the GodCLI sidebar as a project. Use it when the user asks for it.",
		InputSchema: obj(map[string]any{"path": str("The absolute path of the folder.")}, "path"),
	},
}

// HasTool reports whether name is one of Tools.
func HasTool(name string) bool {
	for _, t := range Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}
