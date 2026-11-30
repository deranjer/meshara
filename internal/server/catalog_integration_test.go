package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshara/internal/db"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

func testRouter(s *Service) chi.Router {
	router := chi.NewRouter()
	router.Use(s.Access)
	s.Register(router, humachi.New(router, huma.DefaultConfig("Test Meshara", "1")))
	return router
}

func TestLibraryAccessRouteBindsLibraryID(t *testing.T) {
	router := chi.NewRouter()
	api := humachi.New(router, huma.DefaultConfig("Test Meshara", "1"))
	var id int64
	huma.Patch(api, "/api/libraries/{id}", func(_ context.Context, in *libraryAccessInput) (*struct{}, error) {
		id = in.ID
		return nil, nil
	})
	req := httptest.NewRequest(http.MethodPatch, "/api/libraries/42", strings.NewReader(`{"readOnly":false}`))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent || id != 42 {
		t.Fatalf("status = %d, library ID = %d, response = %s", res.Code, id, res.Body.String())
	}
}

func TestRoutesAndAuthentication(t *testing.T) {
	s := New(context.Background(), nil, "", "secret")
	router := testRouter(s)
	r := httptest.NewRequest(http.MethodGet, "/openapi.json", nil)
	denied := httptest.NewRecorder()
	router.ServeHTTP(denied, r)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("authentication status %d", denied.Code)
	}
	r.SetBasicAuth("meshara", "secret")
	legacy := httptest.NewRecorder()
	router.ServeHTTP(legacy, r)
	if legacy.Code != http.StatusUnauthorized {
		t.Fatalf("shared Basic credentials should require account setup: %d", legacy.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader("{}"))
	r.Header.Set("Origin", "https://elsewhere.example")
	r.SetBasicAuth("meshara", "secret")
	crossOrigin := httptest.NewRecorder()
	router.ServeHTTP(crossOrigin, r)
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status %d", crossOrigin.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"owner","password":"long-password"}`))
	wrongKey := httptest.NewRecorder()
	router.ServeHTTP(wrongKey, r)
	if wrongKey.Code != http.StatusForbidden {
		t.Fatalf("setup key status %d", wrongKey.Code)
	}
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"missing confirmation", `{"username":"owner","password":"long-password","setupKey":"secret"}`, "Confirm your password"},
		{"mismatched confirmation", `{"username":"owner","password":"long-password","passwordConfirmation":"other-password","setupKey":"secret"}`, "Passwords do not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(tc.body))
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != http.StatusBadRequest || strings.TrimSpace(res.Body.String()) != tc.want {
				t.Fatalf("setup status %d, response %q", res.Code, res.Body.String())
			}
		})
	}
}

