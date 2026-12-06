package chat

import "runtime"

// unixHosts: Grok, Kimi, Muse and Pi run in detached hosts on Unix that
// write their stream JSONL and a result marker.
const unixHosts = runtime.GOOS != "windows"
