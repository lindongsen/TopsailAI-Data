// Package server implements the HTTP server for topsailai-data.
//
// The server exposes the same capabilities as the CLI through a REST API,
// allowing remote clients to manage objects over HTTP.
package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/backend"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// Server is the HTTP server for topsailai-data.
type Server struct {
	resolver             SpaceResolver
	token                string
	maxBody              int64
	requireTransferClean bool
	httpServer           *http.Server
}

// SpaceResolver returns the backend that serves a caller's space. The server
// resolves one backend per request from the x-external-user-id header, so each
// caller is routed to its own isolated store.
type SpaceResolver interface {
	Resolve(spaceID string) (backend.Backend, error)
	Close() error
}

// fixedResolver routes every request to a single backend. It keeps the simple
// New(b, cfg) constructor working for tests and single-space deployments.
type fixedResolver struct {
	b backend.Backend
}

func (f fixedResolver) Resolve(string) (backend.Backend, error) { return f.b, nil }
func (f fixedResolver) Close() error                            { return nil }

// Config holds server configuration.
type Config struct {
	Addr                 string
	Token                string
	MaxBodyBytes         int64
	ReadTimeout          time.Duration
	WriteTimeout         time.Duration
	IdleTimeout          time.Duration
	RequireTransferClean bool
}

// DefaultConfig returns defaults for the standalone server constructor.
func DefaultConfig() *Config {
	return &Config{
		Addr:         "127.0.0.1:8080",
		Token:        "",
		MaxBodyBytes: 100 * 1024 * 1024, // 100MB
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  60 * time.Second,
	}
}

// New creates a server that routes every request to the given backend.
func New(b backend.Backend, cfg *Config) *Server {
	return NewWithResolver(fixedResolver{b}, cfg)
}

// NewWithResolver creates a server that resolves a per-caller backend through
// the given resolver.
func NewWithResolver(resolver SpaceResolver, cfg *Config) *Server {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return &Server{
		resolver:             resolver,
		token:                cfg.Token,
		maxBody:              cfg.MaxBodyBytes,
		requireTransferClean: cfg.RequireTransferClean,
	}
}

// Handler returns the HTTP handler for the server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public endpoint (no authentication required).
	mux.HandleFunc("/api/v1/health", s.handleHealth)

	// API v1 endpoints
	mux.HandleFunc("/api/v1/objects", s.handleObjects)
	mux.HandleFunc("/api/v1/objects/", s.handleObject)
	mux.HandleFunc("/api/v1/search", s.handleSearch)
	mux.HandleFunc("/api/v1/gc", s.handleGC)
	mux.HandleFunc("/api/v1/stats", s.handleStats)
	mux.HandleFunc("/api/v1/creating", s.handleCreatingObjects)
	mux.HandleFunc("/api/v1/deleted", s.handleDeletedObjects)

	// Admission runs first as the global token gate, then space resolution
	// routes each request to the caller's own isolated store. The path guard
	// runs before the mux so a traversal segment is rejected instead of being
	// cleaned into a redirect to another object's route.
	return s.authMiddleware(s.spaceMiddleware(s.pathGuard(mux)))
}

// pathGuard rejects a request whose decoded path is not already canonical: a
// parent traversal segment, a "." segment, or a doubled slash. The mux cleans
// such a path and answers with a redirect to the cleaned route, which would let
// a filename escape its object and turns a write into a read because a client
// follows a 301 with GET; rejecting it here keeps every request inside the
// object named in its own path.
func (s *Server) pathGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, segment := range strings.Split(r.URL.Path, "/") {
			if segment == ".." {
				s.errorResponseCode(w, http.StatusBadRequest, "invalid_path",
					fmt.Sprintf("invalid path: %q contains a parent traversal segment", r.URL.Path))
				return
			}
		}
		if cleanPathPreservingSlash(r.URL.Path) != r.URL.Path {
			s.errorResponseCode(w, http.StatusBadRequest, "invalid_path",
				fmt.Sprintf("invalid path: %q is not a canonical path", r.URL.Path))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// cleanPathPreservingSlash mirrors the mux's own path cleaning, including its
// trailing-slash rule, so the guard rejects exactly the paths the mux would
// redirect instead of serving.
func cleanPathPreservingSlash(p string) string {
	if p == "" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	cleaned := path.Clean(p)
	if strings.HasSuffix(p, "/") && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned
}

// handleHealth reports server liveness. It is public and requires no token.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.successResponse(w, map[string]string{"status": "ok"})
}

