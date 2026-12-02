# Web addresses

Project and session lists combine all connections served by the Web gateway.
Opening `/` redirects to the session list. Resource URLs use a singular path,
with an optional `connection` query value. Generated detail links name their
connection by `@alias`. The connection UUID also works and survives an alias
rename. Browsers encode the `@` in the query as `%40`.

| Page                  | Address                                                     |
| --------------------- | ----------------------------------------------------------- |
| Session library       | `/session`                                                  |
| Session               | `/session/oak?connection=%40local`                           |
| Session by UUID       | `/session/00000000-0000-8000-8007-000000000001`                |
| Conversation position | `/session/oak?connection=%40local&seq=120`                   |
| Project catalog       | `/project`                                                  |
| Project dashboard     | `/project/cxz?connection=%40local`                            |
| Account               | `/account/work1?connection=%40local`                          |
| Project task table    | `/project/cxz/task?connection=%40local`                       |
| Project task          | `/project/cxz/task/fix-login?connection=%40local`             |
| Project memories      | `/project/cxz/memory?connection=%40local`                     |
| Memory document       | `/project/cxz/memory/{memory ID}?connection=%40local`         |
| Search                | `/search?connection=%40local`                                |
| Auxiliary AI          | `/setting/auxiliary`                                         |

Generated resource links prefer aliases with UUID fallback. A UUID in the path
is always interpreted as an ID. Without a connection query, the browser looks
up the session or project across available catalogs. If several connections
match, the user chooses which one to open. An explicit unavailable connection
shows an error. Mutations and subscriptions use the resolved connection and
stable resource IDs.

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

Browser settings live at `/setting/general`, `/setting/editor` and
`/setting/connection`. Older `/c/@alias/…`, `/c/<connection UUID>/…` and
plural browser paths redirect to the corresponding current addresses. Dialog
and conversation position queries survive these redirects. Legacy runtime
session handles remain readable. The retired `/c/_/` address identifies no
connection.

A directly served installation defaults to `@local`. Configure
`connection_alias` and `connection_id` on the Web gateway to assign an explicit
identity. Gateway transport still uses `/c/<connection>/` for scoped RPC,
attachment and terminal requests.
