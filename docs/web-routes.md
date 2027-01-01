# Web addresses

Project and session lists combine all connections served by the Web gateway.
Opening `/` redirects to the session list. Resource URLs use a singular path
and prefer a resource's alias, with its UUID as a fallback.

| Page                  | Address                                                |
| --------------------- | ------------------------------------------------------ |
| Start                 | `/` (opens the session library)                        |
| Session library       | `/session`                                             |
| Session               | `/session/oak`                                         |
| Session by UUID       | `/session/00000000-0000-8000-8007-000000000001`           |
| Conversation position | `/session/oak?seq=120`                                 |
| Session on West when aliases overlap | `/session/oak?conn=%40west`            |
| Project catalog       | `/project`                                             |
| Project dashboard     | `/project/cxz`                                         |
| Accounts              | `/account`                                             |
| Account               | `/account/work1`                                       |
| Project task table    | `/project/cxz/task`                                    |
| Project task          | `/project/cxz/task/fix-login`                          |
| Tasks, no project named | `/task`                                                |
| Task, no project named | `/task/fix-login`                                      |
| Project memories      | `/project/cxz/memory`                                 |
| Memory document       | `/project/cxz/memory/{memory ID}`                     |
| Search                | `/search`                                              |
| Errors                | `/errors`                                              |
| Logs                  | `/log`                                                 |
| Settings              | `/setting` (opens General)                             |
| General settings      | `/setting/general`                                     |
| Editor settings       | `/setting/editor`                                      |
| Connections           | `/setting/connection`                                  |
| Auxiliary AI          | `/setting/auxiliary`                                   |
| Skills                | `/setting/skill`                                       |
| MCP servers           | `/setting/mcp`                                         |
| Session records       | `/setting/record`                                      |
| Installation          | `/setting/installation`                                |

Generated links add `conn` when the same reference appears in more than one
connection. The value accepts a connection's `@alias` or UUID. Browsers encode
the `@` as `%40`. A UUID in the path is always interpreted as an ID. On opening
an unscoped address directly, the browser uses the first matching connection
in the gateway's catalog order. An address naming a connection the gateway does
not list shows an error; one naming a listed connection that cannot be used
right now shows [why](web.md#connections-behind-a-hub). Within the tab, history also retains the connection for collection pages
and freshly created resources whose inventory has yet to update. Mutations
use the resolved connection and stable resource IDs.

The tab keeps a separate inventory per authenticated connection. Project and
session Watch streams update those inventories. The tab refreshes them once a
minute while visible and retains existing rows during refresh. Project pickers
in Projects, Tasks and Memory use the combined inventory to select the correct
connection. Tasks and Memory queries remain scoped to the chosen project.
The last selected project and session filter are kept per connection.

The memory document segment uses its UUID. Its collection shows the list with
no document selected. Back/Forward and reload restore the selected document.
Unsaved edits require confirmation before leaving. Task collection addresses
omit the task reference. The task session and run filters use the `assignee`
and `run` query parameters. An unscoped task detail can ask for a project.

`/log` shows local diagnostics and `/errors` the error list. Use a session alias
or UUID for links and pass `seq` as a decimal integer. An unknown browser path
shows a page with a link back to the workspace.

A directly served installation defaults to `@local`. Configure
`connection_alias` and `connection_id` on the Web gateway to assign an explicit
identity. Gateway transport uses `/c/<connection>/` for scoped RPC,
attachment and terminal requests.
