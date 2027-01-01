# Setting up a roster hub

A cxz hub serves **one roster tenant**. Hydra handles OpenID Connect, the roster
Login App signs people in, and the roster account app lets them approve API keys.
The hub calls roster over gRPC to check each holder's standing and permissions.
Its own store keeps nodes, accounts, skills and update requests.

For one owner, see [the local setup](web.md#several-people-on-one-gateway).
For a cluster, follow these same registration steps with your public origin,
then use the [Kubernetes overlay](kubernetes.md#several-people-on-one-gateway).

## Install the app

This example uses tenant `acme`, an existing tenant administrator named `admin`
and a member named `alice`. On the roster operator's machine, run the following
in a private directory with a fresh output filename. The last command prints the
deployment key once. Transfer the file privately to the hub's operator.

```sh
roster --as admin app install --tenant acme \
  --allow '/roster.TenantService/Get,/roster.HolderService/Get,/roster.HolderService/Reaches,/roster.SyncService/Watch,/payday.TokenService/Introspect' \
  --serves '/cxz.*/*,/payday.*/*' \
  --administer admin cxz
(umask 077 && set -C && roster --as admin control key add --narrowed cxz > roster-key)
```

- `--allow` grants the hub its tenant lookup, holder check, permission lookup,
  change stream and key introspection at roster.
- `--serves` declares the app's methods. Installation also binds roster's
  `app-administrator` role **for this app** so the hub can manage the person's
  keys for cxz. Keep those key operations scoped to the app.
- `--administer` gives the named tenant holder the full app role. This includes
  administration of the cxz hub. Use an account you trust with that installation.

The `rk_` deployment key needs `roster.tenant` in the hub configuration.
Alternatively a tenant can run the app with an `rt_` key on the app holder.
Omit `tenant` for that key. It must also permit `/roster.MeService/Get` and
the app's own `/roster.ApiKeyService/Get`, `List`, `Revoke` and `Erase` operations.
Keep this server credential separate from the keys issued to people for scripts.
See [roster's installation guide](https://github.com/lesomnus/roster/blob/main/docs/apps.md#installing-one-roster-app-install).

## Bind a role

Bind a role belonging to the cxz app across the tenant. The following example
lets Alice use her own nodes, sessions and projects. It includes live inventory,
notifications and update controls. Add methods for other features she needs.

```sh
roster --as admin role add @acme/cxz-member '{
  "app": "@acme/cxz",
  "methods": [
    "/cxz.Hub/Use", "/cxz.Hub/Nodes", "/cxz.Hub/Updates",
    "/cxz.ConnectionService/List", "/cxz.InstallationService/Version",
    "/cxz.AccountService/List", "/cxz.NotificationService/*",
    "/cxz.ProjectService/*", "/cxz.SessionService/*"
  ]
}'
roster --as admin binding add '{"role":"@acme/cxz-member","holder":"@acme/alice"}'
roster --as admin holder reaches @acme/alice '{"app":"@acme/cxz"}'
```

Check the last command's `everywhere` list. cxz uses only those tenant-wide
grants. A grant limited to a site leaves the corresponding hub operation closed.

| Method | What it permits |
| --- | --- |
| `/cxz.Hub/Use` | Admission. Each holder needs this in addition to the methods they call. |
| `/cxz.Hub/Nodes` | Node list and browser management. Both CLI login paths check this list before saving a login. |
| `/cxz.Hub/Updates` | Read update status and use update controls in the browser. The node's host must first opt in. |
| `/cxz.Hub/Administer` | Access the hub installation and configured connections, and administer other people's node records. Node and update operations still require their own methods. |
| `/cxz.ConnectionService/List` | Discover connections visible to the holder. |
| `/cxz.ProjectService/List`, `/cxz.SessionService/Watch`, etc. | Each Connect call or subscription needs its own full RPC method. Omit the connection prefix and `/rpc-stream` when writing the grant. |

Some browser requests use a dedicated HTTP or WebSocket route. The hub
checks the corresponding method after resolving the connection.

| Browser route | Required app method |
| --- | --- |
| `/terminal/…` | `/cxz.ProjectService/Terminal` |
| `/login/session` | `/cxz.ProjectService/SessionLogin` |
| `/login/auxiliary` | `/cxz.ProjectService/AuxiliaryLogin` |
| `/editor/connect` | Both `/cxz.ProjectService/Get` and `/cxz.ProjectService/Editor` |
| `/editor/<id>/…` | `/cxz.ProjectService/EditorTunnel` |
| `/attachments/…` | `/cxz.SessionService/Upload` |

An admitted holder manages their own accounts, skills and app keys through
the browser. Host settings also require access to the installation and its
host policy. API keys and device credentials cannot use these browser routes.

Grant a service wildcard only when every method it covers is intended.
**`/cxz.*/*` includes `/cxz.Hub/Administer`.** An administrator can remove
another person's node and request an update on a consenting one. Only its
owner can open it, rename it or rotate its credential.

## Register the clients

Use the issuer and tenant served by the roster Login App. The login service
must associate the hub's public hostname with this tenant. Replace the example
origin everywhere, including its port. The ID token's `sub` must be the roster
holder ID. The hub uses the issue time to check whether the session is still valid.

1. Register the **browser** client `cxz-web` as confidential with authorization
   code, PKCE and the exact callback
   `https://cxz.example:7350/auth/oidc/callback`. Give it the scopes
   `openid email profile`. Put its secret in `oidc-client-secret` on the hub.
2. For **CLI sign-in**, register a separate public client `cxz-cli` in
   Hydra. Give it `token_endpoint_auth_method` of `none`, the grants
   `authorization_code`, `urn:ietf:params:oauth:grant-type:device_code` and
   `refresh_token`, and the redirect URIs `http://127.0.0.1/callback` and
   `http://[::1]/callback`, which a browser on the person's machine returns to. Use
   `openid offline offline_access profile email` and an API audience such as
   `urn:cxz:api`. Configure signed JWT access tokens for that audience. Include a
   further redirect URI at this tenant's hostname so the Login App can identify the
   tenant even when the device flow sends no redirect. See
   [roster's public client example](https://github.com/lesomnus/roster/blob/main/deploy/clients/cli.json).
3. For **browser approval of app keys**, supply the public base URL of roster's
   account app. Both the hub and the browser must be able to reach it.

## Configure the gateway

Start with this `web.json`, using the IP and certificate of the hub. Paths are
relative to the file. The three credential files are private, each with one
value. Generate a separate [web token](web.md#several-people-on-one-gateway)
even with owner sign-in disabled.

```json
{
  "listen": "192.0.2.10:7350",
  "origin": "https://cxz.example:7350",
  "tls_cert": "certificate.pem",
  "tls_key": "private-key.pem",
  "access_token_file": "web-token",
  "identity": {
    "state_dir": "roster-hub",
    "token_login": false,
    "oidc": {
      "issuer": "https://issuer.example",
      "client_id": "cxz-web",
      "client_secret_file": "oidc-client-secret"
    },
    "roster": {
      "address": "roster.example:443",
      "key_file": "roster-key",
      "tenant": "acme",
      "app": "cxz",
      "account": "https://account.example",
      "cli_client_id": "cxz-cli",
      "audience": "urn:cxz:api"
    }
  }
}
```

- Use a **new, dedicated** `state_dir` for this installation. Preserve it
  across restarts. The hub creates `hub.db` and stages skill uploads there.
  It refuses an incompatible schema. Keep every credential and certificate
  outside that directory.
- `oidc` and `roster` go together. Optional `oidc.scopes` defaults to
  `["openid", "email", "profile"]` and must include `openid`. The app alias
  defaults to `cxz`. Omit both `cli_client_id` and `audience` to disable
  CLI sign-in. `cli_client_id` must differ from `oidc.client_id`. Omitting
  `account` disables approval of new keys through the hub and sign-ins narrowed
  with `cxz auth login --allow`.
- `address` is a gRPC host and port. TLS uses the system roots by default.
  `roster.ca_file` selects a PEM trust bundle for that connection.
  `oidc.ca_file` adds roots to the system trust store for the hub's HTTP
  requests to the issuer and account app. Browsers and CLI clients still need
  to trust the services they contact. The CLI's `--hub-ca-file` verifies only
  the hub. Plain HTTP for issuer or account, and `roster.insecure` for
  plaintext gRPC, are limited to loopback. Omit `roster.ca_file` with
  `insecure`. A container's loopback is its own.
- Keep `token_login` off unless the [local owner](web.md#several-people-on-one-gateway)
  needs administrative access independent of roster.

## Check the installation

Run `cxz web up --config /path/to/web.json` after preparing the files and each
time you change them. Sign in as Alice, [attach a machine](web.md#attaching-your-own-machine-to-a-hub),
and [try the CLI](web.md#using-your-nodes-from-the-command-line). Check that
Alice can open her node and that the administrator can see its record but cannot
open it. The hub never shares a node just because two people are in the same team.

If sign-in succeeds at Hydra but the hub refuses it, check the tenant, holder
status and `/cxz.Hub/Use`. If a list or stream gets 403, check the method in
`everywhere`, the key's methods and its optional node scope. A 503 during the
permission check calls for checking roster connectivity, the service key,
and the server's trust roots. See [revocation and suspension](security.md#several-people-on-one-web-gateway).
