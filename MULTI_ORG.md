# One GitHub App, many organizations

This copy of `github-mcp-server` lets one MCP server entry work on every
account where a GitHub App is installed. You give it the App ID and private
key. You do not give it an installation ID.

## Setup

| Variable | Value |
|---|---|
| `GITHUB_APP_ID` | App ID or client ID |
| `GITHUB_APP_PRIVATE_KEY_PATH` | Path to the `.pem` file (or `GITHUB_APP_PRIVATE_KEY` with its text) |
| `GITHUB_APP_INSTALLATION_ID` | Leave unset. Setting it limits the server to that one account |

Run it with `github-mcp-server stdio`. It works in stdio mode only.

## How it works

1. **App login.** The server signs a short-lived JWT (JSON Web Token) with the
   private key. With header `h` and claims `c` (issuer = App ID, expiry under
   10 minutes), the token is `b64(h).b64(c).b64(s)` where
   `s = RSA_PKCS1v15(private_key, SHA256(b64(h) + "." + b64(c)))`.
   GitHub checks `s` with the public key it stored for the app.
2. **Find installations.** `GET /app/installations` gives the list of accounts
   and their installation IDs. It is kept in memory, and listed again when an
   unknown account is asked for and the list is more than 10 minutes old.
3. **Pick the account.** For each request to GitHub, in this order:

   | Order | Source | Example |
   |---|---|---|
   | 1 | The request itself | `/repos/ORG/repo`, `org:ORG` in a search, `owner` in a GraphQL query |
   | 2 | The tool call's input | `organization`, `org`, `owner`, or `org:` / `user:` / `repo:` in `query` |

   Creating a fork reverses the order, because the token must belong to the
   destination.
4. **Get a token.** `POST /app/installations/{id}/access_tokens` returns a
   token for that account, valid for 1 hour. It is reused until near expiry.

If no account is found, or the app is not installed there, the request is sent
without a token. Another account's token is never used instead.

## Limits

| Limit | What to do |
|---|---|
| One search covers one account | Search each account separately, with `org:NAME` |
| A search that names no account sees public data only, or is refused | Add `org:NAME` or `user:NAME` |
| Actions on a user rather than a repository (`get_me`, gists, notifications) | Not available to app tokens |
| A GitHub App cannot create a repository under a personal account | Create it in an organization, or by hand |
| Tools that take only a thread ID, with no owner (optional granular tools) | Use `pull_request_review_write`, which takes the owner |

## Releases

`.github/workflows/multi-org-release.yml` tests the code and publishes Linux
ARM64 and x64 binaries on every push to `main`. It takes the repository name
from GitHub, so nothing needs editing after a rename or move.

The version the server reports is `<base>-multi-org.<run>`, for example `2.4.2-multi-org.2`:

| Part | Meaning |
|---|---|
| `<base>` | Newest release tag of the forked repository that is in this code (`git describe`) |
| `<run>` | Number of the workflow run; it goes up with every build |

The release tag stays `multi-org-<run>`.

## Updating from GitHub's releases

Use **Sync fork** on GitHub. If GitHub changes the same lines, resolve the
conflict, then push; a new release is built. The changes are in
`internal/githubapp/` (`multi.go`, `owner.go`, `context.go`, `gittoken.go`), with small edits
in `cmd/github-mcp-server/main.go`, `internal/ghmcp/server.go`,
`pkg/github/server.go` and `pkg/http/transport/bearer.go`.

The installation discovery and routing come from
[upstream pull request 3199](https://github.com/github/github-mcp-server/pull/3199)
by vedant381. The tool-input routing and raw file handling were added here.