// authMiddleware enforces admission and limits request body size.
//
// Admission is fail-closed: when no token is configured the server admits no
// one and rejects every data request. The health endpoint is the only public
// exception. When a token is configured, each data request must present it as
// a Bearer token. The admission token is a global gate and is unrelated to the
// x-external-user-id space selector.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The health endpoint is public and never requires authentication.
		if r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}

		// Fail-closed admission: with no token configured the server is not
		// admitting anyone. This is a deliberate default-deny, not an open mode.
		if s.token == "" {
			s.errorResponse(w, http.StatusUnauthorized, "server admission is not configured")
			return
		}

		// A token is configured: the request must present it.
		auth := r.Header.Get("Authorization")
		if auth == "" {
			s.errorResponse(w, http.StatusUnauthorized, "missing authorization header")
			return
		}
		token := strings.TrimPrefix(auth, "Bearer ")
		if token != s.token {
			s.errorResponse(w, http.StatusUnauthorized, "invalid token")
			return
		}

		// Limit request body size
		if r.ContentLength > s.maxBody {
			s.errorResponse(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}

		next.ServeHTTP(w, r)
	})
}

// spaceMiddleware resolves the caller's space from the x-external-user-id
// header and routes the request to that space's backend.
//
// The header is mandatory for every data request: a missing or invalid value is
// rejected with 400 before any store is touched. The health endpoint is public
// and space-exempt. The space selector is independent of the admission token;
// a valid token does not substitute for a space, and a space does not grant
// admission.
func (s *Server) spaceMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}

		spaceID := r.Header.Get("X-External-User-Id")
		if !backend.ValidateSpaceID(spaceID) {
			s.errorResponse(w, http.StatusBadRequest, "a valid x-external-user-id header is required")
			return
		}

		b, err := s.resolver.Resolve(spaceID)
		if err != nil {
			s.errorResponse(w, http.StatusInternalServerError, "resolve space: "+err.Error())
			return
		}

		next.ServeHTTP(w, r.WithContext(withSpaceBackend(r.Context(), b)))
	})
}

// spaceBackendKey is the context key under which the per-request space backend
// is stored.
type spaceBackendKey struct{}

// withSpaceBackend stores the resolved backend in the request context.
func withSpaceBackend(ctx context.Context, b backend.Backend) context.Context {
	return context.WithValue(ctx, spaceBackendKey{}, b)
}

// spaceBackend returns the per-request backend resolved by spaceMiddleware.
//
// Every data route passes through spaceMiddleware, which always stores a
// backend before the handler runs, so this lookup succeeds for all handlers
// that use it. The health handler does not use a backend.
func (s *Server) spaceBackend(r *http.Request) backend.Backend {
	if b, ok := r.Context().Value(spaceBackendKey{}).(backend.Backend); ok {
		return b
	}
	// Unreachable for data routes: spaceMiddleware always resolves a backend.
	// Returning nil surfaces a wiring bug as a nil-pointer error rather than
	// silently routing to the wrong store.
	return nil
}

// errorResponse writes a JSON error response with an explicit error code.
func (s *Server) errorResponse(w http.ResponseWriter, status int, message string) {
	s.errorResponseCode(w, status, http.StatusText(status), message)
}

// errorResponseCode writes a JSON error response with a stable machine-readable
// error code, matching the error response format defined in the design plan.
// Error metadata is duplicated into headers because HTTP HEAD responses never
// expose a body to clients, even when a handler writes one.
func (s *Server) errorResponseCode(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Topsailai-Error-Code", code)
	w.Header().Set("X-Topsailai-Error-Message", message)
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    code,
		"message": message,
	})
}

// errorResponseFor maps a sentinel error to its HTTP status and stable error
// code. Unrecognized errors map to 500 internal_error.
func (s *Server) errorResponseFor(w http.ResponseWriter, err error) {
	status, code := mapErrorToStatus(err)
	s.errorResponseCode(w, status, code, err.Error())
}

