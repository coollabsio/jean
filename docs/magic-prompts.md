# Magic prompts and custom commands

Jean has three layers of magic prompt settings. A value in a higher layer wins.
If a layer does not set a value, Jean uses the next layer.

1. **Project settings** (Project Settings → Magic Prompts). Saved on this machine only.
2. **`jean.json`** in the repository. Shared with everyone who uses the repository.
3. **Global settings** (Settings → Magic Prompts), then the built-in defaults.

| Setting | Project settings | `jean.json` | Global |
|---|---|---|---|
| Prompt text (all built-in prompts) | Yes | Yes | Yes |
| Backend, model, provider, effort, mode | Yes | No | Yes |
| Investigate issue options | Yes | No | Yes |
| Code review runners | Yes | No | Yes |
| Custom commands | Yes | Yes (text only) | Yes |

`jean.json` comes from the repository, so Jean does not let it choose a backend,
a model, or an execution mode. Commands from `jean.json` always run in plan mode
with your default backend and model. To change this for one project, open the
command in Project Settings → Magic Prompts and click **Customize locally**.

## Investigate issue options

The **Investigate Issue** prompt has two options. Both are off by default.

- **Open a pull request when the fix is done**: Jean adds steps to the prompt that tell the agent to commit, push, and open a pull request. In plan mode, the agent does these steps after you approve the plan.
- **Request a CodeRabbit review on the pull request**: Jean adds a step that posts `@coderabbitai review` on the pull request after it is open. The agent uses the Jean MCP tool `request_coderabbit_review`, or `gh pr comment` when Jean MCP is off. This option needs the first option, and the CodeRabbit app on the repository. Jean adds the `CodeRabbit review` label to the worktree when the investigation starts (not to a base session).

Jean adds the steps after your prompt text, so they also work with a custom prompt. Mr. Robot does not use these options, because it opens its own pull requests.

## Custom commands

A custom command is a prompt that you start from the Magic menu (section
"Custom"). Each command has:

- **Name**: the label in the Magic menu.
- **Prompt**: the text that Jean sends. These variables are replaced:
  `{branch}`, `{base_branch}` (for example `origin/main`), `{project}`,
  `{worktree_path}`, `{pr_number}`, `{pr_url}`. Jean keeps unknown variables
  as written.
- **Runs in**: a new session, or the current session. If no session is open
  for the worktree, Jean starts a new session.
- **Mode**: plan, build, or yolo (full access). The default is plan.
- **Backend, model, effort**: optional. If they are not set, Jean uses the
  project or global default.

If two layers have a command with the same `id`, Jean uses the command from the
higher layer.

## `jean.json` example

```json
{
  "scripts": { "setup": "bun install", "teardown": null, "run": "bun run dev" },
  "magic": {
    "prompts": {
      "pr_content": "Write the PR description with the sections Summary, Rollout, and Testing.",
      "code_review": "Review the changes against {base_branch}. Focus on migration risk and security."
    },
    "commands": [
      {
        "id": "changelog",
        "name": "Update changelog",
        "prompt": "Add an entry for the changes on {branch} to CHANGELOG.md.",
        "target": "new_session"
      }
    ]
  }
}
```

The keys in `magic.prompts` are the same keys as the global `magic_prompts`
setting, for example `pr_content`, `commit_message`, `code_review`,
`review_comments`, `release_notes`, `investigate_issue`, `session_naming`, and
`global_system_prompt`. Jean ignores unknown keys and empty values.
