package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpUploadLimit = 48 << 20
const mcpRequestLimit = 65 << 20
const mcpDownloadLimit = 1 << 20
const mcpJSONLimit = 8 << 20

type mcpCallerKey struct{}
type mcpCaller struct {
	user  account
	write bool
}

func (s *Service) MountMCP(router chi.Router, api *huma.OpenAPI, publicURL string) error {
	if publicURL == "" {
		return nil
	}
	origin, err := validateMCPOrigin(publicURL)
	if err != nil {
		return err
	}
	oauth := mcpOAuth{service: s, origin: origin}
	oauth.mount(router)
	reader := newMesharaMCP(router, api, false)
	writer := newMesharaMCP(router, api, true)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		caller, _ := r.Context().Value(mcpCallerKey{}).(mcpCaller)
		if caller.write {
			return writer
		}
		return reader
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: mcpRequestLimit})
	router.Handle("/mcp", oauth.requireToken(handler))
	return nil
}

func (o mcpOAuth) requireToken(next http.Handler) http.Handler {
	slots := make(chan struct{}, 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if origin := r.Header.Get("Origin"); origin != "" && origin != o.origin {
			http.Error(w, "Origin not allowed", http.StatusForbidden)
			return
		}
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		var caller mcpCaller
		err := pgx.ErrNoRows
		if strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, "ma_") && len(token) <= 128 {
			err = o.service.pool.QueryRow(r.Context(), `SELECT u.id,u.username,u.role,c.writable AND u.role='admin'
				FROM mcp_connections c JOIN users u ON u.id=c.user_id
				WHERE c.access_hash=$1 AND c.access_expires>now() AND NOT u.disabled`, mcpTokenHash(token)).
				Scan(&caller.user.ID, &caller.user.Username, &caller.user.Role, &caller.write)
		}
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, "Could not check MCP authorization", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+o.origin+`/.well-known/oauth-protected-resource/mcp"`)
			mcpOAuthError(w, 401, "invalid_token", "Authorize an MCP connection to Meshara.")
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-r.Context().Done():
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mcpCallerKey{}, caller)))
	})
}

type meshTool struct {
	name, method, path, description string
	extra                           map[string]any
	mode                            string
	admin                           bool
}

var mcpFileQuery = map[string]any{"revision": stringField("Optional saved revision token.")}