// mapErrorToStatus maps a sentinel error to an HTTP status code and a stable
// machine-readable error code. The mapping follows the Error Code Mapping table
// in the HTTP server design plan.
func mapErrorToStatus(err error) (int, string) {
	switch {
	case errors.Is(err, apperrors.ErrObjectNotFound):
		return http.StatusNotFound, "object_not_found"
	case errors.Is(err, apperrors.ErrObjectExists):
		return http.StatusConflict, "object_exists"
	case errors.Is(err, apperrors.ErrObjectLocked):
		return http.StatusConflict, "object_locked"
	case errors.Is(err, apperrors.ErrVersionConflict):
		return http.StatusConflict, "version_conflict"
	case errors.Is(err, apperrors.ErrObjectNotActive):
		return http.StatusConflict, "object_not_active"
	case errors.Is(err, apperrors.ErrInvalidName):
		return http.StatusBadRequest, "invalid_name"
	case errors.Is(err, apperrors.ErrInvalidPath):
		return http.StatusBadRequest, "invalid_path"
	case errors.Is(err, apperrors.ErrInvalidArgument):
		return http.StatusBadRequest, "invalid_argument"
	case errors.Is(err, apperrors.ErrInvalidTag):
		return http.StatusBadRequest, "invalid_tag"
	case errors.Is(err, apperrors.ErrMissingMarkdown):
		return http.StatusBadRequest, "missing_markdown"
	case errors.Is(err, apperrors.ErrMissingDescription):
		return http.StatusBadRequest, "missing_description"
	case errors.Is(err, apperrors.ErrTagNotFound):
		return http.StatusNotFound, "tag_not_found"
	default:
		return http.StatusInternalServerError, "internal_error"
	}
}

// successResponse writes a JSON success response.
func (s *Server) successResponse(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    0,
		"message": "success",
		"data":    data,
	})
}

