package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookie       = "meshara_session"
	sessionLife         = 14 * 24 * time.Hour
	accountLock   int64 = 907014318
	dummyHash           = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
)

var (
	errNoSession    = errors.New("no active session")
	usernamePattern = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{2,39}$")
)

type account struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}

type credentials struct {
	Username             string `json:"username"`
	Password             string `json:"password"`
	PasswordConfirmation string `json:"passwordConfirmation,omitempty"`
	SetupKey             string `json:"setupKey,omitempty"`
}

type sessionView struct {
	User             *account `json:"user"`
	NeedsSetup       bool     `json:"needsSetup"`
	RequiresSetupKey bool     `json:"requiresSetupKey"`
}

func (s *Service) registerUsers(router chi.Router, api huma.API) {
	router.Get("/api/auth/session", s.sessionStatus)
	router.Post("/api/auth/session", s.signIn)
	router.Delete("/api/auth/session", s.signOut)
	router.Post("/api/auth/setup", s.setupAccount)
	huma.Get(api, "/api/users", s.listUsers)
	huma.Post(api, "/api/users", s.createUser)
	huma.Patch(api, "/api/users/{id}", s.setUserDisabled)
}

func sessionHash(r *http.Request) ([32]byte, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return [32]byte{}, errNoSession
	}
	value, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || len(value) != 32 {
		return [32]byte{}, errNoSession
	}
	return sha256.Sum256(value), nil
}

func (s *Service) sessionUser(r *http.Request) (account, error) {
	hash, err := sessionHash(r)
	if err != nil {
		return account{}, err
	}
	var user account
	err = s.pool.QueryRow(r.Context(), `
		SELECT u.id, u.username, u.role
		FROM users u JOIN user_sessions s ON s.user_id = u.id
		WHERE s.token_hash = $1 AND s.expires_at > now() AND NOT u.disabled
	`, hash[:]).Scan(&user.ID, &user.Username, &user.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return account{}, errNoSession
	}
	return user, err
}

func (s *Service) sessionStatus(w http.ResponseWriter, r *http.Request) {
	user, err := s.sessionUser(r)
	if err == nil {
		writeSession(w, sessionView{User: &user})
		return
	}
	if !errors.Is(err, errNoSession) {
		http.Error(w, "Unable to check session", http.StatusInternalServerError)
		return
	}
	var needsSetup bool
	if err := s.pool.QueryRow(r.Context(), "SELECT NOT EXISTS (SELECT 1 FROM users)").Scan(&needsSetup); err != nil {
		http.Error(w, "Unable to check account setup", http.StatusInternalServerError)
		return
	}
	writeSession(w, sessionView{NeedsSetup: needsSetup, RequiresSetupKey: needsSetup && s.setupKey != ""})
}

func readCredentials(w http.ResponseWriter, r *http.Request) (credentials, bool) {
	var input credentials
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if decoder.Decode(&input) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "Invalid sign-in request", http.StatusBadRequest)
		return credentials{}, false
	}
	input.Username = normalizeUsername(input.Username)
	return input, true
}

