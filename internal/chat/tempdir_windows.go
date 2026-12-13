package chat

// agentTempRoot is not used on Windows: the temporary-files rule names a
// Unix path.
const agentTempRoot = ""

func ensureAgentTempRoot(string) error { return nil }
