// Package agentbrowser ports jean-core/src/agent_browser/: it installs
// vercel-labs/agent-browser into Jean's app data and writes its MCP entry into
// every CLI backend's config.
//
// Each Jean session gets its own agent-browser session (SessionEnv set per
// run), so parallel sessions get separate Chrome instances with temporary
// profiles. Logins are shared through one restore key: cookies and
// localStorage are saved when a session's browser closes and loaded when the
// next one starts.
package agentbrowser
