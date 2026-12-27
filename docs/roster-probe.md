# Check roster login and app keys in Chromium

[`scripts/probes/roster-login.mjs`](../scripts/probes/roster-login.mjs) signs in
as a test holder, checks both ways of signing out, approves a key at roster
and uses it from a separate client without browser cookies. It revokes the
key and checks that the hub refuses it. Use a disposable stack and a fresh
hub state directory. This probe accepts the local hub's self-signed certificate.

## Local setup

Use [roster's Compose stack](https://github.com/lesomnus/roster/blob/8bd3ba233afa613be2b9d46e02536a1b2bc6275e/compose.yaml)
with a unique project name, private volumes and all host ports bound to
`127.0.0.1`. Set `SEED_PASSWORD` to a fresh password kept in a private file,
and set a separate `ROSTER_ROOT_PASSWORD`. Start the `login` and `account`
services and their dependencies. The account app must have terminal sign-in
enabled. Keep Hydra's admin port private.

| Component | Address for the probe |
|---|---|
| cxz hub | `https://127.0.0.1:17351` |
| Hydra issuer | `http://127.0.0.1:4444` |
| Login App | `http://127.0.0.1:8091` |
| Account app | `http://localhost:8090` |

Set Hydra's `URLS_SELF_ISSUER` to the issuer above. Set the login, consent,
logout and post-logout URLs to the Login App's `/login`, `/consent`, `/logout`
and `/signed-out`. Keep `localhost` as the account app's public name.

Use [the hub setup](roster.md) with tenant `contoso`, the seeded holder
`erin` as administrator, and app and confidential client both named `cxz`.
Register `https://127.0.0.1:17351/auth/oidc/callback` and the hub origin for
post-logout redirects. The Login App looks up **the HTTPS callback host**
at roster. Register it even with a loopback IP. Inside the disposable roster
container, run the following once and keep the holder ID from the second command.

```sh
roster --as admin host add '{"tenant":{"alias":"contoso"},"name":"127.0.0.1"}'
roster --as admin holder get -o json @contoso/erin
```

Use the stack's local gRPC address for `identity.roster.address`. The
`insecure` setting is for the loopback listener in this fixture. Serve the
built cxz UI on the origin in the table, with the new state directory.

## Run

Install the frontend dependencies and Playwright Chromium. From this checkout,
use the password file and the holder ID from this stack.

```sh
CXZ_PROBE_USER=erin \
CXZ_PROBE_PASSWORD_FILE="$password_file" \
CXZ_PROBE_HOLDER="$holder_id" \
node scripts/probes/roster-login.mjs
```

The same holder signs in three times. Ending the local session leaves single
sign-on available. Ending Hydra's session makes the browser ask for the password
again. The key grants only `/cxz.Hub/Nodes`. Listing nodes succeeds, updates
and host access return 403, and listing nodes after revocation returns 401.
If the run is interrupted, check for a key named `probe-…` on the test account.
Discard the test state, credentials and the dedicated Compose project with its
volumes after testing.
