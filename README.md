# keycloak-cli

A portable Go CLI (`kc`) to manage Keycloak realms, users, groups and clients.
No Docker. No Java. A single static binary.


## Install

### Homebrew (macOS / Linux)

```bash
brew tap bcollard/keycloak-cli
brew install --cask keycloak-cli
```

### go install

```bash
go install github.com/bcollard/keycloak-cli@latest
```

### Download binary

Grab the latest release from [GitHub Releases](https://github.com/bcollard/keycloak-cli/releases),
extract the archive and move `kc` to somewhere on your `PATH`.

### Build from source

```bash
git clone https://github.com/bcollard/keycloak-cli
cd keycloak-cli
make install        # builds ./kc and copies to /usr/local/bin
```


## Prerequisites

- `kc` binary (see Install above)
- A running Keycloak instance reachable over HTTPS


## Quick start

```bash
# one-time setup
kc config set server https://keycloak.example.com
kc config set username admin
kc config set password                 # prompts
kc config set secret-header-name my-header
kc config set secret-header-value     # prompts

# authenticate (uses stored config — no flags needed)
kc login

# use
kc realm list
kc user list -r myrealm
kc client list -r myrealm
```


## Client credentials login (service account)

By default `kc` signs in as an admin user with a password. If that admin account has
OTP enabled, a password-only sign-in fails, and scripts cannot answer the OTP prompt.
For those cases, sign in as a confidential client with its secret instead. No username,
password or OTP is used.

### 1. Create the client in Keycloak

`kc` always signs in to the `master` realm, and it manages the other realms through
`master`. Create the client there:

1. In the `master` realm, go to **Clients → Create client**. Choose OpenID Connect and
   set a Client ID, for example `kc-cli`.
2. On the capability page, turn **Client authentication** on. Turn **Standard flow** and
   **Direct access grants** off. Turn **Service accounts roles** on.
3. Open the client's **Client scopes** tab and add **`kc-admin-api`** as a *Default*
   scope. Keycloak 26.8 and later check the token's audience on every admin API call,
   and tokens without this scope get `401 Unauthorized`.
4. Open the **Service account roles** tab and assign the roles `kc` needs. To manage
   every realm, assign the master realm role **`admin`**. That gives full admin access,
   the same as the admin user, so grant only what you need.
5. Open the **Credentials** tab and copy the client secret. Store it in a secret
   manager or an environment variable. Do not commit it to a repository.

### 2. Configure kc

```bash
# stored config (the secret is prompted for, not typed on the command line)
kc config set server https://keycloak.example.com
kc config set client-id kc-cli
kc config set client-secret           # prompts

kc login
```

Or pass everything as environment variables, which suits CI:

```bash
export KC_SERVER="https://keycloak.example.com"
export KC_CLIENT_ID="kc-cli"
export KC_CLIENT_SECRET="<client-secret>"   # from a secret manager, not a file in the repo
kc login
```

`kc login --client-id kc-cli` works too. It takes the secret from `KC_CLIENT_SECRET`,
the stored config, or a hidden prompt, and it never prompts for a username or password.

`kc login` picks the sign-in method in this order:

1. `--client-id` or `KC_CLIENT_ID`: client credentials.
2. `--user` or `KC_ADMIN_USER`: password.
3. The method of your last successful `kc login`.
4. Client credentials if the config has a `client-id` and no `username`, otherwise password.

To switch, pass the flag once: `kc login -u admin` or `kc login --client-id kc-cli`.
A plain `kc login` then keeps using that method.

### How it behaves

- The client ID and secret are saved in `~/.config/kc/config.json` (mode `0600`), and the
  secret is masked by `kc config show`. A saved admin username and password are kept, so
  you can switch back without typing them again.
- A client-credentials sign-in issues no refresh token. When the access token expires,
  `kc` requests a new one with the secret. Nothing else is needed.
- Password sign-in is unchanged. Use `kc login -u admin` to switch back to an admin user.

### Rotating the secret

Regenerate the secret in the **Credentials** tab, then run `kc config set client-secret`
(or set `KC_CLIENT_SECRET` and run `kc login`) with the new value. Old tokens remain valid
until they expire.

### Security notes

- A holder of the secret has every role the client's service account has. With the master
  `admin` role, that is full control of all realms.
- Keep the secret out of shell history: use the prompt or an environment variable from a
  secret manager, not an inline `kc config set client-secret <value>`.
- Rotate the secret if it leaks, and disable the client when it's not in use.


## Commands

### Login & Logout

Authenticate with Keycloak. Stores the access + refresh token in `~/.config/kc/token.json`.
Uses stored config as a fallback — if all values are already set via `kc config`, running
`kc login` requires no flags or prompts.

```
Flags:
  -s, --server string               Keycloak server URL (overrides KC_SERVER / stored config)
  -u, --user string                 Admin username; selects password login (overrides KC_ADMIN_USER / stored config)
      --client-id string            Client ID; selects client-credentials login (overrides KC_CLIENT_ID env var)
      --secret-header-name string   Extra header name (overrides KC_ADMIN_SECRET_HEADER_NAME / stored config)
```

With `--client-id`, the secret comes from `KC_CLIENT_SECRET`, the stored config, or a hidden
prompt. See [Client credentials login](#client-credentials-login-service-account).

The header value is never accepted as a CLI flag — use `KC_ADMIN_SECRET_HEADER_VALUE`,
stored config, or `kc login` will prompt for it.

```bash
kc login
kc login -s https://kc.example.com -u admin
kc login --secret-header-name my-header
# logout
kc logout
```

### CLI Config

```bash
kc config list
kc config show
kc config set server https://keycloak.example.com
kc config set username admin
kc config set password                 # prompts
kc config set secret-header-name my-header
kc config set secret-header-value     # prompts
```

### CLI Version

```bash
kc version
kc --version
```

### Realm management

```bash
kc realm list
kc realm create
kc realm delete     # interactive multi-select + confirmation; master realm excluded
```

Non-interactive (any flag triggers script mode):

```bash
kc realm create --name myrealm
kc realm delete --name myrealm --name otherrealm
```

### User management

All user commands support `-r`/`--realm` (flag → `REALM_NAME` env var → stored config → prompt).

```bash
kc user list        # lists users enriched with their group memberships
kc user create      # interactive: username, email, name, password, group assignment
kc user delete      # interactive multi-select + confirmation
kc user set-password [username]   # interactive picker + password prompt when no flags given
```

> User-identifier flags are interchangeable across `user`/`group` commands: `--username`
> and `--user` are accepted everywhere a username is taken, and `--temporary` /
> `--temporary-password` are equivalent.

```bash
kc user list -r myrealm
kc user create -r myrealm
kc user delete -r myrealm
```

Non-interactive `create` (any flag triggers script mode; `--username` is required):

```bash
kc user create -r myrealm \
  --username alex --email alex@example.com --email-verified \
  --password doe --group developers
```

Non-interactive `delete` (any `--username` or `--user-id` triggers script mode; both repeatable):

```bash
kc user delete -r myrealm --username alex --username sam
kc user delete -r myrealm --user-id 7f8e...
```

Set-password by positional username, `--username`/`--user`, or `--user-id`. The
password is prompted for if `--password` is omitted; with no selector at all an
interactive user picker is shown:

```bash
kc user set-password alex --password doe
kc user set-password --username alex --password doe --temporary
kc user set-password --user-id 7f8e... --password doe --temporary
```

### Group management

```bash
kc group list       # lists groups enriched with their members
kc group create     # interactive: name, optional parent group
kc group delete     # interactive multi-select + confirmation
kc group add-member # multi-select users × groups (Cartesian assignment)
```

```bash
kc group list -r myrealm
kc group add-member -r myrealm
```

Non-interactive (any identifier flag triggers script mode; `--name`/`--group` matches group name or full path):

```bash
# create (optionally as subgroup of an existing group)
kc group create -r myrealm --name developers
kc group create -r myrealm --name backend --parent developers

# delete
kc group delete -r myrealm --name developers --name /tenants/acme
kc group delete -r myrealm --group-id 7f8e...

# add-member (Cartesian: every user × every group)
kc group add-member -r myrealm \
  --user alex --user sam \
  --group developers --group /tenants/acme
kc group add-member -r myrealm --user-id 7f8e... --group-id 1a2b...
```

### Client management

```bash
kc client list
kc client create    # interactive: client ID, name, OAuth2 flows, redirect URIs
kc client delete    # interactive multi-select + confirmation
kc client add-mapper # attach a protocol mapper directly to a client
```

```bash
kc client list -r myrealm
kc client create -r myrealm
kc client delete -r myrealm
```

`kc client create` flow picker supports:
- Authorization Code Flow
- Implicit Flow
- Resource Owner Password Credentials
- Client Credentials Grant
- Device Authorization Grant
- Token Exchange

Non-interactive mode (script-friendly):

```bash
kc client create -r myrealm \
  --client-id client-a --secret secret-a \
  --direct-access-grants --token-exchange

kc client create -r myrealm \
  --client-id web-app --standard-flow \
  --redirect-uri https://app.example.com/cb \
  --attribute foo=bar
```

Non-interactive `delete` (any `--client-id` triggers script mode; repeatable):

```bash
kc client delete -r myrealm --client-id client-a --client-id web-app
```

Non-interactive `add-mapper` (`--client-id` triggers script mode; `--name` and
`--mapper-type` are then required, `--config` is repeatable):

```bash
kc client add-mapper -r myrealm \
  --client-id client-a \
  --name tenant-claim \
  --mapper-type oidc-hardcoded-claim-mapper \
  --config claim.name=tenant \
  --config claim.value=acme \
  --config access.token.claim=true
```

Use `kc client add-mapper` for a mapper that only one client needs. Use
`kc client-scope add-mapper` when several clients share it.

### Client scope management

```bash
kc client-scope create     # name + description; type=default, include.in.token.scope=true
kc client-scope add        # attach a scope to a client (default or optional)
kc client-scope add-mapper # attach a protocol mapper to a scope
```

Interactive:

```bash
kc client-scope create -r myrealm
kc client-scope add -r myrealm
```

Non-interactive (script-friendly):

```bash
# 1. create the scope
kc client-scope create -r myrealm \
  --name add-client-b-as-audience \
  --include-in-token-scope

# 2. add an audience protocol mapper to it
kc client-scope add-mapper -r myrealm \
  --scope add-client-b-as-audience \
  --name aud-client-b \
  --mapper-type oidc-audience-mapper \
  --config included.client.audience=client-b \
  --config access.token.claim=true \
  --config id.token.claim=false

# 3. attach the scope as optional to a client
kc client-scope add -r myrealm \
  --client-id client-a \
  --scope add-client-b-as-audience \
  --type optional
```

> `--client-id` and `--client` are interchangeable on `client` / `client-scope`
> commands, as are `--scope` and `--name` for the scope name.


## Configuration

### Stored config (`~/.config/kc/config.json`)

Use `kc config` to manage persistent configuration. Values here are the lowest-priority
fallback — overridden by env vars or CLI flags.

```bash
kc config list                        # list available keys
kc config show                        # show current values (sensitive keys masked)
kc config set <key> [value]           # set a key; prompts for value if sensitive and omitted
```

| Key | Description |
|---|---|
| `server` | Keycloak server URL |
| `username` | Admin username |
| `password` | Admin password *(sensitive — masked in show)* |
| `secret-header-name` | Extra header name forwarded on every admin request |
| `secret-header-value` | Extra header value *(sensitive — masked in show)* |
| `client-id` | Client ID for [client-credentials login](#client-credentials-login-service-account) |
| `client-secret` | Client secret *(sensitive — masked in show)* |

Config and token files are stored in `~/.config/kc/` (mode `0600`).
The token is refreshed automatically before it expires.

### Environment variables

Env vars override stored config. Useful for CI or scripting.

| Variable | Description |
|---|---|
| `KC_SERVER` | Keycloak server URL |
| `KC_ADMIN_USER` | Admin username |
| `KC_ADMIN_PASSWORD` | Admin password |
| `KC_ADMIN_SECRET_HEADER_NAME` | Extra header name |
| `KC_ADMIN_SECRET_HEADER_VALUE` | Extra header value |
| `KC_CLIENT_ID` | Client ID for client-credentials login |
| `KC_CLIENT_SECRET` | Client secret for client-credentials login |
| `REALM_NAME` | Pre-select realm for any command that asks for one |

Example `.envrc` (direnv):

```bash
export KC_SERVER="https://keycloak.example.com"
export KC_ADMIN_PASSWORD="<admin-password>"
# optional
export KC_ADMIN_SECRET_HEADER_NAME="my-header"
export KC_ADMIN_SECRET_HEADER_VALUE="<header-value>"
export REALM_NAME="my-realm"
```

### Priority

For every value: **CLI flag → env var → stored config → interactive prompt**



## Distribution

Releases are built with [goreleaser](https://goreleaser.com/) and published to GitHub Releases
via the `.github/workflows/release.yml` workflow on every `v*` tag push.

Binaries are provided for:
- macOS (amd64, arm64)
- Linux (amd64, arm64)


## Legacy Docker-based scripts

The original shell scripts (`scripts/`) and Docker targets remain available for reference
but are no longer the primary interface. See `make help` for the full target list.
