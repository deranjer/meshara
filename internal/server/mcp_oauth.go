package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"golang.org/x/time/rate"
)

const mcpAccessLife = time.Hour
const mcpRefreshLife = 90 * 24 * time.Hour

var pkceText = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

type mcpOAuth struct {
	service *Service
	origin  string
}

func validateMCPOrigin(value string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(value, "/"))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && mcpLoopback(u.Hostname()))) {
		return "", errors.New("MESHARA_PUBLIC_URL must be an HTTPS origin or a loopback HTTP origin")
	}
	return u.String(), nil
}

func mcpLoopback(host string) bool {
	return slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, host)
}

func mcpRedirect(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && mcpLoopback(u.Hostname()))) {
		return nil, errors.New("redirect URI must be HTTPS or loopback HTTP, without credentials or a fragment")
	}
	return u, nil
}

func mcpRedirectAllowed(registered []string, raw string) bool {
	got, err := mcpRedirect(raw)
	if err != nil {
		return false
	}
	if slices.Contains(registered, raw) {
		return true
	}
	if got.Scheme != "http" {
		return false
	}
	for _, uri := range registered {
		u, err := mcpRedirect(uri)
		if err == nil && u.Scheme == got.Scheme && u.Hostname() == got.Hostname() &&
			u.EscapedPath() == got.EscapedPath() && u.RawQuery == got.RawQuery && u.ForceQuery == got.ForceQuery {
			return true
		}
	}
	return false
}

func (o mcpOAuth) mount(r chi.Router) {
	r.Get("/.well-known/oauth-protected-resource", o.resourceMetadata)
	r.Get("/.well-known/oauth-protected-resource/mcp", o.resourceMetadata)
	r.Get("/.well-known/oauth-authorization-server", o.serverMetadata)
	r.Post("/oauth/register", mcpRateLimit(rate.NewLimiter(rate.Every(6*time.Second), 12), o.register))
	tokens := rate.NewLimiter(rate.Every(time.Second), 60)
	r.Post("/oauth/token", mcpRateLimit(tokens, o.token))
	r.Post("/oauth/revoke", mcpRateLimit(tokens, o.revoke))
	r.Get("/api/mcp/consent", o.consentInfo)
	r.Post("/api/mcp/consent", o.consentDecision)
	r.Get("/api/mcp/connections", o.listConnections)
	r.Delete("/api/mcp/connections/{id}", o.disconnect)
}

func mcpRateLimit(limiter *rate.Limiter, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !limiter.Allow() {
			w.Header().Set("Retry-After", "6")
			mcpOAuthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "Try again shortly.")
			return
		}
		next(w, r)
	}
}

func (o mcpOAuth) resourceMetadata(w http.ResponseWriter, _ *http.Request) {
	mcpJSON(w, 200, map[string]any{
		"resource": o.origin + "/mcp", "resource_name": "Meshara",
		"authorization_servers": []string{o.origin}, "scopes_supported": []string{"read", "write", "offline_access"},
		"bearer_methods_supported": []string{"header"},
	})
}

func (o mcpOAuth) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	mcpJSON(w, 200, map[string]any{
		"issuer": o.origin, "authorization_endpoint": o.origin + "/oauth/authorize",
		"token_endpoint": o.origin + "/oauth/token", "registration_endpoint": o.origin + "/oauth/register",
		"revocation_endpoint": o.origin + "/oauth/revoke", "response_types_supported": []string{"code"},
		"grant_types_supported":            []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                           []string{"read", "write", "offline_access"}, "authorization_response_iss_parameter_supported": true,
	})
}