// handleObjects handles GET /api/v1/objects (list) and POST /api/v1/objects (create).
func (s *Server) handleObjects(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleListObjects(w, r)
	case http.MethodPost:
		s.handleCreateObject(w, r)
	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleObject handles operations on a specific object.
func (s *Server) handleObject(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/objects/")

	// Parse object ID and action
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		s.errorResponse(w, http.StatusBadRequest, "object ID required")
		return
	}

	objectID := models.ObjectID(parts[0])

	// Handle sub-paths
	if len(parts) > 1 {
		action := parts[1]
		switch action {
		case "tags":
			s.handleTags(w, r, objectID)
		case "data":
			s.handleActualData(w, r, objectID)
		case "archive":
			s.handleArchive(w, r, objectID)
		case "transfer":
			s.handleTransferObject(w, r, objectID)
		case "transfer-check":
			s.handleTransferCheck(w, r, objectID)
		case "stat":
			s.handleStat(w, r, objectID)
		case "delete":
			s.handleDelete(w, r, objectID)
		case "restore":
			s.handleRestore(w, r, objectID)
		case "move":
			s.handleMove(w, r, objectID)
		case "files":
			if len(parts) == 3 && parts[2] == "move" {
				s.handleMoveFile(w, r, objectID)
			} else if len(parts) == 2 {
				s.handleListFiles(w, r, objectID)
			} else {
				s.errorResponse(w, http.StatusNotFound, "unknown action")
			}
		case "cleanup":
			s.handleCleanupCreating(w, r, objectID)
		default:
			s.errorResponse(w, http.StatusNotFound, "unknown action")
		}
		return
	}

	// Handle object root
	switch r.Method {
	case http.MethodGet:
		s.handleGetObject(w, r, objectID)
	case http.MethodPut:
		s.handleUpdateObject(w, r, objectID)
	case http.MethodDelete:
		s.handleSoftDelete(w, r, objectID)
	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleListObjects lists objects.
//
// The include_deleted query parameter is opt-in and defaults to false, so the
// default read path keeps returning active objects only. Without it a
// soft-deleted record is unreachable over HTTP, which makes the documented
// two-stage delete unusable on a server target: recover needs the record to be
// visible first.
func (s *Server) handleListObjects(w http.ResponseWriter, r *http.Request) {
	opts := models.ListOptions{
		Offset:         parseIntOrDefault(r.URL.Query().Get("offset"), 0),
		Limit:          parseIntOrDefault(r.URL.Query().Get("limit"), 1000),
		IncludeDeleted: parseBoolOrDefault(r.URL.Query().Get("include_deleted"), false),
	}

	if tags := r.URL.Query().Get("tags"); tags != "" {
		opts.Tags = strings.Split(tags, ",")
	}

	objects, err := s.spaceBackend(r).ListObjects(r.Context(), opts)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, objects)
}

// handleCreateObject creates a new object.
func (s *Server) handleCreateObject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		Classify    []string `json:"classify"`
		Data        []byte   `json:"data"`
		UpdatedAt   string   `json:"updated_at"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}

	opts := manager.CreateObjectOptions{
		Description: req.Description,
		Tags:        req.Tags,
		Classify:    req.Classify,
	}
	if len(req.Data) > 0 {
		opts.Data = bytes.NewReader(req.Data)
	}
	if req.UpdatedAt != "" {
		stamp, err := time.Parse(time.RFC3339Nano, req.UpdatedAt)
		if err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid updated_at: must be RFC3339")
			return
		}
		opts.UpdatedAt = &stamp
	}

	obj, err := s.spaceBackend(r).CreateObject(r.Context(), req.Name, opts)
	if err != nil {
		if errors.Is(err, apperrors.ErrObjectExists) {
			s.errorResponse(w, http.StatusConflict, err.Error())
			return
		}
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, obj)
}

// handleGetObject gets a specific object.
//
// include_deleted is opt-in and defaults to false. The CLI's "show" command
// already asks for it, so honoring it here is what makes a soft-deleted record
// inspectable and therefore recoverable on a server target.
func (s *Server) handleGetObject(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	includeDeleted := parseBoolOrDefault(r.URL.Query().Get("include_deleted"), false)
	obj, err := s.spaceBackend(r).GetObject(r.Context(), id, includeDeleted)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, obj)
}

// handleUpdateObject updates an object.
func (s *Server) handleUpdateObject(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	var req struct {
		Description string `json:"description"`
		UpdatedAt   string `json:"updated_at"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}

	opts := manager.UpdateObjectOptions{Description: &req.Description}
	if req.UpdatedAt != "" {
		stamp, err := time.Parse(time.RFC3339Nano, req.UpdatedAt)
		if err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid updated_at: must be RFC3339")
			return
		}
		opts.UpdatedAt = &stamp
	}

	obj, err := s.spaceBackend(r).UpdateObject(r.Context(), id, opts)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, obj)
}

// handleSoftDelete soft-deletes an object.
func (s *Server) handleSoftDelete(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if err := s.spaceBackend(r).DeleteObject(r.Context(), id); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, nil)
}