func normalizeUsername(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func hashPassword(username, password string) ([]byte, error) {
	if !usernamePattern.MatchString(username) {
		return nil, huma.Error400BadRequest("Use 3–40 letters, numbers, dots, underscores, or hyphens. Start with a letter or number.")
	}
	if len(password) < 12 || len(password) > 72 {
		return nil, huma.Error400BadRequest("Use a password between 12 and 72 bytes")
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
}

func (s *Service) setupAccount(w http.ResponseWriter, r *http.Request) {
	input, ok := readCredentials(w, r)
	if !ok {
		return
	}
	expected, got := sha256.Sum256([]byte(s.setupKey)), sha256.Sum256([]byte(input.SetupKey))
	if s.setupKey != "" && subtle.ConstantTimeCompare(expected[:], got[:]) != 1 {
		http.Error(w, "Incorrect setup key", http.StatusForbidden)
		return
	}
	if input.PasswordConfirmation == "" {
		http.Error(w, "Confirm your password", http.StatusBadRequest)
		return
	}
	if input.Password != input.PasswordConfirmation {
		http.Error(w, "Passwords do not match", http.StatusBadRequest)
		return
	}
	hash, err := hashPassword(input.Username, input.Password)
	if err != nil {
		var status huma.StatusError
		if errors.As(err, &status) {
			http.Error(w, status.Error(), status.GetStatus())
			return
		}
		http.Error(w, "Unable to create administrator", http.StatusInternalServerError)
		return
	}
	ctx := r.Context()
	tx, err := s.beginAccountChange(ctx)
	if err != nil {
		http.Error(w, "Unable to create administrator", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(ctx)
	user := account{Username: input.Username, Role: "admin"}
	err = tx.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role)
		SELECT $1, $2, 'admin' WHERE NOT EXISTS (SELECT 1 FROM users)
		RETURNING id
	`, user.Username, string(hash)).Scan(&user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Setup is already complete. Sign in to Meshara.", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "Unable to create administrator", http.StatusInternalServerError)
		return
	}
	token, err := newSession(ctx, tx, user.ID)
	if err != nil || tx.Commit(ctx) != nil {
		http.Error(w, "Unable to create administrator", http.StatusInternalServerError)
		return
	}
	setSessionCookie(w, r, token, int(sessionLife/time.Second))
	writeSession(w, sessionView{User: &user})
}

func (s *Service) signIn(w http.ResponseWriter, r *http.Request) {
	input, ok := readCredentials(w, r)
	if !ok {
		return
	}
	if !usernamePattern.MatchString(input.Username) || len(input.Password) > 72 {
		http.Error(w, "Incorrect username or password", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	user := account{Username: input.Username}
	var passwordHash string
	err := s.pool.QueryRow(ctx, "SELECT id, role, password_hash, disabled FROM users WHERE username = $1", input.Username).
		Scan(&user.ID, &user.Role, &passwordHash, &user.Disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		passwordHash = dummyHash
	} else if err != nil {
		http.Error(w, "Unable to sign in", http.StatusInternalServerError)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(input.Password)) != nil || user.ID == 0 || user.Disabled {
		http.Error(w, "Incorrect username or password", http.StatusUnauthorized)
		return
	}
	token, err := newSession(ctx, s.pool, user.ID)
	if errors.Is(err, errNoSession) {
		http.Error(w, "Incorrect username or password", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "Unable to sign in", http.StatusInternalServerError)
		return
	}
	setSessionCookie(w, r, token, int(sessionLife/time.Second))
	writeSession(w, sessionView{User: &user})
}

type sessionWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func newSession(ctx context.Context, db sessionWriter, userID int64) (string, error) {
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return "", err
	}
	hash := sha256.Sum256(token)
	if _, err := db.Exec(ctx, "DELETE FROM user_sessions WHERE user_id = $1 AND expires_at <= now()", userID); err != nil {
		return "", err
	}
	result, err := db.Exec(ctx, `
		INSERT INTO user_sessions (token_hash, user_id, expires_at)
		SELECT $1, id, $3 FROM users WHERE id = $2 AND NOT disabled FOR UPDATE
	`, hash[:], userID, time.Now().Add(sessionLife))
	if err != nil {
		return "", err
	}
	if result.RowsAffected() == 0 {
		return "", errNoSession
	}
	return base64.RawURLEncoding.EncodeToString(token), nil
}

func (s *Service) signOut(w http.ResponseWriter, r *http.Request) {
	if hash, err := sessionHash(r); err == nil {
		if _, err := s.pool.Exec(r.Context(), "DELETE FROM user_sessions WHERE token_hash = $1", hash[:]); err != nil {
			http.Error(w, "Unable to sign out", http.StatusInternalServerError)
			return
		}
	}
	setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})
}

func writeSession(w http.ResponseWriter, view sessionView) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(view)
}

func (s *Service) listUsers(ctx context.Context, _ *struct{}) (*result[struct {
	Users []account `json:"users"`
}], error) {
	rows, err := s.pool.Query(ctx, "SELECT id, username, role, disabled FROM users ORDER BY username")
	if err != nil {
		return nil, resourceError(err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowToStructByPos[account])
	if err != nil {
		return nil, resourceError(err)
	}
	out := &result[struct {
		Users []account `json:"users"`
	}]{}
	out.Body.Users = users
	return out, nil
}

type createUserInput struct {
	Body struct {
		Username string `json:"username" maxLength:"40"`
		Password string `json:"password" maxLength:"72" writeOnly:"true"`
		Role     string `json:"role" enum:"admin,viewer"`
	}
}

func (s *Service) createUser(ctx context.Context, in *createUserInput) (*result[account], error) {
	if _, fromMCP := ctx.Value(mcpCallerKey{}).(mcpCaller); fromMCP && in.Body.Role != "viewer" {
		return nil, huma.Error403Forbidden("Administrator accounts must be created from the Meshara web interface")
	}
	user := account{Username: normalizeUsername(in.Body.Username), Role: in.Body.Role}
	hash, err := hashPassword(user.Username, in.Body.Password)
	if err != nil {
		return nil, err
	}
	err = s.pool.QueryRow(ctx, "INSERT INTO users (username, password_hash, role) VALUES ($1, $2, $3) RETURNING id",
		user.Username, string(hash), user.Role).Scan(&user.ID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return nil, huma.Error409Conflict("That username is already taken")
	}
	if err != nil {
		return nil, resourceError(err)
	}
	return &result[account]{Body: user}, nil
}

type disableUserInput struct {
	IDPath
	Body struct {
		Disabled bool `json:"disabled"`
	}
}

func (s *Service) beginAccountChange(ctx context.Context) (pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", accountLock); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

func (s *Service) setUserDisabled(ctx context.Context, in *disableUserInput) (*result[account], error) {
	actor, _ := ctx.Value(accountContextKey{}).(account)
	if actor.ID == in.ID {
		return nil, huma.Error400BadRequest("You cannot disable your own account")
	}
	tx, err := s.beginAccountChange(ctx)
	if err != nil {
		return nil, resourceError(err)
	}
	defer tx.Rollback(ctx)
	var active bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND NOT disabled AND role = 'admin')", actor.ID).Scan(&active); err != nil {
		return nil, resourceError(err)
	}
	if !active {
		return nil, huma.Error403Forbidden("Administrator access required")
	}
	user := account{ID: in.ID, Disabled: in.Body.Disabled}
	err = tx.QueryRow(ctx, "UPDATE users SET disabled = $2 WHERE id = $1 RETURNING username, role", user.ID, user.Disabled).
		Scan(&user.Username, &user.Role)
	if err != nil {
		return nil, resourceError(err)
	}
	if user.Disabled {
		if _, err := tx.Exec(ctx, "DELETE FROM user_sessions WHERE user_id = $1", user.ID); err != nil {
			return nil, resourceError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, resourceError(err)
	}
	return &result[account]{Body: user}, nil
}
