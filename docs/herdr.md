# What herdr gives a plugin

Roadmap item one was to prove what herdr passes to a `workspace` action and whether
a popup can return a value. This is what a throwaway probe plugin recorded on herdr
0.9.1, on 12 December 2026.

## Actions

An action with `contexts = ["workspace"]`, invoked from a Space, gets:

| Variable | Example |
| --- | --- |
| `HERDR_WORKSPACE_ID` | `w18` |
| `HERDR_TAB_ID` | `w18:t1` |
| `HERDR_PANE_ID` | `w18:p1` |
| `HERDR_PLUGIN_ACTION_ID` | `start` |
| `HERDR_PLUGIN_ID` | `swmcc.pundit` |
| `HERDR_PLUGIN_ROOT` | where the plugin is installed |
| `HERDR_PLUGIN_CONFIG_DIR` | `~/.config/herdr/plugins/config/swmcc.pundit` |
| `HERDR_PLUGIN_STATE_DIR` | `~/.local/state/herdr/plugins/swmcc.pundit` |
| `HERDR_SOCKET_PATH`, `HERDR_BIN_PATH` | the socket and the `herdr` binary |
| `HERDR_PLUGIN_CONTEXT_JSON` | see below |

```json
{
  "workspace_id": "w18",
  "workspace_label": "pundit",
  "workspace_cwd": "/Users/swm/Code/herdr-pundit",
  "tab_id": "w18:t1",
  "tab_label": "1",
  "focused_pane_id": "w18:p1",
  "focused_pane_cwd": "/Users/swm/Code/herdr-pundit",
  "focused_pane_agent": "claude",
  "focused_pane_status": "working",
  "invocation_source": "cli",
  "correlation_id": "cli:plugin"
}
```

A `global` action gets exactly the same, for whichever Space is focused.

The working directory is the **plugin root**, not the Space's. Use `workspace_cwd`
for the repo.

## Popups

A popup opened by an action with `herdr plugin pane open` gets the same
`HERDR_PLUGIN_CONTEXT_JSON`, with `invocation_source` set to `api`, and
`HERDR_PLUGIN_ENTRYPOINT_ID`. It does **not** get `HERDR_WORKSPACE_ID`,
`HERDR_TAB_ID` or `HERDR_PANE_ID`. Always read the Space from the JSON.

A popup is just a process in a pane. There's no way for it to hand a value back to
the action that opened it: the action has already returned by the time the popup
draws.

## Outside herdr

`pundit start` and the rest run in a terminal with none of these variables. The
Space is then the top of the git repository you're in. If the plugin's state
directory above exists, its state and config directories are used, so herdr and the
terminal share threads. That relies on herdr's default paths, because nothing tells a
terminal where else they might be.

## What that means for the design

- **Popups do the work.** Each action opens a popup, and the popup reads the
  context, asks its questions, drafts, saves and posts. Nothing is passed back.
- **Threads are keyed by `workspace_cwd`.** Workspace IDs like `w18` don't survive a
  server restart, and the pundit is about a repo anyway. The label is kept for display.
- **One code path for the Space.** `internal/herdr` reads `HERDR_PLUGIN_CONTEXT_JSON`
  and nothing else, so actions and popups behave the same.
