package ghmcp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/github/github-mcp-server/v2/internal/githubapp"
	"github.com/github/github-mcp-server/v2/pkg/github"
	"github.com/github/github-mcp-server/v2/pkg/inventory"
	"github.com/github/github-mcp-server/v2/pkg/translations"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every GitHub request made by a tool call must carry the token of the account
// the call names, including GraphQL mutations and searches.
func TestMultiInstallationToolCalls(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v3")
		switch {
		case path == "/app/installations":
			fmt.Fprint(w, `[{"id":1,"account":{"login":"OrgA"}},{"id":2,"account":{"login":"orgb"}},{"id":3,"account":{"login":"orgc"}}]`)
		case strings.HasPrefix(path, "/app/installations/"):
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"T%s","expires_at":"2099-01-01T00:00:00Z"}`, strings.Split(path, "/")[3]) //nolint:gosec // fake server in a test
		default:
			body, _ := io.ReadAll(r.Body)
			kind := r.Method + " " + path
			if strings.HasSuffix(path, "graphql") {
				kind = "query"
				if strings.Contains(string(body), "mutation") {
					kind = "mutation"
				}
			}
			mu.Lock()
			seen = append(seen, kind+" "+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			mu.Unlock()
			if strings.HasSuffix(path, "graphql") {
				switch {
				case strings.Contains(string(body), "resolveReviewThread"):
					fmt.Fprint(w, `{"data":{"resolveReviewThread":{"thread":{"id":"PRRT_x","isResolved":true}}}}`)
				case strings.Contains(string(body), "addDiscussionComment"):
					fmt.Fprint(w, `{"data":{"addDiscussionComment":{"comment":{"id":"C_1","url":"u"}}}}`)
				default:
					fmt.Fprint(w, `{"data":{"repository":{"discussion":{"id":"D_1"}}}}`)
				}
				return
			}
			if strings.HasPrefix(path, "/search/") {
				fmt.Fprint(w, `{"total_count":0,"items":[]}`)
				return
			}
			fmt.Fprint(w, `{"full_name":"x/y","name":"y","html_url":"u","id":1}`)
		}
	}))
	defer server.Close()

	provider, err := githubapp.NewMultiProvider(githubapp.MultiConfig{AppID: "1", PrivateKeyPEM: keyPEM, BaseRESTURL: server.URL + "/api/v3/"}, nil)
	require.NoError(t, err)
	translator, _ := translations.TranslationHelper()
	srv, err := NewStdioMCPServer(context.Background(), github.MCPServerConfig{
		Version:               "test",
		Logger:                slog.New(slog.DiscardHandler),
		Host:                  server.URL,
		EnabledToolsets:       []string{"all"},
		Translator:            translator,
		RequestTokenProvider:  provider.TokenForRequest,
		ToolHandlerMiddleware: []inventory.ToolHandlerMiddleware{githubapp.OwnerMiddleware()},
	})
	require.NoError(t, err)

	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	_, err = srv.Connect(ctx, serverSide, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	require.NoError(t, err)
	defer func() { _ = session.Close() }()

	call := func(tool string, args map[string]any) []string {
		mu.Lock()
		seen = nil
		mu.Unlock()
		result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		require.NoError(t, callErr, tool)
		mu.Lock()
		defer mu.Unlock()
		if len(seen) == 0 {
			t.Fatalf("%s made no request: %v", tool, result.Content[0])
		}
		for _, line := range seen {
			t.Log(tool, "->", line)
		}
		return seen
	}
	expect := func(token string, lines []string) {
		for _, line := range lines {
			assert.True(t, strings.HasSuffix(line, " "+token), "%q should use %s", line, token)
		}
	}

	expect("T1", call("pull_request_review_write", map[string]any{"method": "resolve_thread", "owner": "orga", "repo": "r", "pullNumber": 1, "threadId": "PRRT_x"}))
	expect("T1", call("search_repositories", map[string]any{"query": "org:orga solver"}))
	expect("T2", call("search_code", map[string]any{"query": "repo:orgb/r foo"}))
	expect("T3", call("search_issues", map[string]any{"query": "bug", "owner": "orgc", "repo": "r"}))
	expect("T3", call("discussion_comment_write", map[string]any{"method": "add", "owner": "orgc", "repo": "r", "discussionNumber": 1, "body": "hi"}))
	expect("T2", call("fork_repository", map[string]any{"owner": "orga", "repo": "r", "organization": "orgb"}))
	expect("T1", call("create_repository", map[string]any{"name": "n", "organization": "orga", "autoInit": false}))
}
