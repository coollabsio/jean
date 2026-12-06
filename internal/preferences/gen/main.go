// Command gen writes types_gen.go and prompts_gen.go from the Rust reference
// in jean-core. Run it with `go generate ./internal/preferences/` after the
// Rust structs, their serde attributes, their defaults, or the default magic
// prompts change.
//
// It reads Rust source with a small line parser that fits the formatting
// rustfmt gives these files. Anything it does not understand stops it with an
// error, so a Rust change can never produce a silently wrong Go struct.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const rustRoot = "../../jean-core/src"

// structs lists the Rust structs to mirror, in output order.
var structs = []struct{ file, name string }{
	{"lib.rs", "AppPreferences"},
	{"lib.rs", "CustomCliProfile"},
	{"lib.rs", "CodexProviderProfile"},
	{"lib.rs", "PiProviderProfile"},
	{"lib.rs", "PiProviderModel"},
	{"lib.rs", "MagicPrompts"},
	{"lib.rs", "MagicPromptModels"},
	{"lib.rs", "MagicCodeReviewConfig"},
	{"lib.rs", "MagicPromptProviders"},
	{"lib.rs", "MagicPromptBackends"},
	{"lib.rs", "MagicPromptReasoningEfforts"},
	{"lib.rs", "MagicPromptModes"},
	{"lib.rs", "UIState"},
	{"lib.rs", "AutoResumeEntry"},
	{"lib.rs", "LastOpenedEntry"},
	{"lib.rs", "TerminalInstancePersisted"},
	{"lib.rs", "BrowserTabPersisted"},
	{"lib.rs", "PendingImageDraft"},
	{"lib.rs", "PendingTextFileDraft"},
	{"lib.rs", "PendingTableRowsDraft"},
	{"lib.rs", "PendingFileDraft"},
	{"lib.rs", "PendingSkillDraft"},
	{"lib.rs", "ProjectCanvasSettings"},
	{"chat/types.rs", "LabelData"},
}

// handWritten are Rust default fns whose bodies need code (cfg, maps). The
// Go package defines a function with the camelCase name.
var handWritten = map[string]bool{
	"default_terminal":    true,
	"default_keybindings": true,
}