func stringField(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

var meshTools = []meshTool{
	{name: "list_libraries", method: "GET", path: "/api/libraries", description: "List Meshara libraries."},
	{name: "browse_library_directories", method: "GET", path: "/api/library-directories", description: "Browse folders under the configured library root.", admin: true},
	{name: "create_library", method: "POST", path: "/api/libraries", description: "Register a folder as a library."},
	{name: "set_library_access", method: "PATCH", path: "/api/libraries/{id}", description: "Change a library’s read-only setting."},
	{name: "scan_library", method: "POST", path: "/api/libraries/{id}/scan", description: "Start a library scan."},
	{name: "get_library_scan", method: "GET", path: "/api/libraries/{id}/scan", description: "Check the latest scan status."},
	{name: "search_projects", method: "GET", path: "/api/projects", description: "Search, filter, or sort catalog projects."},
	{name: "list_project_facets", method: "GET", path: "/api/project-facets", description: "List available tags and collections."},
	{name: "get_project", method: "GET", path: "/api/projects/{id}", description: "Read project metadata and file IDs."},
	{name: "update_project", method: "PUT", path: "/api/projects/{id}", description: "Update project metadata and cover. Read the current project first and preserve fields you are not changing."},
	{name: "download_project", method: "GET", path: "/api/projects/{id}/download", description: "Download a project ZIP in base64 chunks.", mode: "download"},
	{name: "list_print_runs", method: "GET", path: "/api/projects/{id}/prints", description: "List a project’s print history."},
	{name: "log_print_run", method: "POST", path: "/api/projects/{id}/prints", description: "Record a print attempt against an exact file revision."},
	{name: "delete_print_run", method: "DELETE", path: "/api/projects/{id}/prints/{run}", description: "Delete a print-history entry."},
	{name: "list_file_trash", method: "GET", path: "/api/projects/{id}/trash", description: "List recoverable files in a project’s trash.", admin: true},
	{name: "restore_trashed_file", method: "POST", path: "/api/projects/{id}/trash/{token}/restore", description: "Restore a trashed file, keeping any file already at its original path."},
	{name: "delete_trashed_file", method: "DELETE", path: "/api/projects/{id}/trash/{token}", description: "Permanently remove a file from project trash."},
	{name: "update_file", method: "PUT", path: "/api/files/{id}", description: "Set a file label or move the file to an existing or new project in its library."},
	{name: "delete_file", method: "DELETE", path: "/api/files/{id}", description: "Move a file and any saved revisions to project trash."},
	{name: "replace_file", method: "PUT", path: "/api/files/{id}/content", description: "Upload a replacement with the same extension. Respects version tracking.", mode: "replace"},
	{name: "list_file_versions", method: "GET", path: "/api/files/{id}/versions", description: "List the active file’s saved revisions and storage usage."},
	{name: "set_file_version_tracking", method: "PATCH", path: "/api/files/{id}/versions", description: "Turn version tracking on or off for a file."},
	{name: "delete_file_version", method: "DELETE", path: "/api/files/{id}/versions/{token}", description: "Permanently prune a saved file revision."},
	{name: "restore_file_version", method: "POST", path: "/api/files/{id}/versions/{token}/restore", description: "Promote a saved revision to active and keep the outgoing copy."},
	{name: "download_file", method: "GET", path: "/api/files/{id}/download", description: "Download original or saved revision bytes in base64 chunks.", extra: mcpFileQuery, mode: "download"},
	{name: "get_file_image", method: "GET", path: "/api/files/{id}/image", description: "Get a file image or generated model thumbnail in base64.", extra: mcpFileQuery, mode: "download"},
	{name: "get_model_preview", method: "GET", path: "/api/files/{id}/preview", description: "Get the preview scene and slicer settings for a model plate. Large geometry responses may exceed the response limit.", extra: map[string]any{
		"revision": mcpFileQuery["revision"], "plate": map[string]any{"type": "integer", "minimum": 0}, "simplified": map[string]any{"type": "integer", "enum": []int{0, 1}},
	}},
	{name: "read_file_instructions", method: "GET", path: "/api/files/{id}/instructions", description: "Read an instruction document.", extra: mcpFileQuery},
	{name: "get_viewer_model", method: "GET", path: "/api/files/{id}/model", description: "Get the OBJ or GLB viewer source in base64 chunks.", extra: mcpFileQuery, mode: "download"},
	{name: "review_import", method: "POST", path: "/api/libraries/{id}/import/review", description: "Stage files or a ZIP for review. Returns a token for commit_import.", mode: "upload"},
	{name: "commit_import", method: "POST", path: "/api/libraries/{id}/import/{token}", description: "Commit a reviewed upload. Supply destination and project for a new project, or projectId to add files to an existing project.", mode: "commit"},
	{name: "list_users", method: "GET", path: "/api/users", description: "List Meshara user accounts.", admin: true},
	{name: "create_viewer", method: "POST", path: "/api/users", description: "Create a viewer account. The body role must be viewer."},
	{name: "set_user_disabled", method: "PATCH", path: "/api/users/{id}", description: "Enable or disable a Meshara account."},
}

func newMesharaMCP(router http.Handler, api *huma.OpenAPI, write bool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "meshara", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: "Search the Meshara catalog and manage 3D print projects and files within your granted account permissions.",
	})
	for _, tool := range meshTools {
		if !write && (tool.method != "GET" || tool.admin) {
			continue
		}
		schema, query := tool.schema(api)
		server.AddTool(&mcp.Tool{Name: tool.name, Description: tool.description, InputSchema: schema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: tool.method == "GET"}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return tool.call(ctx, router, query, req.Params.Arguments), nil
		})
	}
	return server
}