func (o mcpOAuth) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string   `json:"client_name"`
		URIs []string `json:"redirect_uris"`
		Auth string   `json:"token_endpoint_auth_method"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req) != nil ||
		len(req.URIs) == 0 || len(req.URIs) > 10 || (req.Auth != "" && req.Auth != "none") {
		mcpOAuthError(w, 400, "invalid_client_metadata", "Register a public client with 1–10 redirect URIs.")
		return
	}
	for _, uri := range req.URIs {
		if _, err := mcpRedirect(uri); err != nil {
			mcpOAuthError(w, 400, "invalid_redirect_uri", err.Error())
			return
		}
	}
	name := []rune(strings.TrimSpace(req.Name))
	if len(name) == 0 {
		name = []rune("MCP client")
	}
	req.Name = string(name[:min(100, len(name))])
	ctx := r.Context()
	tx, err := o.service.pool.Begin(ctx)
	if err != nil {
		mcpOAuthError(w, 500, "server_error", "Could not register client.")
		return
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	for _, query := range []string{
		"SELECT pg_advisory_xact_lock(968731426)",
		"DELETE FROM mcp_codes WHERE expires_at <= now()",
		"DELETE FROM mcp_connections WHERE refresh_expires <= now()",
		`DELETE FROM mcp_clients c WHERE c.created_at < now() - interval '1 day'
			AND NOT EXISTS (SELECT 1 FROM mcp_codes WHERE client_id = c.id)
			AND NOT EXISTS (SELECT 1 FROM mcp_connections WHERE client_id = c.id)`,
	} {
		if _, err := tx.Exec(ctx, query); err != nil {
			mcpOAuthError(w, 500, "server_error", "Could not register client.")
			return
		}
	}
	id := rand.Text()
	tag, err := tx.Exec(ctx, `INSERT INTO mcp_clients (id, name, redirect_uris)
		SELECT $1,$2,$3 WHERE (SELECT count(*) FROM mcp_clients) < 1000`, id, req.Name, req.URIs)
	if err != nil || tx.Commit(ctx) != nil {
		mcpOAuthError(w, 500, "server_error", "Could not register client.")
		return
	}
	if tag.RowsAffected() == 0 {
		mcpOAuthError(w, 503, "temporarily_unavailable", "Too many registered clients.")
		return
	}
	mcpJSON(w, 201, map[string]any{
		"client_id": id, "client_name": req.Name, "redirect_uris": req.URIs, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	})
}

type mcpConsent struct {
	Query   string `json:"query"`
	Approve bool   `json:"approve"`
	Write   bool   `json:"write"`
}

func (o mcpOAuth) consent(ctx context.Context, params url.Values, user account) (string, *url.URL, bool, error) {
	target, err := mcpRedirect(params.Get("redirect_uri"))
	resource := params.Get("resource")
	if err != nil || params.Get("response_type") != "code" || params.Get("code_challenge_method") != "S256" ||
		!pkceText.MatchString(params.Get("code_challenge")) || len(params.Get("code_challenge")) != 43 ||
		(resource != "" && resource != o.origin+"/mcp") {
		return "", nil, false, errors.New("invalid authorization request. S256 PKCE is required")
	}
	var name string
	var uris []string
	if err := o.service.pool.QueryRow(ctx, "SELECT name, redirect_uris FROM mcp_clients WHERE id = $1",
		params.Get("client_id")).Scan(&name, &uris); err != nil || !mcpRedirectAllowed(uris, target.String()) {
		return "", nil, false, errors.New("client or redirect URI is unrecognized")
	}
	scope := strings.Fields(params.Get("scope"))
	return name, target, user.Role == "admin" && (len(scope) == 0 || slices.Contains(scope, "write")), nil
}

func (o mcpOAuth) consentInfo(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value(accountContextKey{}).(account)
	name, target, write, err := o.consent(r.Context(), r.URL.Query(), user)
	if err != nil {
		mcpOAuthError(w, 400, "invalid_request", err.Error())
		return
	}
	mcpJSON(w, 200, map[string]any{"clientName": name, "redirectHost": target.Host, "canWrite": write})
}

func (o mcpOAuth) consentDecision(w http.ResponseWriter, r *http.Request) {
	var req mcpConsent
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req) != nil {
		mcpOAuthError(w, 400, "invalid_request", "Invalid consent request.")
		return
	}
	ctx := r.Context()
	user, _ := ctx.Value(accountContextKey{}).(account)
	params, err := url.ParseQuery(req.Query)
	if err != nil || user.ID <= 0 {
		mcpOAuthError(w, 400, "invalid_request", "Invalid consent request.")
		return
	}
	_, target, canWrite, err := o.consent(ctx, params, user)
	if err != nil {
		mcpOAuthError(w, 400, "invalid_request", err.Error())
		return
	}
	q := target.Query()
	q.Del("code")
	q.Del("error")
	q.Set("state", params.Get("state"))
	q.Set("iss", o.origin)
	if req.Approve {
		code := rand.Text()
		_, err := o.service.pool.Exec(ctx, `INSERT INTO mcp_codes (hash,client_id,user_id,redirect_uri,challenge,writable,expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, mcpTokenHash(code), params.Get("client_id"), user.ID,
			params.Get("redirect_uri"), params.Get("code_challenge"), canWrite && req.Write, time.Now().Add(5*time.Minute))
		if err != nil {
			mcpOAuthError(w, 500, "server_error", "Could not approve connection.")
			return
		}
		q.Set("code", code)
	} else {
		q.Set("error", "access_denied")
	}
	target.RawQuery = q.Encode()
	mcpJSON(w, 200, map[string]string{"redirectUrl": target.String()})
}

func mcpTokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func (o mcpOAuth) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		mcpOAuthError(w, 400, "invalid_request", "Invalid token request.")
		return
	}
	form := r.PostForm
	if resource := form.Get("resource"); resource != "" && resource != o.origin+"/mcp" {
		mcpOAuthError(w, 400, "invalid_target", "Unknown resource.")
		return
	}
	ctx := r.Context()
	access, refresh := "ma_"+rand.Text(), "mr_"+rand.Text()
	expiration, refreshExpiration := time.Now().Add(mcpAccessLife), time.Now().Add(mcpRefreshLife)
	var writable bool
	var err error
	switch form.Get("grant_type") {
	case "authorization_code":
		verifier := form.Get("code_verifier")
		if !pkceText.MatchString(verifier) {
			mcpOAuthError(w, 400, "invalid_grant", "Invalid PKCE verifier.")
			return
		}
		challenge := base64.RawURLEncoding.EncodeToString(mcpTokenHash(verifier))
		err = o.service.pool.QueryRow(ctx, `WITH consumed AS (
			DELETE FROM mcp_codes c USING users u
			WHERE c.hash=$1 AND c.client_id=$2 AND c.redirect_uri=$3 AND c.challenge=$4 AND c.expires_at>now()
				AND u.id=c.user_id AND NOT u.disabled
			RETURNING c.client_id,c.user_id,c.writable)
			INSERT INTO mcp_connections (client_id,user_id,writable,access_hash,access_expires,refresh_hash,refresh_expires)
			SELECT client_id,user_id,writable,$5,$6,$7,$8 FROM consumed RETURNING writable`,
			mcpTokenHash(form.Get("code")), form.Get("client_id"), form.Get("redirect_uri"), challenge,
			mcpTokenHash(access), expiration, mcpTokenHash(refresh), refreshExpiration).Scan(&writable)
	case "refresh_token":
		err = o.service.pool.QueryRow(ctx, `UPDATE mcp_connections c
			SET access_hash=$3, access_expires=$4, refresh_hash=$5, refresh_expires=$6 FROM users u
			WHERE c.refresh_hash=$1 AND c.client_id=$2 AND c.refresh_expires>now() AND u.id=c.user_id AND NOT u.disabled
			RETURNING c.writable`, mcpTokenHash(form.Get("refresh_token")), form.Get("client_id"),
			mcpTokenHash(access), expiration, mcpTokenHash(refresh), refreshExpiration).Scan(&writable)
	default:
		mcpOAuthError(w, 400, "unsupported_grant_type", "Use authorization_code or refresh_token.")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		mcpOAuthError(w, 400, "invalid_grant", "The code or refresh token is invalid or expired.")
		return
	}
	if err != nil {
		mcpOAuthError(w, 500, "server_error", "Could not issue tokens.")
		return
	}
	scope := "read offline_access"
	if writable {
		scope = "read write offline_access"
	}
	mcpJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(mcpAccessLife.Seconds()),
		"refresh_token": refresh, "scope": scope})
}

func (o mcpOAuth) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		mcpOAuthError(w, 400, "invalid_request", "Invalid revocation request.")
		return
	}
	if _, err := o.service.pool.Exec(r.Context(), `DELETE FROM mcp_connections WHERE client_id=$1
		AND (access_hash=$2 OR refresh_hash=$2)`, r.PostForm.Get("client_id"), mcpTokenHash(r.PostForm.Get("token"))); err != nil {
		mcpOAuthError(w, 500, "server_error", "Could not revoke the connection.")
		return
	}
	w.WriteHeader(200)
}

type mcpConnection struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Write   bool      `json:"write"`
	Created time.Time `json:"created"`
}

func (o mcpOAuth) listConnections(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := ctx.Value(accountContextKey{}).(account)
	rows, err := o.service.pool.Query(ctx, `SELECT c.id,a.name,c.writable,c.created_at FROM mcp_connections c
		JOIN mcp_clients a ON a.id=c.client_id WHERE c.user_id=$1 AND c.refresh_expires>now() ORDER BY c.id DESC`, user.ID)
	if err != nil {
		mcpOAuthError(w, 500, "server_error", "Could not list connected apps.")
		return
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (mcpConnection, error) {
		var entry mcpConnection
		err := row.Scan(&entry.ID, &entry.Name, &entry.Write, &entry.Created)
		return entry, err
	})
	if err != nil {
		mcpOAuthError(w, 500, "server_error", "Could not list connected apps.")
		return
	}
	mcpJSON(w, 200, items)
}

func (o mcpOAuth) disconnect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := ctx.Value(accountContextKey{}).(account)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if _, err := o.service.pool.Exec(ctx, "DELETE FROM mcp_connections WHERE id=$1 AND user_id=$2", id, user.ID); err != nil {
		mcpOAuthError(w, 500, "server_error", "Could not disconnect app.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func mcpJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func mcpOAuthError(w http.ResponseWriter, status int, code, message string) {
	mcpJSON(w, status, map[string]string{"error": code, "error_description": message, "detail": message})
}
