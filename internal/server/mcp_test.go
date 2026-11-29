package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshara/internal/db"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPOAuthEndToEnd(t *testing.T) {
	dsn := os.Getenv("MESHARA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MESHARA_TEST_DATABASE_URL to a disposable database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var id int64
	if err := pool.QueryRow(ctx, "INSERT INTO users(username,password_hash,role) VALUES($1,$2,'admin') RETURNING id",
		"mcp-test-"+rand.Text(), "unused").Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", id)
	session, err := newSession(ctx, pool, id)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: session}
	s := New(ctx, pool, t.TempDir(), "")
	r := chi.NewRouter()
	r.Use(s.Access)
	api := humachi.New(r, huma.DefaultConfig("Meshara", "test"))
	s.Register(r, api)
	const origin, redirect = "http://127.0.0.1:8095", "http://127.0.0.1:14141/callback"
	if err := s.MountMCP(r, api.OpenAPI(), origin); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, contentType, body, token string, loggedIn bool, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if loggedIn {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		return res.Body.Bytes()
	}
	var registered struct {
		Client string `json:"client_id"`
	}
	if err := json.Unmarshal(request("POST", "/oauth/register", "application/json",
		`{"redirect_uris":["`+redirect+`"],"client_name":"MCP integration test"}`, "", false, 201), &registered); err != nil || registered.Client == "" {
		t.Fatalf("registration: %v", err)
	}
	defer pool.Exec(context.Background(), "DELETE FROM mcp_clients WHERE id=$1", registered.Client)
	verifier := strings.Repeat("v", 43)
	query := url.Values{"client_id": {registered.Client}, "redirect_uri": {redirect}, "response_type": {"code"},
		"scope": {"read write"}, "state": {"state-value"}, "resource": {origin + "/mcp"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(mcpTokenHash(verifier))}}
	payload, err := json.Marshal(mcpConsent{Query: query.Encode(), Approve: true, Write: true})
	if err != nil {
		t.Fatal(err)
	}
	var decision struct{ RedirectURL string }
	if err := json.Unmarshal(request("POST", "/api/mcp/consent", "application/json", string(payload), "", true, 200), &decision); err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(decision.RedirectURL)
	if err != nil || target.Query().Get("state") != "state-value" || target.Query().Get("code") == "" {
		t.Fatalf("unexpected consent redirect: %s", decision.RedirectURL)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {registered.Client}, "redirect_uri": {redirect},
		"code_verifier": {verifier}, "code": {target.Query().Get("code")}}
	type credentials struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Scope   string `json:"scope"`
	}
	var first, next credentials
	if err := json.Unmarshal(request("POST", "/oauth/token", "application/x-www-form-urlencoded", form.Encode(), "", false, 200), &first); err != nil || first.Access == "" || !strings.Contains(first.Scope, "write") {
		t.Fatalf("token exchange failed: %v", err)
	}
	request("POST", "/oauth/token", "application/x-www-form-urlencoded", form.Encode(), "", false, 400)
	request("GET", "/api/projects", "", "", first.Access, false, 401)
	request("POST", "/mcp", "application/json", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "", true, 401)
	result := request("POST", "/mcp", "application/json", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_libraries"}}`, first.Access, false, 200)
	if !bytes.Contains(result, []byte("libraries")) || bytes.Contains(result, []byte(`"isError":true`)) {
		t.Fatalf("authorized MCP request failed: %s", result)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {registered.Client}, "refresh_token": {first.Refresh}}
	if err := json.Unmarshal(request("POST", "/oauth/token", "application/x-www-form-urlencoded", refresh.Encode(), "", false, 200), &next); err != nil || next.Access == "" || next.Access == first.Access {
		t.Fatalf("token refresh failed: %v", err)
	}
	request("POST", "/oauth/token", "application/x-www-form-urlencoded", refresh.Encode(), "", false, 400)
	var apps []mcpConnection
	if err := json.Unmarshal(request("GET", "/api/mcp/connections", "", "", "", true, 200), &apps); err != nil || len(apps) != 1 {
		t.Fatalf("could not list connection: %v, %v", apps, err)
	}
	request("DELETE", "/api/mcp/connections/"+strconv.FormatInt(apps[0].ID, 10), "", "", "", true, 204)
	request("POST", "/mcp", "application/json", `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, next.Access, false, 401)
}

func TestMCPRoutesAndScope(t *testing.T) {
	s := New(context.Background(), nil, "", "")
	r := chi.NewRouter()
	r.Use(s.Access)
	api := humachi.New(r, huma.DefaultConfig("Meshara", "test"))
	s.Register(r, api)
	if err := s.MountMCP(r, api.OpenAPI(), "http://127.0.0.1:8095"); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if response.Code != 401 || !strings.Contains(response.Header().Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("missing OAuth discovery challenge: %d %v", response.Code, response.Header())
	}
	handler := s.Access(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		user, _ := req.Context().Value(accountContextKey{}).(account)
		if user.ID != 7 {
			t.Fatalf("account identity missing: %+v", user)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		method, path string
		write        bool
		want         int
	}{
		{"DELETE", "/api/projects/1", true, 403},
		{"DELETE", "/api/libraries/1", true, 403},
		{"DELETE", "/api/projects/1/prints/5", true, 204},
		{"DELETE", "/api/files/1", true, 204},
		{"POST", "/api/auth/setup", true, 403},
		{"DELETE", "/api/mcp/connections/1", true, 403},
		{"POST", "/api/libraries", false, 403},
		{"GET", "/api/users", false, 403},
		{"GET", "/api/projects/1", false, 204},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		ctx := context.WithValue(req.Context(), mcpCallerKey{}, mcpCaller{user: account{ID: 7, Role: "admin"}, write: tc.write})
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req.WithContext(ctx))
		if res.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.path, res.Code, tc.want)
		}
	}
}

func TestMCPToolsOverHTTP(t *testing.T) {
	s := New(context.Background(), nil, "", "")
	r := chi.NewRouter()
	api := humachi.New(r, huma.DefaultConfig("Meshara", "test"))
	s.Register(r, api)
	dummy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, _ := r.Context().Value(mcpCallerKey{}).(mcpCaller)
		if caller.user.ID != 7 {
			t.Errorf("nested request lost the MCP caller: %+v", caller)
		}
		if r.Method != "GET" || r.URL.Path != "/api/projects" || r.URL.Query().Get("q") != "grommet & spacer" {
			t.Errorf("wrong nested request: %s %s", r.Method, r.URL)
		}
		mcpJSON(w, 200, map[string]any{"projects": []int{7}})
	})
	for _, write := range []bool{false, true} {
		srv := newMesharaMCP(dummy, api.OpenAPI(), write)
		handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
			&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
		do := func(message string) map[string]json.RawMessage {
			req := httptest.NewRequest("POST", "http://localhost/mcp", strings.NewReader(message))
			req = req.WithContext(context.WithValue(req.Context(), mcpCallerKey{}, mcpCaller{
				user: account{ID: 7, Role: "admin"}, write: write,
			}))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2025-06-18")
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			var reply map[string]json.RawMessage
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &reply) != nil || reply["error"] != nil {
				t.Fatalf("unexpected MCP response: %d %s", res.Code, res.Body.String())
			}
			return reply
		}
		list := do(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		var tools struct{ Tools []struct{ Name string } }
		if err := json.Unmarshal(list["result"], &tools); err != nil {
			t.Fatal(err)
		}
		names := make(map[string]bool)
		for _, tool := range tools.Tools {
			names[tool.Name] = true
		}
		if !names["search_projects"] || names["delete_project"] || names["delete_library"] ||
			names["replace_file"] != write || names["delete_file"] != write || names["list_users"] != write {
			t.Fatalf("wrong tools for write=%v: %v", write, names)
		}
		result := do(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_projects","arguments":{"q":"grommet & spacer"}}}`)
		if !bytes.Contains(result["result"], []byte(`"projects":[7]`)) {
			t.Fatalf("missing catalog result: %s", result["result"])
		}
	}
}