func TestCatalogScanAndDownload(t *testing.T) {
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
	base := t.TempDir()
	root := filepath.Join(base, "Test Library")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	original := []byte("unmodified original fixture")
	fileName := filepath.Join(root, "Grommet-13p2.stl")
	if err := os.WriteFile(fileName, original, 0644); err != nil {
		t.Fatal(err)
	}

	s := New(ctx, pool, base, "")
	router := testRouter(s)
	var session *http.Cookie
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if session != nil {
			req.AddCookie(session)
		}
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s %s: status %d, wanted %d. %s", method, path, out.Code, want, out.Body.String())
		}
		return out
	}
	decode := func(out *httptest.ResponseRecorder, target any) {
		t.Helper()
		if err := json.Unmarshal(out.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
	}
	setup := request("POST", "/api/auth/setup", `{"username":"owner","password":"long-password","passwordConfirmation":"long-password"}`, 200)
	var owner sessionView
	decode(setup, &owner)
	defer pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", owner.User.ID)
	session = setup.Result().Cookies()[0]
	administratorSession := session
	request("GET", "/openapi.json", "", 200)
	request("POST", "/api/auth/setup", `{"username":"another","password":"long-password","passwordConfirmation":"long-password"}`, 409)

	var viewer account
	decode(request("POST", "/api/users", `{"username":"viewer","password":"viewer-password","role":"viewer"}`, 200), &viewer)
	defer pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", viewer.ID)
	session = request("POST", "/api/auth/session", `{"username":"VIEWER","password":"viewer-password"}`, 200).Result().Cookies()[0]
	viewerSession := session
	request("GET", "/api/projects", "", 200)
	request("GET", "/api/users", "", 403)
	request("GET", "/api/library-directories", "", 403)
	request("POST", "/api/libraries", `{"name":"Viewer","root":"."}`, 403)
	session = administratorSession
	viewerPath := "/api/users/" + strconv.FormatInt(viewer.ID, 10)
	request("PATCH", viewerPath, `{"disabled":true}`, 200)
	request("PATCH", viewerPath, `{"disabled":false}`, 200)
	session = viewerSession
	request("GET", "/api/projects", "", 401)
	session = administratorSession

	var folders directoryView
	decode(request("GET", "/api/library-directories", "", 200), &folders)
	if folders.Path != "." || len(folders.Directories) != 1 || folders.Directories[0] != "Test Library" {
		t.Fatalf("unexpected folders: %+v", folders)
	}
	decode(request("GET", "/api/library-directories?path="+url.QueryEscape("Test Library"), "", 200), &folders)
	if folders.Path != "Test Library" || len(folders.Directories) != 0 {
		t.Fatalf("unexpected nested folders: %+v", folders)
	}
	request("GET", "/api/library-directories?path=..", "", 400)
	var library libraryView
	decode(request("POST", "/api/libraries", `{"name":"Test","root":"Test Library","readOnly":true}`, 200), &library)
	defer pool.Exec(context.Background(), "DELETE FROM libraries WHERE id = $1", library.ID)
	number := func(id int64) string { return strconv.FormatInt(id, 10) }
	scanEndpoint := "/api/libraries/" + number(library.ID) + "/scan"
	waitForScan := func(status string) {
		t.Helper()
		for {
			var job jobView
			decode(request("GET", scanEndpoint, "", 200), &job)
			if job.Status == status {
				return
			}
			if job.Status != "running" {
				t.Fatalf("unexpected scan status: %+v", job)
			}
			select {
			case <-ctx.Done():
				t.Fatal("scan timed out")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	scan := func(status string) {
		t.Helper()
		request("POST", scanEndpoint, "{}", 200)
		waitForScan(status)
	}
	scan("finished")
	var listing listView
	decode(request("GET", "/api/projects?q=13.2&library="+number(library.ID), "", 200), &listing)
	if len(listing.Projects) != 1 || len(listing.Projects[0].MatchedFiles) != 1 {
		t.Fatalf("wrong search results: %+v", listing)
	}
	projectEndpoint := "/api/projects/" + number(listing.Projects[0].ID)
	var detail detailView
	decode(request("GET", projectEndpoint, "", 200), &detail)
	if len(detail.Files) != 1 {
		t.Fatalf("wrong files: %+v", detail.Files)
	}
	id := detail.Files[0].ID
	fileEndpoint := "/api/files/" + number(id)
	out := request("GET", fileEndpoint+"/download", "", 200)
	if sha256.Sum256(original) != sha256.Sum256(out.Body.Bytes()) {
		t.Fatal("download bytes differ")
	}
	request("PUT", fileEndpoint, `{"label":"Ceiling bushing","newProjectTitle":"Ceiling speaker parts"}`, 204)
	scan("finished")
	decode(request("GET", "/api/projects?q=13p2&library="+number(library.ID), "", 200), &listing)
	if len(listing.Projects) != 1 || listing.Projects[0].Title != "Ceiling speaker parts" {
		t.Fatalf("manual grouping lost: %+v", listing)
	}
	projectEndpoint = "/api/projects/" + number(listing.Projects[0].ID)
	if err := os.Remove(fileName); err != nil {
		t.Fatal(err)
	}
	scan("failed")
	decode(request("GET", projectEndpoint, "", 200), &detail)
	if len(detail.Files) != 1 || detail.Files[0].ID != id || detail.Files[0].Missing || detail.Files[0].Label != "Ceiling bushing" {
		t.Fatalf("interrupted or unavailable scan damaged inventory: %+v", detail)
	}
	if err := os.WriteFile(filepath.Join(root, ".meshara-library"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	scan("finished")
	decode(request("GET", projectEndpoint, "", 200), &detail)
	if len(detail.Files) != 1 || detail.Files[0].ID != id || !detail.Files[0].Missing {
		t.Fatalf("completed scan did not mark missing: %+v", detail)
	}

	libraryEndpoint := "/api/libraries/" + number(library.ID)
	session = request("POST", "/api/auth/session", `{"username":"viewer","password":"viewer-password"}`, 200).Result().Cookies()[0]
	request("DELETE", libraryEndpoint, "", 403)
	session = administratorSession
	scanLock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer scanLock.Rollback(ctx)
	if _, err := scanLock.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -library.ID); err != nil {
		t.Fatal(err)
	}
	request("DELETE", libraryEndpoint, "", 409)
	if err := scanLock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileName, original, 0644); err != nil {
		t.Fatal(err)
	}
	request("DELETE", libraryEndpoint, "", 204)
	request("DELETE", libraryEndpoint, "", 404)
	request("GET", projectEndpoint, "", 404)
	request("GET", fileEndpoint+"/download", "", 404)
	remaining, err := os.ReadFile(fileName)
	if err != nil || string(remaining) != string(original) {
		t.Fatalf("deleting library changed the original: %v", err)
	}
	var recreated libraryView
	decode(request("POST", "/api/libraries", `{"name":"Test","root":"Test Library","readOnly":true}`, 200), &recreated)
	defer pool.Exec(context.Background(), "DELETE FROM libraries WHERE id = $1", recreated.ID)

	var libraries libraryList
	decode(request("GET", "/api/libraries", "", 200), &libraries)
	if len(libraries.Libraries) != 1 || libraries.Libraries[0].Folder != "Test Library" {
		t.Fatalf("unexpected library folders: %+v", libraries)
	}
	libraryEndpoint = "/api/libraries/" + number(recreated.ID)
	var writable libraryView
	decode(request("PATCH", libraryEndpoint, `{"readOnly":false}`, 200), &writable)
	if writable.ReadOnly {
		t.Fatal("uploads were not enabled")
	}
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	part, err := form.CreateFormFile("files", "uploaded.stl")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(original); err != nil {
		t.Fatal(err)
	}
	if _, err := form.CreateFormFile("files", "cover.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := form.CreateFormFile("files", "readme.md"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	review := httptest.NewRequest(http.MethodPost, libraryEndpoint+"/import/review", &upload)
	review.Header.Set("Content-Type", form.FormDataContentType())
	review.AddCookie(administratorSession)
	staged := httptest.NewRecorder()
	router.ServeHTTP(staged, review)
	if staged.Code != http.StatusOK {
		t.Fatalf("review failed: %d %s", staged.Code, staged.Body.String())
	}
	var preview struct{ Token string }
	decode(staged, &preview)
	var imported struct{ ProjectID int64 }
	decode(request("POST", libraryEndpoint+"/import/"+preview.Token,
		`{"destination":"Uploaded project","project":{"title":"Imported model","notes":"Test notes","tags":["sample"]}}`, 200), &imported)
	projectEndpoint = "/api/projects/" + number(imported.ProjectID)
	decode(request("GET", projectEndpoint, "", 200), &detail)
	if detail.Project.Notes != "Test notes" || len(detail.Project.Tags) != 1 || len(detail.Files) != 3 {
		t.Fatalf("import did not retain files and metadata: %+v", detail)
	}
	decode(request("GET", "/api/projects?q=Imported", "", 200), &listing)
	if len(listing.Projects) != 1 || listing.Projects[0].FileCount != 3 ||
		len(listing.Projects[0].Formats) != 1 || listing.Projects[0].Formats[0] != "stl" || listing.Projects[0].PreviewFileID == nil {
		t.Fatalf("unexpected catalog card: %+v", listing)
	}
	fields := detail.Project.projectFields
	fields.CoverIcon = "stl"
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	decode(request("PUT", projectEndpoint, string(body), 200), &detail)
	listing = listView{}
	decode(request("GET", "/api/projects?q=Imported", "", 200), &listing)
	if len(listing.Projects) != 1 || listing.Projects[0].CoverIcon != "stl" || listing.Projects[0].PreviewFileID != nil {
		t.Fatalf("selected icon should take precedence over an automatic image: %+v", listing)
	}
	uploaded, err := os.ReadFile(filepath.Join(root, "Uploaded project", "uploaded.stl"))
	if err != nil || !bytes.Equal(uploaded, original) {
		t.Fatalf("unexpected uploaded file: %v", err)
	}
	const attachmentToken = ".meshara-import-857483"
	attachment := []byte("an additional copy of the model")
	if err := os.Mkdir(filepath.Join(root, attachmentToken), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, attachmentToken, "uploaded.stl"), attachment, 0644); err != nil {
		t.Fatal(err)
	}
	request("POST", libraryEndpoint+"/import/"+attachmentToken, `{"projectId":`+number(imported.ProjectID)+`}`, 204)
	scanEndpoint = libraryEndpoint + "/scan"
	scan("finished")
	decode(request("GET", projectEndpoint, "", 200), &detail)
	if len(detail.Files) != 4 || detail.Project.Notes != "Test notes" {
		t.Fatalf("original project did not retain the added file and its details: %+v", detail)
	}
	added, err := os.ReadFile(filepath.Join(root, "Uploaded project", "upload-857483", "uploaded.stl"))
	if err != nil || !bytes.Equal(added, attachment) {
		t.Fatalf("unexpected added file: %v", err)
	}
	var attachmentID int64
	for _, file := range detail.Files {
		if strings.Contains(file.Path, "/upload-857483/") {
			attachmentID = file.ID
		}
	}
	if attachmentID == 0 {
		t.Fatal("missing attachment catalog entry")
	}
	attachmentEndpoint := "/api/files/" + number(attachmentID)
	upload.Reset()
	form = multipart.NewWriter(&upload)
	part, err = form.CreateFormFile("file", "updated.STL")
	if err != nil {
		t.Fatal(err)
	}
	model := []byte("solid updated\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid updated\n")
	if _, err := part.Write(model); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	replace := httptest.NewRequest(http.MethodPut, attachmentEndpoint+"/content", &upload)
	replace.Header.Set("Content-Type", form.FormDataContentType())
	replace.AddCookie(administratorSession)
	replaced := httptest.NewRecorder()
	router.ServeHTTP(replaced, replace)
	if replaced.Code != http.StatusNoContent {
		t.Fatalf("replace failed: %d %s", replaced.Code, replaced.Body.String())
	}
	if got := request("GET", attachmentEndpoint+"/download", "", 200).Body.Bytes(); !bytes.Equal(got, model) {
		t.Fatal("replacement did not preserve the file URL")
	}
	if got := request("GET", attachmentEndpoint+"/image", "", 200).Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("unexpected thumbnail type: %q", got)
	}
	fields.CoverIcon, fields.CoverFileID = "", &attachmentID
	body, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	decode(request("PUT", projectEndpoint, string(body), 200), &detail)
	if detail.Project.PreviewFileID == nil || *detail.Project.PreviewFileID != attachmentID {
		t.Fatal("selected model thumbnail did not become the cover")
	}
	trashEndpoint := projectEndpoint + "/trash"
	var trash []trashedFileView
	decode(request("GET", trashEndpoint, "", 200), &trash)
	if len(trash) != 1 || !trash[0].Replaced {
		t.Fatalf("replacement did not archive its previous revision: %+v", trash)
	}
	var restored struct{ Path string }
	decode(request("POST", trashEndpoint+"/"+trash[0].Token+"/restore", "", 200), &restored)
	if restored.Path == "" || restored.Path == trash[0].Path {
		t.Fatalf("restoring a replaced file would overwrite the current revision: %+v", restored)
	}
	bodyFromDisk, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(restored.Path)))
	if err != nil || !bytes.Equal(bodyFromDisk, original) {
		t.Fatalf("restored bytes differ from previous revision: %v", err)
	}
	if got := request("GET", attachmentEndpoint+"/download", "", 200).Body.Bytes(); !bytes.Equal(got, model) {
		t.Fatal("restoring the previous revision changed the replacement")
	}
	versionEndpoint := attachmentEndpoint + "/versions"
	request("PATCH", versionEndpoint, `{"tracking":true}`, 204)
	replaceVersion := func(content []byte, note string) {
		t.Helper()
		var payload bytes.Buffer
		form := multipart.NewWriter(&payload)
		part, err := form.CreateFormFile("file", "version.stl")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatal(err)
		}
		if err := form.WriteField("note", note); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPut, attachmentEndpoint+"/content", &payload)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.AddCookie(administratorSession)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusNoContent {
			t.Fatalf("replace failed: %d %s", res.Code, res.Body.String())
		}
	}
	replaceVersion(model, "Duplicate")
	var history fileVersions
	decode(request("GET", versionEndpoint, "", 200), &history)
	if !history.Tracking || history.SavedSize != 0 || len(history.Versions) != 0 || history.Note != "" {
		t.Fatalf("identical replacement changed history: %+v", history)
	}
	replaceVersion(original, "Updated model")
	decode(request("GET", versionEndpoint, "", 200), &history)
	if len(history.Versions) != 1 || history.Note != "Updated model" || history.SavedSize != int64(len(model)) {
		t.Fatalf("wrong tracked history: %+v", history)
	}
	token := history.Versions[0].Token
	if got := request("GET", attachmentEndpoint+"/download?revision="+token, "", 200).Body.Bytes(); !bytes.Equal(got, model) {
		t.Fatal("saved revision download did not match its original bytes")
	}
	request("GET", attachmentEndpoint+"/preview?revision="+token, "", 200)
	decode(request("GET", trashEndpoint, "", 200), &trash)
	if len(trash) != 0 {
		t.Fatalf("tracked history also appeared in trash: %+v", trash)
	}
	request("PATCH", versionEndpoint, `{"tracking":false}`, 204)
	request("POST", versionEndpoint+"/"+token+"/restore", "", 204)
	if got := request("GET", attachmentEndpoint+"/download", "", 200).Body.Bytes(); !bytes.Equal(got, model) {
		t.Fatal("restoration did not make the selected bytes active")
	}
	decode(request("GET", versionEndpoint, "", 200), &history)
	if history.Tracking || len(history.Versions) != 2 || history.Versions[0].Note != "Updated model" {
		t.Fatalf("restoration did not retain the outgoing revision: %+v", history)
	}
	for _, version := range history.Versions {
		request("DELETE", versionEndpoint+"/"+version.Token, "", 204)
	}
	request("GET", attachmentEndpoint+"/download?revision="+token, "", 404)
	request("DELETE", attachmentEndpoint, "", 204)
	request("GET", attachmentEndpoint+"/download", "", 404)
	if _, err := os.Stat(filepath.Join(root, "Uploaded project", "upload-857483", "uploaded.stl")); !os.IsNotExist(err) {
		t.Fatalf("deleted file remained on disk: %v", err)
	}
	decode(request("GET", trashEndpoint, "", 200), &trash)
	if len(trash) != 1 || trash[0].Replaced {
		t.Fatalf("deletion did not archive the file: %+v", trash)
	}
	archived := filepath.Join(root, fileTrashDirectory(trash[0].Token), "original")
	if got, err := os.ReadFile(archived); err != nil || !bytes.Equal(got, model) {
		t.Fatalf("trash did not preserve the deleted bytes: %v", err)
	}
	request("PATCH", libraryEndpoint, `{"readOnly":true}`, 200)
	request("POST", libraryEndpoint+"/import/review", "", 403)

	deletedFile := "/api/files/" + number(detail.Files[0].ID)
	confirmation, err := json.Marshal(map[string]string{"confirmation": detail.Project.Title})
	if err != nil {
		t.Fatal(err)
	}
	session = request("POST", "/api/auth/session", `{"username":"viewer","password":"viewer-password"}`, 200).Result().Cookies()[0]
	request("DELETE", projectEndpoint, string(confirmation), 403)
	session = administratorSession
	request("DELETE", projectEndpoint, string(confirmation), 403)
	request("PATCH", libraryEndpoint, `{"readOnly":false}`, 200)
	request("DELETE", projectEndpoint, `{"confirmation":"wrong title"}`, 400)
	request("GET", deletedFile+"/download", "", 200)
	deletedPath := filepath.Join(root, "Uploaded project", "uploaded.stl")
	unrelatedPath := filepath.Join(root, "Uploaded project", ".untracked")
	if err := os.WriteFile(unrelatedPath, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	printEndpoint := projectEndpoint + "/prints"
	file := detail.Files[0]
	run, err := json.Marshal(map[string]any{"fileId": file.ID, "fileModified": file.Modified, "fileBytes": file.Bytes,
		"printedAt": time.Now(), "outcome": "success", "printer": "Elegoo", "filament": "PLA"})
	if err != nil {
		t.Fatal(err)
	}
	request("POST", printEndpoint, string(run), 200)
	var runs []printRunView
	decode(request("GET", printEndpoint, "", 200), &runs)
	if len(runs) != 1 || runs[0].FilePath != file.Path || !runs[0].FileModified.Equal(file.Modified) {
		t.Fatalf("print run did not retain file revision: %+v", runs)
	}
	request("DELETE", projectEndpoint, string(confirmation), 204)
	if _, err := os.Stat(archived); !os.IsNotExist(err) {
		t.Fatalf("project purge retained archived file: %v", err)
	}
	request("GET", printEndpoint, "", 404)
	request("GET", projectEndpoint, "", 404)
	request("GET", projectEndpoint+"/download", "", 404)
	request("GET", deletedFile+"/download", "", 404)
	scanEndpoint = libraryEndpoint + "/scan"
	scan("finished")
	listing = listView{}
	decode(request("GET", "/api/projects?q=Imported", "", 200), &listing)
	if len(listing.Projects) != 0 {
		t.Fatalf("scan restored a deleted project: %+v", listing)
	}
	var scanResult jobView
	decode(request("GET", scanEndpoint, "", 200), &scanResult)
	if scanResult.VisibleProjects == nil || *scanResult.VisibleProjects != 1 ||
		scanResult.DeletedProjects == nil || *scanResult.DeletedProjects != 0 {
		t.Fatalf("scan found unexpected projects after purge: %+v", scanResult)
	}
	if _, err := os.Stat(deletedPath); !os.IsNotExist(err) {
		t.Fatalf("project file remained on disk: %v", err)
	}
	if _, err := os.Stat(unrelatedPath); err != nil {
		t.Fatalf("unrelated file was removed: %v", err)
	}
}
