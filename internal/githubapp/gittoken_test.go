package githubapp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newGitTokenAPI fakes the four GitHub calls, under the Enterprise /api/v3 prefix.
func newGitTokenAPI(t *testing.T, asked *string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, status int, body any) {
		w.WriteHeader(status)
		require.NoError(t, json.NewEncoder(w).Encode(body))
	}
	mux.HandleFunc("/api/v3/repos/my-org/my-repo/installation", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"id": 7})
	})
	mux.HandleFunc("/api/v3/app/installations/7/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		*asked = string(data)
		reply(w, http.StatusCreated, map[string]any{"token": "short-lived", "expires_at": "2999-01-01T00:00:00Z"})
	})
	mux.HandleFunc("/api/v3/app", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"slug": "my-app"})
	})
	mux.HandleFunc("/api/v3/users/", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"id": 42})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func connect(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	_, err := server.Connect(context.Background(), serverSide, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), clientSide, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestGitTokenTool(t *testing.T) {
	var asked string
	api := newGitTokenAPI(t, &asked)
	t.Setenv("GITHUB_GIT_TOKEN", "true")
	t.Setenv("GITHUB_APP_ID", "123")
	t.Setenv("GITHUB_APP_PRIVATE_KEY", string(pkcs1PEM(t, newTestKey(t))))
	t.Setenv("GITHUB_APP_PRIVATE_KEY_PATH", "")
	t.Setenv("GITHUB_APP_INSTALLATION_ID", "")

	call := func(owner, repo string) *mcp.CallToolResult {
		server := mcp.NewServer(&mcp.Implementation{Name: "s"}, nil)
		require.NoError(t, AddGitTokenTool(server, api.URL, false, true))
		result, err := connect(t, server).CallTool(context.Background(), &mcp.CallToolParams{
			Name: GitTokenToolName, Arguments: map[string]any{"owner": owner, "repo": repo},
		})
		require.NoError(t, err)
		return result
	}

	result := call("my-org", "my-repo")
	require.False(t, result.IsError)
	var got GitToken
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &got))
	assert.Equal(t, "short-lived", got.Token)
	assert.Equal(t, "my-app[bot]", got.AuthorName)
	assert.Contains(t, got.AuthorEmail, "42+my-app[bot]@users.noreply.")
	assert.JSONEq(t, `{"repositories":["my-repo"],"permissions":{"contents":"write"}}`, asked)

	assert.True(t, call("my-org", "..").IsError, "a path is not a repository name")
	assert.True(t, call("my-org", "unknown").IsError, "a repository the app cannot see")

	t.Setenv("GITHUB_APP_INSTALLATION_ID", "8")
	assert.True(t, call("my-org", "my-repo").IsError, "outside the one allowed installation")
}

func TestGitTokenToolIsOffUnlessAsked(t *testing.T) {
	for name, c := range map[string]struct {
		env                       string
		readOnly, tokenFromServer bool
	}{
		"not asked for":  {env: "", tokenFromServer: true},
		"read only":      {env: "true", readOnly: true, tokenFromServer: true},
		"no app sign-in": {env: "true"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_GIT_TOKEN", c.env)
			server := mcp.NewServer(&mcp.Implementation{Name: "s"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
			require.NoError(t, AddGitTokenTool(server, "https://github.com", c.readOnly, c.tokenFromServer))
			tools, err := connect(t, server).ListTools(context.Background(), nil)
			require.NoError(t, err)
			assert.Empty(t, tools.Tools)
		})
	}
}
