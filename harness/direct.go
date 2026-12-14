package harness

// Direct is how a harness is launched to serve as a model in direct mode
// (package llm), as opposed to running as itself: the caller's system prompt
// in place of the harness's own, none of its built-in tools, no settings,
// rules, skills, memory or context files of its own, and the caller's tools
// from an MCP server the caller serves for the session. The harness never
// runs a tool: the server holds each call until the caller has its result.
//
// A nil Direct means the harness has no measured way to be launched so;
// Claude Code is driven natively by llm.Claude and has none here. Each field
// is a measurement of the version in Measured, made by harness-test's
// direct probe; a flag that only appears in --help is not enough.
type Direct struct {
	// Args are appended to the session launch command. They may use
	// {{.SystemPrompt}}, the prompt's text; {{.SystemPromptFile}}, a file
	// holding it, for an agent whose flag takes a path; {{.Dir}}, a
	// directory of the conversation's own outside its working directory,
	// where Files are written; and {{.MCPURL}} and {{.MCPToken}}, the tool
	// server's address and the bearer token it wants.
	Args []string

	// Env is set on the child, with the same placeholders.
	Env map[string]string

	// Files are written into {{.Dir}} before launch, by name, their
	// contents with the same placeholders: a settings file an agent is
	// pointed at with a flag or variable. A name may use the placeholders
	// too, and {{.WorkDir}}, the session's working directory, for a
	// settings file an agent reads only from its project.
	Files map[string]string

	// MCPInArgs reports that Args or Files declare the tool server, so it
	// is not also given to the session (ACP session/new). For an agent
	// whose session MCP servers are dropped in the mode Args select.
	MCPInArgs bool

	// ToolName is the name the model is given for one of the caller's tools,
	// with {{.Server}} and {{.Tool}}: how the harness namespaces MCP tools.
	// Empty is the tool's own name. History a restart writes names the
	// caller's tool calls the same way, so they match the tools offered.
	ToolName string
	// ToolNameVersions are the ToolName templates of earlier versions, each
	// with the versions that used it; ToolName holds for the rest. droid
	// gave "agentbrowser___probe_echo" before 1.32.2 and
	// "agentbrowser__probe_echo" from it.
	ToolNameVersions map[string]VersionRange

	// ApprovalPrefix starts the title the harness gives a permission
	// request for one of the caller's tools, for a harness that titles them
	// by server and a display name rather than by ToolName (droid 1.0.0:
	// "agentbrowser: Probe echo" for probe_echo). The server holds only the
	// caller's tools, so a request under it is for one of them. Empty
	// matches by tool name alone.
	ApprovalPrefix string

	// ContinuePrompt is sent after a restart whose written session ends in
	// tool results, for an agent that will not start a turn without a
	// prompt. Empty is "Continue.".
	ContinuePrompt string

	// SessionHome is the home directory a restart writes the agent's
	// session under, with the same placeholders, for a row whose Env moves
	// the agent's own home (kiro's KIRO_HOME). Empty is the user's home.
	SessionHome string

	// Requests are sent to the session once it is open, new or resumed,
	// before its first prompt: for an agent that takes a system prompt or
	// setting only as a request of its own protocol (goose's ACP extension
	// _goose/unstable/session/system-prompt/set). Param values use the same
	// placeholders and {{.SessionID}}, the agent's ID for the session.
	Requests []DirectRequest

	// Measured is the version and date the direct probe passed on.
	Measured string

	// Partial says why the harness runs as a model but not as a pure one:
	// its own system prompt or built-in tools stay with the caller's.
	// Empty is pure. A caller offering direct mode offers only pure rows;
	// a partial row is kept as the measurement.
	Partial string
	// PartialVersions are the versions Partial holds for; zero is every
	// version. Older versions measured pure stay pure: kimi is partial from
	// 2.6.0 and was pure on 2.2.0.
	PartialVersions VersionRange
}

// Pure reports whether the row runs the harness as a model with the
// caller's system prompt and tools in place of its own.
func (d *Direct) Pure() bool { return d != nil && d.Partial == "" }

// PureAt is Pure for one installed version, with PartialVersions applied.
func (d *Direct) PureAt(version string) bool {
	return d != nil && (d.Partial == "" || !d.PartialVersions.Contains(version))
}

// ToolNameAt is ToolName for one installed version, with ToolNameVersions
// applied. A version that cannot be read gets ToolName.
func (d *Direct) ToolNameAt(version string) string {
	for name, r := range d.ToolNameVersions {
		if r.Contains(version) {
			return name
		}
	}
	return d.ToolName
}

// DirectRequest is one request of Direct.Requests: a method and its params,
// sent as a JSON object of strings.
type DirectRequest struct {
	Method string
	Params map[string]string
}