// handleTags handles tag operations.
func (s *Server) handleTags(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	switch r.Method {
	case http.MethodPost:
		var req struct {
			Tag string `json:"tag"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := s.spaceBackend(r).AddTag(r.Context(), id, req.Tag); err != nil {
			s.errorResponseFor(w, err)
			return
		}
		s.successResponse(w, nil)
	case http.MethodDelete:
		tag := r.URL.Query().Get("tag")
		if tag == "" {
			s.errorResponse(w, http.StatusBadRequest, "tag required")
			return
		}
		if err := s.spaceBackend(r).RemoveTag(r.Context(), id, tag); err != nil {
			s.errorResponseFor(w, err)
			return
		}
		s.successResponse(w, nil)
	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleActualData handles actual data operations.
func (s *Server) handleActualData(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.URL.Query().Get("track_read") == "false" {
		r = r.WithContext(manager.WithoutReadTracking(r.Context()))
	}
	filename := strings.TrimPrefix(r.URL.Path, "/api/v1/objects/"+string(id)+"/data/")
	if err := adapters.ValidateActualFilename(filename); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	switch r.Method {
	case http.MethodGet:
		quiet := r.URL.Query().Get("quiet") == "1"
		if !quiet {
			info, err := s.spaceBackend(r).StatActualFile(r.Context(), id, filename)
			if err != nil {
				s.errorResponseFor(w, err)
				return
			}
			if info.IsDir {
				s.errorResponseCode(w, http.StatusBadRequest, "invalid_argument", fmt.Sprintf("read %s: is a directory", filename))
				return
			}
		}
		var rc io.ReadCloser
		var err error
		if quiet {
			rc, err = backend.ReadActualFileQuiet(r.Context(), s.spaceBackend(r), id, filename)
		} else {
			rc, err = s.spaceBackend(r).ReadActualFile(r.Context(), id, filename)
		}
		if err != nil {
			s.errorResponseFor(w, err)
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.Copy(w, rc)
	case http.MethodHead:
		info, err := s.spaceBackend(r).StatActualFile(r.Context(), id, filename)
		if err != nil {
			s.errorResponseFor(w, err)
			return
		}
		w.Header().Set("X-File-Size", strconv.FormatInt(info.Size, 10))
		w.Header().Set("X-Is-Dir", strconv.FormatBool(info.IsDir))
	case http.MethodPut:
		seekValue := r.URL.Query().Get("seek")
		appendMode := parseBoolOrDefault(r.URL.Query().Get("append"), false)
		if seekValue != "" && appendMode {
			s.errorResponse(w, http.StatusBadRequest, "seek and append are mutually exclusive")
			return
		}
		var writeErr error
		spaceBackend := s.spaceBackend(r)
		if appendMode {
			writeErr = spaceBackend.AppendActualFile(r.Context(), id, filename, r.Body)
		} else if seekValue != "" {
			seek, parseErr := strconv.ParseInt(seekValue, 10, 64)
			if parseErr != nil {
				s.errorResponse(w, http.StatusBadRequest, "invalid seek")
				return
			}
			insert := parseBoolOrDefault(r.URL.Query().Get("insert"), false)
			writeErr = spaceBackend.WriteActualFileAt(r.Context(), id, filename, r.Body, seek, insert)
		} else {
			overwrite := parseBoolOrDefault(r.URL.Query().Get("overwrite"), false)
			writer, ok := spaceBackend.(backend.OverwriteBackend)
			if !ok {
				s.errorResponse(w, http.StatusNotImplemented, "backend does not support safe whole-file writes")
				return
			}
			writeErr = writer.WriteActualFileWithOverwrite(r.Context(), id, filename, r.Body, overwrite)
		}
		if writeErr != nil {
			s.errorResponseFor(w, writeErr)
			return
		}
		s.successResponse(w, nil)
	case http.MethodDelete:
		recursive := parseBoolOrDefault(r.URL.Query().Get("recursive"), false)
		deleter, ok := s.spaceBackend(r).(backend.PathDeletionBackend)
		if !ok {
			s.errorResponse(w, http.StatusNotImplemented, "backend does not support folder deletion")
			return
		}
		if err := deleter.DeleteActualPath(r.Context(), id, filename, recursive); err != nil {
			s.errorResponseFor(w, err)
			return
		}
		s.successResponse(w, nil)
	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleArchive handles archive operations.
func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.URL.Query().Get("track_read") == "false" {
		r = r.WithContext(manager.WithoutReadTracking(r.Context()))
	}
	switch r.Method {
	case http.MethodGet:
		rc, err := s.spaceBackend(r).ReadActualArchive(r.Context(), id)
		if err != nil {
			s.errorResponseFor(w, err)
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", "application/x-tar")
		io.Copy(w, rc)
	case http.MethodPut:
		if err := s.spaceBackend(r).UpdateActualData(r.Context(), id, r.Body); err != nil {
			s.errorResponseFor(w, err)
			return
		}
		s.successResponse(w, nil)
	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleTransferCheck verifies that the dedicated server-space repository is
// completely clean before a client uploads a replacement archive.
func (s *Server) handleTransferCheck(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	b := s.spaceBackend(r)
	if s.requireTransferClean {
		if err := gitstore.RequireClean(r.Context(), b.Root()); err != nil {
			s.errorResponse(w, http.StatusConflict, err.Error())
			return
		}
	}
	s.successResponse(w, nil)
}

// handleTransferObject publishes one complete object version: the payload
// archive, the description, and the whole tag set, under one object custody and
// one version precondition.
//
// The body is JSON and carries the archive as base64, the same encoding the
// create endpoint uses for its data field. A transfer is one request because
// three separate requests would let two concurrent transfers interleave one
// writer's payload with another writer's description or tags.
func (s *Server) handleTransferObject(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.requireTransferClean {
		if err := gitstore.RequireClean(r.Context(), s.spaceBackend(r).Root()); err != nil {
			s.errorResponse(w, http.StatusConflict, err.Error())
			return
		}
	}
	var req struct {
		ExpectedUpdatedAt string   `json:"expected_updated_at"`
		UpdatedAt         string   `json:"updated_at"`
		Description       string   `json:"description"`
		Tags              []string `json:"tags"`
		Archive           []byte   `json:"archive"`
		AllowDestructive  bool     `json:"allow_destructive"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(req.Archive) == 0 {
		s.errorResponse(w, http.StatusBadRequest, "archive required")
		return
	}

	opts := manager.TransferObjectOptions{
		Description:      req.Description,
		Tags:             req.Tags,
		Data:             bytes.NewReader(req.Archive),
		AllowDestructive: req.AllowDestructive,
	}
	if req.ExpectedUpdatedAt != "" {
		stamp, err := time.Parse(time.RFC3339Nano, req.ExpectedUpdatedAt)
		if err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid expected_updated_at: must be RFC3339")
			return
		}
		opts.ExpectedUpdatedAt = &stamp
	}
	if req.UpdatedAt != "" {
		stamp, err := time.Parse(time.RFC3339Nano, req.UpdatedAt)
		if err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid updated_at: must be RFC3339")
			return
		}
		opts.UpdatedAt = &stamp
	}

	obj, err := s.spaceBackend(r).TransferObject(r.Context(), id, opts)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}
	s.successResponse(w, obj)
}

