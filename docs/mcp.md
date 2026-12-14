# The MCP server

An assistant (Claude on claude.ai and in its phone apps, or Claude Code)
reads and changes the signed-in person's tasks, projects, labels and
saved filters through Gray's MCP server, at `https://app.graytasks.com/mcp`
(staging's at `https://staging.graytasks.com/mcp`). "What's on my plate
today?", "move the dentist to Thursday" and "show me what I finished last
week" become questions to the assistant. It is a third front door beside
the web app and the CLI: every tool calls the same operations the API
does, row-level security decides what it may see and change, and it has
no rule of its own. The owner's steps to register and connect it are in
`docs/deploy-runbook.md`, "MCP: register, connect, check".

## Connecting

- **claude.ai** (and the phone apps, which use the connectors added
  there): Settings, then Connectors, then add a custom connector with the
  URL `https://app.graytasks.com/mcp`; connect, sign in at identity, and
  allow on its consent screen.
- **Claude Code**: `claude mcp add --transport http gray
  https://app.graytasks.com/mcp`, then `/mcp` in a session to sign in.

An account first made through the MCP server, by its first tool call, is
in UTC, since an assistant sends no time zone: sign in to the web app
first, which sets the browser's, or change the zone there. `get_overview`
says which zone every date is read in.

## What it offers

Twenty-four tools: `get_overview` (today's date and zone and the home
screen's sections), `list_tasks` (a `where` clause, a saved filter or a
title search, a page at a time), `get_task` (with its comments, and its
history on request), `list_projects`, `list_labels`, `list_filters`;
`add_task`, `update_task`, `complete_task`, `skip_task`, `reopen_task`,
`move_task`, `set_task_labels`, `add_comment`; `create_project`,
`rename_project`, `create_label`, `rename_label`, `save_filter`,
`update_filter`; and `delete_task`, `delete_project`, `delete_label`,
`delete_filter`.

- Tasks are named by their short id or full id; projects, labels and
  saved filters by name, ignoring case, or by id, as the CLI names them.
  A rename or a delete takes an id only, and a delete one object at a
  time.
- The four deletes are marked `destructiveHint: true`, so an assistant
  that honours the hint asks before it deletes; no other tool is. An edit
  overwrites what was there, and Gray keeps no copy: each edit tool's
  description says what it overwrites or takes off (`move_task` takes
  every label off; `set_task_labels` replaces the list).
- The web app's images appear as lines like
  `![screen.png](/api/internal/images/<id>)` in descriptions and comments.
  The tools return the text only. When replacing a description, keep each
  image line intact. Omitting a line removes the image.
- `complete_task` and `skip_task` name the occurrence they act on, so a
  call sent twice completes one occurrence, never two.
- Not offered: editing or deleting comments, changing settings, the
  typed-entry line, undeleting.

## Sign-in and scopes

`/mcp` is its own OAuth resource, registered with identity: a token for
it works nowhere else in Gray, and the CLI's and the browser's tokens do
not work on it. Its scopes are `gray:read`, for the six read tools, and
`gray:write`, for the rest; neither implies the other. A connection
allowed to read only is refused every change, and a client of the newest
protocol is asked to step up. Only Gray's owners and the accounts an
owner has let in may use it, as everywhere (README, "Who may use Gray");
anyone else's assistant may connect and list the tools, which touches no
database, but every tool it calls fails, saying the account has not been
invited, and no Gray account is made for it. Revoking an assistant's
access on identity's "connected apps" page takes effect when its access
token expires, within the hour; an owner revoking a person's access on
the Access page locks them out at their next tool call, or within 30
seconds if another server answers it.

## Limits

A tool call is a request: it takes one of the person's request slots,
the same four the web app and the CLI share, and a `list_tasks` with a
clause the same filter turn. One message per HTTP request, so one tool
call; the 1 MiB body cap; a write budget of 60 changes at once and then
one a second per person, so a runaway loop is stopped within a minute;
25 tasks a page by default, 100 at most. `tools/list`, `initialize` and
`ping` touch no database, so an idle assistant cannot keep it awake.

## Turning it on and off

The server serves MCP only when `MCP_RESOURCE_URL` is set and is
`APP_BASE_URL` followed by `/mcp`; otherwise `/mcp` answers 503, its
metadata 404, and the start-up line `api: MCP is off; /mcp answers 503`
says why: unset, malformed (naming what is wrong, never quoting the
value), or on another origin. The rest of the server runs either way. A
bifrost preview inherits staging's value, which is not its own origin,
so a preview serves no MCP.

## Known limits

- A create whose answer was lost on the network may be made twice by a
  retry: the descriptions tell the assistant to check first.
- The destructive hint is a hint: a client set to allow deletes without
  asking deletes on the model's word.
- No browser-based MCP client on another origin can use `/mcp`: there is
  no CORS.
- Staging is on the tailnet, so only Claude Code on a tailnet machine can
  reach it; claude.ai cannot.
- A result as large as a 20,000-character description and ten long
  comments may exceed what a client passes to its model; `get_task`'s
  `comments` can ask for fewer.