func TestMCPImportUsesExistingReviewAndCommitRoutes(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/libraries/4/import/review":
			reader, err := r.MultipartReader()
			if err != nil {
				t.Fatal(err)
			}
			part, err := reader.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(part)
			if part.FormName() != "files" || part.FileName() != "example.stl" || string(content) != "mesh" || err != nil {
				t.Fatalf("unexpected multipart data: %s %s %q %v", part.FormName(), part.FileName(), content, err)
			}
		case "/api/libraries/4/import/.meshara-import-123":
			var body struct{ ProjectID int }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ProjectID != 42 {
				t.Fatalf("wrong commit body: %v, %v", body, err)
			}
		default:
			t.Fatalf("unexpected import route: %s", r.URL)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	for _, item := range meshTools {
		args := map[string]string{
			"review_import": `{"id":4,"files":[{"name":"example.stl","data":"bWVzaA=="}]}`,
			"commit_import": `{"id":4,"token":".meshara-import-123","body":{"projectId":42}}`,
		}[item.name]
		if args != "" && item.call(context.Background(), handler, nil, json.RawMessage(args)).IsError {
			t.Fatalf("%s did not dispatch", item.name)
		}
	}
}

func TestMCPRedirectValidation(t *testing.T) {
	registered := []string{"http://127.0.0.1:8080/callback", "https://agent.example/callback"}
	for _, value := range []string{"http://127.0.0.1:3120/callback", "https://agent.example/callback"} {
		if !mcpRedirectAllowed(registered, value) {
			t.Errorf("valid redirect refused: %s", value)
		}
	}
	for _, value := range []string{"http://127.0.0.1:3120/callback?other=1", "http://localhost:3120/callback", "https://agent.example/callback#fragment", "https://agent.example@other.example/callback", "javascript:alert(1)"} {
		if mcpRedirectAllowed(registered, value) {
			t.Errorf("unregistered redirect allowed: %s", value)
		}
	}
}