// handleStat handles stat operations.
func (s *Server) handleStat(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	stat, err := s.spaceBackend(r).GetObjectStat(r.Context(), id)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, stat)
}

// handleMoveFile moves one payload file inside an object as one server-side
// mutation. Validation and the object lock are owned by the manager and adapter.
func (s *Server) handleMoveFile(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Source      string `json:"source"`
		Destination string `json:"destination"`
		Overwrite   bool   `json:"overwrite"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.spaceBackend(r).MoveActualFile(r.Context(), id, req.Source, req.Destination, req.Overwrite); err != nil {
		s.errorResponseFor(w, err)
		return
	}
	s.successResponse(w, nil)
}

// handleListFiles lists the payload file names of an object. It backs the
// remote implementation of Backend.ListActualFiles, which the "show" command
// uses to render the folder structure.
func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.URL.Query().Get("track_read") == "false" {
		r = r.WithContext(manager.WithoutReadTracking(r.Context()))
	}
	if r.Method != http.MethodGet {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var files []string
	var err error
	if r.URL.Query().Get("quiet") == "1" {
		files, err = backend.ListActualFilesQuiet(r.Context(), s.spaceBackend(r), id)
	} else {
		files, err = s.spaceBackend(r).ListActualFiles(r.Context(), id)
	}
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, files)
}

// handleCleanupCreating removes a creating object and its partial payload. It
// backs the remote implementation of Backend.CleanupCreatingObject, which the
// "gc --status creating" command uses.
func (s *Server) handleCleanupCreating(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	if err := s.spaceBackend(r).CleanupCreatingObject(r.Context(), id); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, nil)
}

// handleDelete handles delete operations.
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	if err := s.spaceBackend(r).DeleteObject(r.Context(), id); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, nil)
}

// handleRestore handles restore operations. A request without a body restores
// the object from its existing payload; a request body is an archive that
// replaces the payload. An empty body must be passed as nil, because the
// manager treats a non-nil reader as a payload to write.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	var body io.Reader
	if r.Body != nil {
		reader := bufio.NewReader(r.Body)
		if _, err := reader.Peek(1); err == nil {
			body = reader
		} else if !errors.Is(err, io.EOF) {
			s.errorResponse(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	if err := s.spaceBackend(r).RestoreObject(r.Context(), id, body); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, nil)
}

// handleMove handles move operations.
func (s *Server) handleMove(w http.ResponseWriter, r *http.Request, id models.ObjectID) {
	var req struct {
		Classify []string `json:"classify"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := s.spaceBackend(r).MoveObject(r.Context(), id, req.Classify); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, nil)
}

