package muse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	cli "github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// OneShot runs a magic prompt through `muse exec --json` and returns the JSON
// object of the reply. Rust: execute_one_shot_muse.
func (museBackend) OneShot(ctx context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	binary := cli.ResolveBinary(rt)
	if !cli.BinaryExists(binary) {
		return "", errNotInstalled
	}
	schemaInstruction := ""
	if req.JSONSchema != "" {
		schemaInstruction = " The object must match this JSON Schema exactly: " + req.JSONSchema
	}
	prompt := req.Prompt + "\n\nReturn only one valid JSON object with no markdown." + schemaInstruction
	provider := cli.ProviderOverride()
	args := []string{"exec", "--json", "--permission-profile", ":read-only"}
	if provider != "" {
		args = append(args, "--provider", provider)
	}
	if m := cli.Model(req.Model); m != "" {
		args = append(args, "--model", m)
	}
	extra, err := proc.ExtraArgsFor(rt, model.BackendMuse, args)
	if err != nil {
		return "", err
	}
	args = append(args, extra...)
	// --output-schema works with the meta provider only; the prompt wrapper
	// covers the rest.
	if req.JSONSchema != "" && provider == "" {
		schemaFile := filepath.Join(os.TempDir(), "jean-muse-schema-"+core.NewUUID()+".json")
		if err := os.WriteFile(schemaFile, []byte(req.JSONSchema), 0o600); err != nil {
			return "", fmt.Errorf("Failed to write Muse output schema: %v", err)
		}
		defer os.Remove(schemaFile)
		args = append(args, "--output-schema", schemaFile)
	}
	args = append(args, prompt)

	cmd := platform.CLICommand(binary, req.WorkingDir, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runWithContext(ctx, cmd); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return "", fmt.Errorf("Failed to run Muse one-shot request: %v", err)
		}
		return "", fmt.Errorf("Muse one-shot request failed: %s", strings.TrimSpace(stderr.String()))
	}
	text, err := execTerminalText(stdout.String())
	if err != nil {
		return "", err
	}
	return backend.ExtractJSONObject(text, "Muse")
}

// runWithContext runs cmd and kills it when ctx ends first.
func runWithContext(ctx context.Context, cmd *exec.Cmd) error {
	// A grandchild holding the output pipes must not block Wait after a kill.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	defer stop()
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) { // exited 0, pipes closed for it
		return nil
	}
	return err
}

// execTerminalText is the final answer of an `exec --json` run: payload.text
// of the run.terminal.completed record. A run.terminal.failed record is an
// error.
func execTerminalText(stdout string) (string, error) {
	var failure error
	for _, line := range strings.Split(stdout, "\n") {
		v, ok := decodeLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		payload, _ := get(v, "payload")
		switch payloadType, _ := getStr(v, "payload_type"); payloadType {
		case "run.terminal.completed":
			text, _ := getStr(payload, "text")
			return text, nil
		case "run.terminal.failed":
			reason, ok := get(payload, "reason")
			if !ok {
				reason, ok = get(payload, "error")
			}
			switch r := reason.(type) {
			case string:
				failure = errors.New(r)
			default:
				if ok {
					failure = errors.New(compact(r))
				} else {
					failure = errors.New("Muse run failed")
				}
			}
		}
	}
	if failure != nil {
		return "", failure
	}
	return "", errors.New("Muse exec produced no terminal record")
}

// listModels is cli/muse's ModelLister: it starts `muse serve` in a scratch
// directory, runs the initialize handshake, and returns the whole model/list
// response. The server stops when it returns or when ctx ends.
func listModels(ctx context.Context, binary string, mode cli.Mode) (json.RawMessage, error) {
	cmd, client, err := spawnServe(binary, serveOptions{cwd: os.TempDir(), mode: mode}, nil)
	if err != nil {
		return nil, err
	}
	// Reaping closes stdout, so a read blocked on a pipe a grandchild still
	// holds returns.
	stop := context.AfterFunc(ctx, func() { platform.KillAndReap(cmd) })
	defer func() {
		if stop() {
			platform.KillAndReap(cmd)
		}
	}()
	if _, err := initialize(client, ignoreLines); err != nil {
		return nil, err
	}
	result, err := client.request("model/list", map[string]any{}, ignoreLines)
	if err != nil {
		return nil, err
	}
	return model.MarshalCompact(result)
}