var mcpPlaceholder = regexp.MustCompile(`\{([a-z]+)\}`)
var mcpPathToken = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (t meshTool) schema(api *huma.OpenAPI) (map[string]any, []string) {
	fields := make(map[string]any)
	var required, query []string
	for _, match := range mcpPlaceholder.FindAllStringSubmatch(t.path, -1) {
		name := match[1]
		required = append(required, name)
		if name == "token" {
			fields[name] = stringField("Token returned by Meshara.")
		} else {
			fields[name] = map[string]any{"type": "integer", "minimum": 1}
		}
	}
	if entry := api.Paths[t.path]; entry != nil {
		op := map[string]*huma.Operation{"GET": entry.Get, "POST": entry.Post, "PATCH": entry.Patch, "PUT": entry.Put, "DELETE": entry.Delete}[t.method]
		if op != nil {
			for _, field := range op.Parameters {
				if field.In == "query" {
					fields[field.Name] = field.Schema
					query = append(query, field.Name)
				}
			}
			if op.RequestBody != nil {
				if content := op.RequestBody.Content["application/json"]; content != nil && content.Schema != nil {
					definition := content.Schema
					if definition.Ref != "" {
						definition = api.Components.Schemas.SchemaFromRef(definition.Ref)
					}
					fields["body"] = definition
					required = append(required, "body")
				}
			}
		}
	}
	for name, v := range t.extra {
		fields[name] = v
		query = append(query, name)
	}
	file := map[string]any{"type": "object", "required": []string{"name", "data"}, "properties": map[string]any{
		"name": stringField("Filename, including extension."), "data": stringField("Standard base64 file bytes."),
	}}
	switch t.mode {
	case "replace":
		fields["file"] = file
		fields["note"] = stringField("Optional revision note.")
		required = append(required, "file")
	case "upload":
		fields["files"] = map[string]any{"type": "array", "items": file, "minItems": 1}
		required = append(required, "files")
	case "commit":
		fields["body"] = map[string]any{"type": "object", "properties": map[string]any{
			"destination": stringField("New folder name inside the library."), "project": map[string]any{"type": "object"},
			"projectId": map[string]any{"type": "integer", "minimum": 1}, "coverPath": stringField("Uploaded image to use as cover."),
		}}
		required = append(required, "body")
	case "download":
		fields["offset"] = map[string]any{"type": "integer", "minimum": 0, "description": "Starting byte, default 0."}
		fields["length"] = map[string]any{"type": "integer", "minimum": 1, "maximum": mcpDownloadLimit, "description": "Requested bytes, default 262144."}
	}
	schema := map[string]any{"type": "object", "properties": fields, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema, query
}

func (t meshTool) call(ctx context.Context, router http.Handler, query []string, raw json.RawMessage) *mcp.CallToolResult {
	var args map[string]json.RawMessage
	if len(raw) != 0 && json.Unmarshal(raw, &args) != nil {
		return mcpToolError("Provide a JSON object of tool arguments.")
	}
	path := t.path
	for _, match := range mcpPlaceholder.FindAllStringSubmatch(t.path, -1) {
		raw := args[match[1]]
		if match[1] == "token" {
			var token string
			if json.Unmarshal(raw, &token) != nil || !(mcpPathToken.MatchString(token) || t.mode == "commit" && importToken.MatchString(token)) {
				return mcpToolError("Provide a valid token.")
			}
			path = strings.Replace(path, match[0], token, 1)
			continue
		}
		value, err := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || value < 1 {
			return mcpToolError("Provide a positive " + match[1] + ".")
		}
		path = strings.Replace(path, match[0], strconv.FormatInt(value, 10), 1)
	}
	params := make(url.Values)
	for _, name := range query {
		if raw, ok := args[name]; ok {
			var value string
			if json.Unmarshal(raw, &value) != nil {
				value = string(raw)
			}
			params.Set(name, value)
		}
	}
	var body io.Reader
	var contentType string
	switch t.mode {
	case "upload", "replace":
		var err error
		body, contentType, err = mcpMultipart(args, t.mode)
		if err != nil {
			return mcpToolError(err.Error())
		}
	default:
		if data := args["body"]; len(data) != 0 {
			body, contentType = bytes.NewReader(data), "application/json"
		}
	}
	// A nested dispatch needs a fresh Chi route context, but retains the authenticated caller.
	ctx = context.WithValue(ctx, chi.RouteCtxKey, (*chi.Context)(nil))
	req, err := http.NewRequestWithContext(ctx, t.method, path+"?"+params.Encode(), body)
	if err != nil {
		return mcpToolError("Could not build the catalog request.")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	var offset int64
	if t.mode == "download" {
		length := int64(256 << 10)
		if raw, ok := args["offset"]; ok && json.Unmarshal(raw, &offset) != nil {
			return mcpToolError("Invalid byte offset.")
		}
		if raw, ok := args["length"]; ok && json.Unmarshal(raw, &length) != nil {
			return mcpToolError("Invalid byte length.")
		}
		if offset < 0 || length < 1 || length > mcpDownloadLimit || offset > (1<<63)-1-length {
			return mcpToolError("Invalid byte range.")
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	}
	res := &mcpResponse{header: make(http.Header)}
	router.ServeHTTP(res, req)
	if res.full {
		return mcpToolError("The result exceeds the MCP response limit. Use a smaller byte range or narrow the request.")
	}
	data := res.body.Bytes()
	if res.status >= 400 || res.status == 0 {
		var problem struct{ Detail string }
		if json.Unmarshal(data, &problem) == nil && problem.Detail != "" {
			data = []byte(problem.Detail)
		}
		return mcpToolError(fmt.Sprintf("Meshara HTTP %d: %s", res.status, strings.TrimSpace(string(data[:min(len(data), 4096)]))))
	}
	if t.mode == "download" {
		if res.status != http.StatusPartialContent && offset != 0 {
			return mcpToolError("This response does not support a byte offset.")
		}
		result := map[string]any{"data": base64.StdEncoding.EncodeToString(data), "offset": offset, "bytes": len(data),
			"contentType": res.header.Get("Content-Type"), "contentRange": res.header.Get("Content-Range"),
			"contentDisposition": res.header.Get("Content-Disposition")}
		return &mcp.CallToolResult{StructuredContent: result, Content: []mcp.Content{&mcp.TextContent{Text: "File bytes are in structuredContent.data (base64)."}}}
	}
	if len(data) == 0 {
		data = []byte(`{"ok":true}`)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}, StructuredContent: json.RawMessage(data)}
}

func mcpMultipart(args map[string]json.RawMessage, mode string) (io.Reader, string, error) {
	type upload struct{ Name, Data string }
	var files []upload
	field := "files"
	if mode == "replace" {
		field = "file"
		var file upload
		if json.Unmarshal(args[field], &file) != nil {
			return nil, "", errors.New("provide a replacement file")
		}
		files = []upload{file}
	} else if json.Unmarshal(args[field], &files) != nil || len(files) == 0 || len(files) > maxImportFiles {
		return nil, "", errors.New("provide files to import")
	}
	buf := new(bytes.Buffer)
	writer := multipart.NewWriter(buf)
	budget := int64(mcpUploadLimit)
	for _, item := range files {
		if item.Name == "" || len(item.Name) > 1024 || strings.ContainsAny(item.Name, "\r\n\x00") {
			return nil, "", errors.New("invalid upload filename")
		}
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", multipart.FileContentDisposition(field, item.Name))
		header.Set("Content-Type", "application/octet-stream")
		part, err := writer.CreatePart(header)
		if err != nil {
			return nil, "", err
		}
		decoded := base64.NewDecoder(base64.StdEncoding, strings.NewReader(item.Data))
		n, err := io.Copy(part, io.LimitReader(decoded, budget+1))
		if err != nil || n > budget {
			return nil, "", errors.New("invalid base64 or upload exceeds 48 MiB")
		}
		budget -= n
	}
	if mode == "replace" && len(args["note"]) > 0 {
		var note string
		if json.Unmarshal(args["note"], &note) != nil {
			return nil, "", errors.New("invalid revision note")
		}
		if err := writer.WriteField("note", note); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return buf, writer.FormDataContentType(), nil
}

type mcpResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
	full   bool
}

func (w *mcpResponse) Header() http.Header { return w.header }
func (w *mcpResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *mcpResponse) Write(data []byte) (int, error) {
	w.WriteHeader(200)
	if w.body.Len()+len(data) > mcpJSONLimit {
		w.full = true
		return 0, errors.New("response exceeds MCP limit")
	}
	return w.body.Write(data)
}

func mcpToolError(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
