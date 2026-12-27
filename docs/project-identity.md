# Project identity

`Project.id` is the canonical project UUID. Registration allocates it before any
container is created. Stop, Start, Remove, container recreation and upgrades keep
the same UUID. Erase removes the project and its owned state; registering that
workspace again creates a new project with a new UUID.

`alias` is the editable user-facing handle. `container_id` identifies the current
Docker container. Sessions have their own runtime IDs.

## References and clients

`ProjectRef` selects a project by UUID bytes or alias. CLI arguments and web URLs
use a written UUID or alias. The CLI also accepts an exact workspace path or an
unambiguous display name. Project filters, tasks and streaming calls resolve the
same UUID.

On a managed installation, the UUID also names the project directory, identifies
the project in Docker and Kubernetes ownership labels, and scopes authentication
bindings, MCP settings, skills and conversation search. Renaming a project does
not change those relationships.