// prompts maps Go constant names to the Rust item that holds the text and the
// index of the string literal inside that item.
var prompts = []struct {
	goName, file, item string
	index              int
}{
	{"DefaultInvestigateIssuePrompt", "lib.rs", "fn default_investigate_issue_prompt(", 0},
	{"DefaultInvestigatePRPrompt", "lib.rs", "fn default_investigate_pr_prompt(", 0},
	{"DefaultPRContentPrompt", "lib.rs", "fn default_pr_content_prompt(", 0},
	{"DefaultCommitMessagePrompt", "lib.rs", "fn default_commit_message_prompt(", 0},
	{"DefaultCodeReviewPrompt", "lib.rs", "fn default_code_review_prompt(", 0},
	{"DefaultContextSummaryPrompt", "lib.rs", "fn default_context_summary_prompt(", 0},
	{"DefaultResolveConflictsPrompt", "lib.rs", "fn default_resolve_conflicts_prompt(", 0},
	{"DefaultInvestigateWorkflowRunPrompt", "lib.rs", "fn default_investigate_workflow_run_prompt(", 0},
	{"DefaultInvestigateSecurityAlertPrompt", "lib.rs", "fn default_investigate_security_alert_prompt(", 0},
	{"DefaultInvestigateAdvisoryPrompt", "lib.rs", "fn default_investigate_advisory_prompt(", 0},
	{"DefaultInvestigateLinearIssuePrompt", "lib.rs", "fn default_investigate_linear_issue_prompt(", 0},
	{"DefaultInvestigateSentryIssuePrompt", "lib.rs", "fn default_investigate_sentry_issue_prompt(", 0},
	{"DefaultReleaseNotesPrompt", "lib.rs", "fn default_release_notes_prompt(", 0},
	{"DefaultSessionNamingPrompt", "lib.rs", "fn default_session_naming_prompt(", 0},
	{"DefaultReviewCommentsPrompt", "lib.rs", "fn default_review_comments_prompt(", 0},
	{"DefaultGlobalSystemPrompt", "lib.rs", "fn default_global_system_prompt(", 0},
	{"DefaultProviderSwitchHandoffPrompt", "lib.rs", "fn default_provider_switch_handoff_prompt(", 0},
	{"DefaultServerSystemPrompt", "projects/servers.rs", "fn default_server_system_prompt(", 0},
	{"legacyParallelExecutionPrompt", "lib.rs", "fn legacy_parallel_execution_prompt_before_subagent_strategy(", 0},
	{"parallelExecutionSubagentSection", "lib.rs", "fn default_parallel_execution_prompt(", 1},
	{"legacyCommitMessagePrompt0", "lib.rs", "fn legacy_commit_message_prompts(", 0},
	{"legacyCommitMessagePrompt1", "lib.rs", "fn legacy_commit_message_prompts(", 1},
	{"legacyCommitMessagePrompt2", "lib.rs", "fn legacy_commit_message_prompts(", 2},
	{"previousDefaultGlobalSystemPrompt", "lib.rs", "const PREVIOUS_DEFAULT_GLOBAL_SYSTEM_PROMPT:", 0},
	{"legacySubagentStrategySection", "lib.rs", "const LEGACY_SUBAGENT_STRATEGY_SECTION:", 0},
	{"legacyUIVerificationRules", "lib.rs", "const LEGACY_UI_VERIFICATION_RULES:", 0},
	{"uiVerificationRulesStart", "lib.rs", "const UI_VERIFICATION_RULES_START:", 0},
	{"uiVerificationRulesEnd", "lib.rs", "const UI_VERIFICATION_RULES_END:", 0},
	{"secretsSectionStart", "lib.rs", "const SECRETS_SECTION_START:", 0},
	{"linksSectionStart", "lib.rs", "const LINKS_SECTION_START:", 0},
	{"securitySectionStart", "lib.rs", "const SECURITY_SECTION_START:", 0},
	{"branchRuleLine", "lib.rs", "const BRANCH_RULE_LINE:", 0},
	{"agentBrowserScreenshotRule", "lib.rs", "const AGENT_BROWSER_SCREENSHOT_RULE:", 0},
	{"finalReviewCapabilityPrompt", "lib.rs", `("final_review", "Final review",`, 0},
}

var initialisms = map[string]string{
	"id": "ID", "ids": "IDs", "url": "URL", "ui": "UI", "ai": "AI", "cli": "CLI", "mcp": "MCP",
	"api": "API", "http": "HTTP", "pr": "PR", "json": "JSON", "wsl": "WSL", "gh": "GH",
}

type field struct {
	rustName, rustType string
	goName, goType     string
	defaultFn          string // `default = "fn"`
	typeDefault        bool   // bare `default`
	alias              string
	skipIf             string
	skipSerializing    bool
}

type rustStruct struct {
	name            string
	containerDflt   bool
	deriveDefault   bool
	fields          []field
	defaultImplExpr map[string]string // field -> Rust expression in `impl Default`
}