// handleSearch handles search operations.
//
// include_deleted is opt-in and defaults to false, matching the list endpoint.
// The CLI's "search --include-deleted" flag is documented, so the server must
// honor it or the flag is silently false on a server target.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		s.errorResponse(w, http.StatusBadRequest, "query required")
		return
	}

	terms := strings.Split(query, "|")
	opts := models.ListOptions{
		Offset:         parseIntOrDefault(r.URL.Query().Get("offset"), 0),
		Limit:          parseIntOrDefault(r.URL.Query().Get("limit"), 1000),
		IncludeDeleted: parseBoolOrDefault(r.URL.Query().Get("include_deleted"), false),
	}

	objects, err := s.spaceBackend(r).SearchObjects(r.Context(), terms, opts)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, objects)
}

// handleGC handles GC operations.
//
// The endpoint takes no request body. A caller that sends one, such as
// {"status":"ceased"}, is rejected instead of silently receiving the default
// sweep, because a status filter is a client-side concern: the CLI enumerates
// candidates and calls the per-object endpoints. Ignoring the body would let a
// caller believe it selected a status while the server swept everything.
func (s *Server) handleGC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	if r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1))
		if err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if len(body) > 0 {
			s.errorResponse(w, http.StatusBadRequest,
				"gc takes no request body; use ?force=true to ignore the retention window")
			return
		}
	}

	force := r.URL.Query().Get("force") == "true"
	if err := s.spaceBackend(r).GCObjects(r.Context(), force); err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, nil)
}

// handleCreatingObjects lists objects whose creation was interrupted. It backs
// the remote implementation of Backend.ListCreatingObjects, which the
// "gc --status creating" command uses to find cleanup candidates.
func (s *Server) handleCreatingObjects(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	objects, err := s.spaceBackend(r).ListCreatingObjects(r.Context())
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, objects)
}

// handleDeletedObjects lists objects in the "deleted" state. It backs the
// remote implementation of Backend.ListDeletedObjects, which the
// "gc --status deleted" command uses to find finalization candidates.
//
// A dedicated endpoint is used instead of a client-side filter over the list
// endpoint because the list endpoint paginates with a default limit of 1000.
// Filtering a truncated page would silently miss deleted records on a large
// store, which is the same silent-leak class this endpoint exists to fix.
func (s *Server) handleDeletedObjects(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	objects, err := s.spaceBackend(r).ListDeletedObjects(r.Context())
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, objects)
}

// handleStats handles stats operations.
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	by := r.URL.Query().Get("by")
	if by == "" {
		by = "read"
	}

	order := r.URL.Query().Get("order")
	if order == "" {
		order = "desc"
	}

	limit := parseIntOrDefault(r.URL.Query().Get("limit"), 10)

	opts := manager.TopStatsOptions{
		By:    by,
		Order: order,
		Limit: limit,
	}

	stats, err := s.spaceBackend(r).TopObjectStats(r.Context(), opts)
	if err != nil {
		s.errorResponseFor(w, err)
		return
	}

	s.successResponse(w, stats)
}

// parseIntOrDefault parses an integer or returns a default value.
func parseIntOrDefault(s string, def int) int {
	if s == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return def
	}
	return n
}

// parseBoolOrDefault parses a boolean query parameter or returns a default
// value. It accepts the same spellings as the configuration loader so a caller
// does not have to remember a second dialect: 1, true, yes, and on are true,
// compared case-insensitively after trimming. Every other value, including an
// empty or misspelled one, yields the default. A misspelled value therefore
// selects the default rather than silently inverting the caller's intent.
func parseBoolOrDefault(s string, def bool) bool {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	switch trimmed {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}
