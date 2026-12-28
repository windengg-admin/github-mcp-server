package githubapp

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOwnersFromArguments(t *testing.T) {
	cases := map[string][]string{
		`{"owner":"a","repo":"r"}`:                     {"a"},
		`{"owner":"a","organization":"b"}`:             {"b", "a"},
		`{"query":"org:a is:open"}`:                    {"a"},
		`{"query":"bug repo:a/r"}`:                     {"a"},
		`{"query":"-org:a user:b"}`:                    {"b"},
		`{"query":"language:go","body":"org:ignored"}`: nil,
		`not json`: nil,
	}
	for input, want := range cases {
		assert.Equal(t, want, ownersFromArguments(json.RawMessage(input)), input)
	}
}

func TestOwnerFromRawAndSearchRequests(t *testing.T) {
	cases := map[string]string{
		"https://raw.githubusercontent.com/a/r/HEAD/users/b/x.txt": "a",
		"https://ghe.example.com/raw/a/r/HEAD/orgs/b/x.txt":        "a",
		"https://api.github.com/search/code?q=x+repo%3Aa%2Fr":      "a",
		"https://api.github.com/search/users?q=someone":            "",
		"https://api.github.com/repos/a/r/contents/users/b":        "a",
	}
	for input, want := range cases {
		req, err := http.NewRequest(http.MethodGet, input, nil)
		require.NoError(t, err)
		assert.Equal(t, want, OwnerFromRequest(req), input)
	}
}