type generator struct {
	files     map[string]string
	consts    map[string]string // Rust &str consts by name, for CONST.to_string()
	known     map[string]*rustStruct
	defaultFn map[string]string // memoized Go expr per Rust default fn
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run() error {
	g := &generator{files: map[string]string{}, consts: map[string]string{}, known: map[string]*rustStruct{}, defaultFn: map[string]string{}}
	for _, f := range []string{"lib.rs", "chat/types.rs", "projects/servers.rs", "muse_cli/commands.rs"} {
		data, err := os.ReadFile(filepath.Join(rustRoot, f))
		if err != nil {
			return err
		}
		g.files[f] = string(data)
	}
	constRe := regexp.MustCompile(`(?m)^\s*pub(?:\(crate\))? const ([A-Z_]+): &str = "([^"\\]*)";`)
	for _, src := range g.files {
		for _, m := range constRe.FindAllStringSubmatch(src, -1) {
			g.consts[m[1]] = m[2]
		}
	}
	var parsed []*rustStruct
	for _, s := range structs {
		st, err := parseStruct(g.files[s.file], s.name)
		if err != nil {
			return err
		}
		g.known[st.name] = st
		parsed = append(parsed, st)
	}
	for _, st := range parsed {
		if !st.deriveDefault {
			impl, err := parseDefaultImpl(g.files["lib.rs"], st.name)
			if err != nil {
				return err
			}
			st.defaultImplExpr = impl
		}
	}

	var b bytes.Buffer
	b.WriteString("// Code generated by go run ./gen from jean-core; DO NOT EDIT.\n\npackage preferences\n\nimport \"encoding/json\"\n\n")
	for _, st := range parsed {
		if err := g.emitStruct(&b, st); err != nil {
			return fmt.Errorf("%s: %w", st.name, err)
		}
	}
	if err := writeGo("types_gen.go", b.Bytes()); err != nil {
		return err
	}

	b.Reset()
	b.WriteString("// Code generated by go run ./gen from jean-core; DO NOT EDIT.\n\npackage preferences\n\n")
	for _, p := range prompts {
		text, err := stringLiteralAfter(g.files[p.file], p.item, p.index)
		if err != nil {
			return fmt.Errorf("prompt %s: %w", p.goName, err)
		}
		fmt.Fprintf(&b, "const %s = %s\n\n", p.goName, strconv.Quote(text))
	}
	return writeGo("prompts_gen.go", b.Bytes())
}

func writeGo(name string, src []byte) error {
	out, err := format.Source(src)
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", name, err, src)
	}
	return os.WriteFile(name, out, 0o644)
}

// --- Rust struct parsing ---

var (
	fieldRe = regexp.MustCompile(`^pub (\w+): (.+),$`)
	serdeRe = regexp.MustCompile(`^#\[serde\((.*)\)\]$`)
)

func parseStruct(src, name string) (*rustStruct, error) {
	lines := strings.Split(src, "\n")
	start := -1
	for i, l := range lines {
		if l == "pub struct "+name+" {" {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("struct %s not found", name)
	}
	st := &rustStruct{name: name}
	for i := start - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(l, "//"):
			continue
		case strings.HasPrefix(l, "#[derive("):
			st.deriveDefault = regexp.MustCompile(`\bDefault\b`).MatchString(l)
			continue
		case l == "#[serde(default)]":
			st.containerDflt = true
			continue
		case strings.HasPrefix(l, "#["):
			return nil, fmt.Errorf("%s: unknown container attribute %q", name, l)
		}
		break
	}
	var pending []string
	for _, raw := range lines[start+1:] {
		if raw == "}" {
			return st, nil
		}
		l := strings.TrimSpace(raw)
		if l == "" || strings.HasPrefix(l, "//") {
			continue
		}
		if m := serdeRe.FindStringSubmatch(l); m != nil {
			pending = append(pending, splitTop(m[1])...)
			continue
		}
		if strings.HasPrefix(l, "#[") {
			return nil, fmt.Errorf("%s: unknown field attribute %q", name, l)
		}
		if i := strings.Index(l, "//"); i >= 0 {
			l = strings.TrimSpace(l[:i])
		}
		m := fieldRe.FindStringSubmatch(l)
		if m == nil {
			return nil, fmt.Errorf("%s: cannot parse field line %q", name, raw)
		}
		f := field{rustName: m[1], rustType: m[2], goName: goName(m[1])}
		for _, attr := range pending {
			k, v, _ := strings.Cut(attr, "=")
			k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"`)
			switch k {
			case "default":
				if v == "" {
					f.typeDefault = true
				} else {
					f.defaultFn = v
				}
			case "alias":
				f.alias = v
			case "skip_serializing_if":
				f.skipIf = v
			case "skip_serializing":
				f.skipSerializing = true
			default:
				return nil, fmt.Errorf("%s.%s: unknown serde attribute %q", name, f.rustName, attr)
			}
		}
		pending = nil
		var err error
		if f.goType, err = goType(f.rustType); err != nil {
			return nil, fmt.Errorf("%s.%s: %w", name, f.rustName, err)
		}
		st.fields = append(st.fields, f)
	}
	return nil, fmt.Errorf("struct %s not closed", name)
}

