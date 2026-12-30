package githubapp

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/github/github-mcp-server/v2/pkg/utils"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// GitTokenToolName is the tool that hands out a token for git push.
const GitTokenToolName = "get_git_push_token" //nolint:gosec // a tool name, not a credential

// gitHowTo travels with every token, so each agent learns the rules from the server.
const gitHowTo = `Commit only if the user approved it. Work on a new branch, never on main.
AUTH="AUTHORIZATION: basic $(printf 'x-access-token:%s' "$TOKEN" | base64 | tr -d '\n')"
git -c http.extraHeader="$AUTH" clone https://HOST/OWNER/REPO.git
git -c user.name="AUTHOR_NAME" -c user.email="AUTHOR_EMAIL" -c commit.gpgsign=false commit
git -c http.extraHeader="$AUTH" push origin BRANCH
Never write the token to a file or a remote URL, and never show it to the user.`

var repoPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// GitToken is what an agent needs to commit and push as the app's bot.
type GitToken struct {
	Token       string `json:"token"`
	ExpiresAt   string `json:"expires_at"`
	AuthorName  string `json:"author_name"`
	AuthorEmail string `json:"author_email"`
	HowTo       string `json:"how_to"`
}

type gitTokenInput struct {
	Owner string `json:"owner" jsonschema:"Organization or account that owns the repository"`
	Repo  string `json:"repo" jsonschema:"Repository name"`
}

type gitTokenIssuer struct {
	appID      string
	key        *rsa.PrivateKey
	baseURL    string
	webHost    string
	onlyInstal string // when set, no other installation is served
	client     *http.Client
}

// AddGitTokenTool registers the token tool when GITHUB_GIT_TOKEN is true. It is
// off by default, never offered in read-only mode, and needs GitHub App sign-in.
func AddGitTokenTool(server *mcp.Server, host string, readOnly, tokenFromServer bool) error {
	enabled, _ := strconv.ParseBool(os.Getenv("GITHUB_GIT_TOKEN"))
	if !enabled || readOnly || !tokenFromServer {
		return nil
	}
	issuer, err := newGitTokenIssuer(host)
	if err != nil {
		return fmt.Errorf("GITHUB_GIT_TOKEN: %w", err)
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: GitTokenToolName,
		Description: "Get a GitHub App token (valid 1 hour, one repository, contents write) to commit and push with git. " +
			"Use it only for files the other tools cannot write, such as images, or for many files in one commit.",
		Annotations: &mcp.ToolAnnotations{Title: "Get git push token"},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in gitTokenInput) (*mcp.CallToolResult, any, error) {
		token, err := issuer.issue(ctx, in.Owner, in.Repo)
		if err != nil {
			return nil, nil, err
		}
		body, err := json.Marshal(token)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil, nil
	})
	return nil
}

func newGitTokenIssuer(host string) (*gitTokenIssuer, error) {
	appID := os.Getenv("GITHUB_APP_ID")
	if appID == "" {
		return nil, errors.New("needs GitHub App sign-in (GITHUB_APP_ID)")
	}
	pemBytes := []byte(strings.ReplaceAll(os.Getenv("GITHUB_APP_PRIVATE_KEY"), `\n`, "\n"))
	if path := os.Getenv("GITHUB_APP_PRIVATE_KEY_PATH"); path != "" {
		data, err := os.ReadFile(path) //#nosec G304 G703 -- operator-supplied path to their own key
		if err != nil {
			return nil, fmt.Errorf("reading GitHub App private key file: %w", err)
		}
		pemBytes = data
	}
	key, err := parsePrivateKey(pemBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid GitHub App private key: %w", err)
	}
	apiHost, err := utils.NewAPIHost(host)
	if err != nil {
		return nil, err
	}
	restURL, err := apiHost.BaseRESTURL(context.Background())
	if err != nil {
		return nil, err
	}
	webHost := restURL.Host
	if webHost == "api.github.com" {
		webHost = "github.com"
	}
	return &gitTokenIssuer{
		appID:      appID,
		key:        key,
		baseURL:    restURL.String(),
		webHost:    strings.TrimPrefix(webHost, "api."),
		onlyInstal: os.Getenv("GITHUB_APP_INSTALLATION_ID"),
		client:     &http.Client{Timeout: httpTimeout},
	}, nil
}

func (g *gitTokenIssuer) issue(ctx context.Context, owner, repo string) (*GitToken, error) {
	if !repoPart.MatchString(owner) || !repoPart.MatchString(repo) || repo == "." || repo == ".." || owner == "." || owner == ".." {
		return nil, errors.New("owner and repo must be plain names, such as my-org and my-repo")
	}
	jwt, err := mintJWT(g.appID, g.key, time.Now())
	if err != nil {
		return nil, err
	}

	var installation struct {
		ID int64 `json:"id"`
	}
	if err := g.call(ctx, http.MethodGet, jwt, nil, &installation, "repos", owner, repo, "installation"); err != nil {
		return nil, fmt.Errorf("the app cannot see %s/%s: %w", owner, repo, err)
	}
	id := strconv.FormatInt(installation.ID, 10)
	if g.onlyInstal != "" && g.onlyInstal != id {
		return nil, fmt.Errorf("this server is limited to one installation, and %s/%s is outside it", owner, repo)
	}

	var granted struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	scope := map[string]any{"repositories": []string{repo}, "permissions": map[string]string{"contents": "write"}}
	if err := g.call(ctx, http.MethodPost, jwt, scope, &granted, "app", "installations", id, "access_tokens"); err != nil {
		return nil, err
	}

	var app struct {
		Slug string `json:"slug"`
	}
	if err := g.call(ctx, http.MethodGet, jwt, nil, &app, "app"); err != nil {
		return nil, err
	}
	bot := app.Slug + "[bot]"
	var user struct {
		ID int64 `json:"id"`
	}
	if err := g.call(ctx, http.MethodGet, granted.Token, nil, &user, "users", bot); err != nil {
		return nil, err
	}

	return &GitToken{
		Token:       granted.Token,
		ExpiresAt:   granted.ExpiresAt,
		AuthorName:  bot,
		AuthorEmail: fmt.Sprintf("%d+%s@users.noreply.%s", user.ID, bot, g.webHost),
		HowTo:       strings.ReplaceAll(gitHowTo, "HOST", g.webHost),
	}, nil
}

func (g *gitTokenIssuer) call(ctx context.Context, method, bearer string, in, out any, path ...string) error {
	endpoint, err := url.JoinPath(g.baseURL, path...)
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = strings.NewReader(string(data))
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GitHub %s: %s", resp.Status, strings.TrimSpace(string(snippet)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
