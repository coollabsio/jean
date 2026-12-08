package platform

// Pinned so module ports can use them without editing go.mod in parallel:
// PTY (terminal), image resize/webp (pasted images), TOML (Codex/Kimi config),
// YAML (skills, configs). Remove a pin once real code imports the module.
import (
	_ "github.com/creack/pty"
	_ "github.com/pelletier/go-toml/v2"
	_ "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	_ "gopkg.in/yaml.v3"
)