func splitTop(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseDefaultImpl(src, name string) (map[string]string, error) {
	i := strings.Index(src, "impl Default for "+name+" {")
	if i < 0 {
		return nil, nil
	}
	body := src[i:]
	const open = "\n        Self {\n"
	j := strings.Index(body, open)
	end := strings.Index(body, "\n        }\n")
	if j < 0 || end < 0 {
		return nil, fmt.Errorf("impl Default for %s: unexpected shape", name)
	}
	out := map[string]string{}
	for _, l := range strings.Split(body[j+len(open):end], "\n") {
		l = strings.TrimSpace(l)
		if c := strings.Index(l, "//"); c >= 0 {
			l = strings.TrimSpace(l[:c])
		}
		if l == "" {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSuffix(l, ","), ":")
		if !ok {
			return nil, fmt.Errorf("impl Default for %s: cannot parse %q", name, l)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

// --- Type and value mapping ---

func goName(snake string) string {
	var b strings.Builder
	for _, p := range strings.Split(snake, "_") {
		if up, ok := initialisms[p]; ok {
			b.WriteString(up)
		} else if p != "" {
			b.WriteString(strings.ToUpper(p[:1]) + p[1:])
		}
	}
	return b.String()
}

func goType(t string) (string, error) {
	t = strings.TrimSpace(t)
	if inner, ok := generic(t, "Option"); ok {
		g, err := goType(inner)
		return "*" + g, err
	}
	if inner, ok := generic(t, "Vec"); ok {
		g, err := goType(inner)
		return "[]" + g, err
	}
	for _, m := range []string{"std::collections::HashMap", "std::collections::BTreeMap", "HashMap", "BTreeMap"} {
		if inner, ok := generic(t, m); ok {
			k, v, ok := strings.Cut(inner, ",")
			if !ok {
				return "", fmt.Errorf("bad map type %q", t)
			}
			gk, err := goType(k)
			if err != nil {
				return "", err
			}
			gv, err := goType(v)
			return "map[" + gk + "]" + gv, err
		}
	}
	switch t {
	case "String":
		return "string", nil
	case "bool", "uint16":
		return t, nil
	case "u16":
		return "uint16", nil
	case "u32":
		return "uint32", nil
	case "u64":
		return "uint64", nil
	case "f64":
		return "float64", nil
	case "Value":
		return "json.RawMessage", nil
	}
	name := t[strings.LastIndex(t, ":")+1:]
	if regexp.MustCompile(`^[A-Z]\w*$`).MatchString(name) {
		return name, nil
	}
	return "", fmt.Errorf("unsupported Rust type %q", t)
}

func generic(t, name string) (string, bool) {
	if strings.HasPrefix(t, name+"<") && strings.HasSuffix(t, ">") {
		return t[len(name)+1 : len(t)-1], true
	}
	return "", false
}

// zeroValue is Rust's Default::default() for a type, with empty (not nil)
// collections so they serialize as [] and {} like serde.
func (g *generator) zeroValue(goT string) string {
	switch {
	case strings.HasPrefix(goT, "*"):
		return "nil"
	case strings.HasPrefix(goT, "[]"), strings.HasPrefix(goT, "map["):
		return goT + "{}"
	case goT == "string":
		return `""`
	case goT == "bool":
		return "false"
	case goT == "json.RawMessage":
		return `json.RawMessage("null")`
	case strings.HasPrefix(goT, "uint"), goT == "float64":
		return "0"
	}
	return "default" + goT + "()"
}

var (
	strLitRe   = regexp.MustCompile(`^"([^"\\]*)"\.to_string\(\)$`)
	callRe     = regexp.MustCompile(`^(\w+)\(\)$`)
	constUseRe = regexp.MustCompile(`^(?:\w+::)*([A-Z_]+)\.to_string\(\)$`)
	numRe      = regexp.MustCompile(`^\d+$`)
)

// expr turns a Rust default expression into Go, given the field's Go type.
func (g *generator) expr(e, goT string) (string, error) {
	switch {
	case e == "None":
		return "nil", nil
	case e == "true" || e == "false" || numRe.MatchString(e):
		return e, nil
	case e == "Vec::new()" || e == "String::new()" || e == "Default::default()" ||
		strings.HasSuffix(e, "HashMap::new()") || strings.HasSuffix(e, "BTreeMap::new()"):
		return g.zeroValue(goT), nil
	}
	if m := strLitRe.FindStringSubmatch(e); m != nil {
		return strconv.Quote(m[1]), nil
	}
	if m := constUseRe.FindStringSubmatch(e); m != nil {
		v, ok := g.consts[m[1]]
		if !ok {
			return "", fmt.Errorf("unknown const %s", m[1])
		}
		return strconv.Quote(v), nil
	}
	if strings.HasSuffix(e, "::default()") {
		return "default" + strings.TrimSuffix(e, "::default()") + "()", nil
	}
	if m := callRe.FindStringSubmatch(e); m != nil {
		return g.defaultFnExpr(m[1], goT)
	}
	return "", fmt.Errorf("unsupported default expression %q", e)
}

func (g *generator) defaultFnExpr(fn, goT string) (string, error) {
	if handWritten[fn] {
		return lowerCamel(fn) + "()", nil
	}
	if v, ok := g.defaultFn[fn]; ok {
		return v, nil
	}
	src := g.files["lib.rs"]
	i := strings.Index(src, "\nfn "+fn+"() -> ")
	if i < 0 {
		return "", fmt.Errorf("default fn %s not found", fn)
	}
	body := src[i:]
	open := strings.Index(body, "{\n")
	end := strings.Index(body, "\n}\n")
	var stmts []string
	for _, l := range strings.Split(body[open+2:end], "\n") {
		if c := strings.Index(l, "//"); c >= 0 {
			l = l[:c]
		}
		if l = strings.TrimSpace(l); l != "" {
			stmts = append(stmts, l)
		}
	}
	if len(stmts) != 1 {
		return "", fmt.Errorf("default fn %s has a multi-statement body; add it to handWritten", fn)
	}
	v, err := g.expr(stmts[0], goT)
	if err != nil {
		return "", fmt.Errorf("default fn %s: %w", fn, err)
	}
	g.defaultFn[fn] = v
	return v, nil
}

func lowerCamel(snake string) string {
	n := goName(snake)
	return strings.ToLower(n[:1]) + n[1:]
}

// --- Emission ---

func (g *generator) emitStruct(b *bytes.Buffer, st *rustStruct) error {
	fmt.Fprintf(b, "// %s mirrors the Rust struct of the same name.\ntype %s struct {\n", st.name, st.name)
	for _, f := range st.fields {
		tag := f.rustName
		switch {
		case f.skipSerializing:
			tag = "-"
		case f.skipIf != "":
			if !omitemptyMatches(f.skipIf, f.goType) {
				return fmt.Errorf("%s: skip_serializing_if %q has no omitempty equivalent for %s", f.rustName, f.skipIf, f.goType)
			}
			tag += ",omitempty"
		}
		fmt.Fprintf(b, "\t%s %s `json:%q`\n", f.goName, f.goType, tag)
	}
	b.WriteString("}\n\n")

	// Rust's Default impl, when the struct has one.
	if st.deriveDefault || st.defaultImplExpr != nil {
		fmt.Fprintf(b, "// default%s is Rust's %s::default().\nfunc default%s() %s {\n\treturn %s{\n", st.name, st.name, st.name, st.name, st.name)
		for _, f := range st.fields {
			v := g.zeroValue(f.goType)
			if st.defaultImplExpr != nil {
				e, ok := st.defaultImplExpr[f.rustName]
				if !ok {
					return fmt.Errorf("impl Default misses %s", f.rustName)
				}
				var err error
				if v, err = g.expr(e, f.goType); err != nil {
					return fmt.Errorf("impl Default %s: %w", f.rustName, err)
				}
			}
			fmt.Fprintf(b, "\t\t%s: %s,\n", f.goName, v)
		}
		b.WriteString("\t}\n}\n\n")
	}

	// UnmarshalJSON with serde's rules for missing keys, aliases, and null.
	fmt.Fprintf(b, "// UnmarshalJSON decodes like serde: missing keys take the field default,\n// required keys and null for non-Option fields are errors, unknown keys are dropped.\n")
	fmt.Fprintf(b, "func (x *%s) UnmarshalJSON(data []byte) error {\n\tobj, err := decodeObject(data, %q)\n\tif err != nil {\n\t\treturn err\n\t}\n", st.name, st.name)
	if st.containerDflt {
		fmt.Fprintf(b, "\tcontainer := default%s()\n", st.name)
	}
	fmt.Fprintf(b, "\t*x = %s{\n", st.name)
	for _, f := range st.fields {
		var v string
		switch {
		case f.defaultFn != "":
			var err error
			if v, err = g.defaultFnExpr(f.defaultFn, f.goType); err != nil {
				return err
			}
		case f.typeDefault:
			v = g.zeroValue(f.goType)
		case st.containerDflt:
			v = "container." + f.goName
		case strings.HasPrefix(f.goType, "*"):
			v = "nil" // serde treats a missing Option as None
		default:
			continue // required
		}
		fmt.Fprintf(b, "\t\t%s: %s,\n", f.goName, v)
	}
	b.WriteString("\t}\n\treturn firstError(\n")
	for _, f := range st.fields {
		required := f.defaultFn == "" && !f.typeDefault && !st.containerDflt && !strings.HasPrefix(f.goType, "*")
		nullable := strings.HasPrefix(f.goType, "*") || f.goType == "json.RawMessage"
		fmt.Fprintf(b, "\t\tdecodeField(obj, fieldSpec{key: %q, alias: %q, required: %t, nullable: %t}, &x.%s),\n",
			f.rustName, f.alias, required, nullable, f.goName)
	}
	b.WriteString("\t)\n}\n\n")
	return nil
}

func omitemptyMatches(skipIf, goT string) bool {
	switch skipIf {
	case "Option::is_none":
		return strings.HasPrefix(goT, "*")
	case "Vec::is_empty":
		return strings.HasPrefix(goT, "[]")
	case "std::collections::HashMap::is_empty":
		return strings.HasPrefix(goT, "map[")
	case "std::ops::Not::not", "is_false":
		return goT == "bool"
	}
	return false
}

// --- Rust string literal extraction ---

// stringLiteralAfter returns the index-th string literal after the first
// occurrence of item in src.
func stringLiteralAfter(src, item string, index int) (string, error) {
	i := strings.Index(src, item)
	if i < 0 {
		return "", fmt.Errorf("%q not found", item)
	}
	s := src[i+len(item):]
	for n := 0; ; n++ {
		lit, rest, err := nextLiteral(s)
		if err != nil {
			return "", fmt.Errorf("%q: %w", item, err)
		}
		if n == index {
			return lit, nil
		}
		s = rest
	}
}

func nextLiteral(s string) (lit, rest string, err error) {
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], `r#"`):
			end := strings.Index(s[i+3:], `"#`)
			if end < 0 {
				return "", "", fmt.Errorf("unterminated raw string")
			}
			return s[i+3 : i+3+end], s[i+3+end+2:], nil
		case s[i] == '"':
			return cookedString(s[i+1:])
		case strings.HasPrefix(s[i:], "//"):
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				return "", "", fmt.Errorf("no literal found")
			}
			i += nl
		}
	}
	return "", "", fmt.Errorf("no literal found")
}

// cookedString decodes a normal Rust string body that starts after the
// opening quote.
func cookedString(s string) (string, string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return b.String(), s[i+1:], nil
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(s) {
			break
		}
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '0':
			b.WriteByte(0)
		case '\\', '"', '\'':
			b.WriteByte(s[i])
		case '\n':
			for i+1 < len(s) && strings.ContainsRune(" \t\n\r", rune(s[i+1])) {
				i++
			}
		case 'u':
			end := strings.IndexByte(s[i:], '}')
			if end < 0 || s[i+1] != '{' {
				return "", "", fmt.Errorf("bad unicode escape")
			}
			r, err := strconv.ParseUint(s[i+2:i+end], 16, 32)
			if err != nil {
				return "", "", err
			}
			b.WriteRune(rune(r))
			i += end
		default:
			return "", "", fmt.Errorf("unsupported escape \\%c", s[i])
		}
	}
	return "", "", fmt.Errorf("unterminated string")
}
