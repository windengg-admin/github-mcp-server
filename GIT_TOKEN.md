# `get_git_push_token`: commit images and many files as the app's bot

The other GitHub tools send file contents as text. This tool lets an agent with a
terminal use `git push` instead, so it can commit images and put all changes in one commit.

## Turn it on

| Variable | Value |
|---|---|
| `GITHUB_GIT_TOKEN` | `true` (off by default) |
| `GITHUB_APP_ID` | App ID or client ID |
| `GITHUB_APP_PRIVATE_KEY_PATH` | Path to the `.pem` file (or `GITHUB_APP_PRIVATE_KEY` with its text) |

It works in stdio mode with GitHub App sign-in, and never in read-only mode. Set the
values as environment variables; command-line flags are not read by this tool.

Input: `owner`, `repo`. Output: `token`, `expires_at`, `author_name`, `author_email`,
`how_to` (the git commands, sent with every token).

## How it works

| Step | GitHub call | Signed with |
|---|---|---|
| 1. Which installation owns the repository? | `GET /repos/{owner}/{repo}/installation` | app JWT |
| 2. Token for that one repository, contents write | `POST /app/installations/{id}/access_tokens` | app JWT |
| 3. The app's name | `GET /app` | app JWT |
| 4. The bot's user ID | `GET /users/{name}[bot]` | the new token |

The JWT (JSON Web Token) is described in [MULTI_ORG.md](MULTI_ORG.md): the server signs
`b64(header) + "." + b64(claims)` with the app's RSA key, and GitHub checks the signature
with the public key. The key never leaves the server.

GitHub shows **[bot]** on a commit because of its author email, `ID+name[bot]@users.noreply.github.com`.

## Limits

| Limit | Meaning |
|---|---|
| Token lasts 1 hour | Removing an agent's access does not cancel a token it already holds |
| The agent sees the token | It can appear in that agent's chat or logs until it expires. Keep command logging off |
| Bot name is not enforced | An agent can commit under another name; check for **[bot]** before merging |
| Commits are not "Verified" | They are pushed unsigned |
| `GITHUB_APP_INSTALLATION_ID` set | Tokens are given only for that installation's repositories |
