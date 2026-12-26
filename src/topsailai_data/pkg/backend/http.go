// Package backend provides the HTTP client backend implementation.
package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/config"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// HTTPBackend implements Backend by making HTTP requests to a remote server.
type HTTPBackend struct {
	baseURL    string
	token      string
	userID     string
	httpClient *http.Client
	config     *config.Config
}

// NewHTTPBackend creates a new HTTPBackend for the given server URL. The userID
// is sent as the x-external-user-id header on every request and selects the
// caller's space on the server; an empty userID sends no space header.
func NewHTTPBackend(baseURL, token, userID string) Backend {
	return NewHTTPBackendWithConfig(baseURL, token, userID, nil)
}

// NewHTTPBackendWithConfig creates a remote backend carrying the client-side
// boundary configuration used by CLI-only behavior such as file truncation.
func NewHTTPBackendWithConfig(baseURL, token, userID string, clientConfig *config.Config) Backend {
	var cfg *config.Config
	if clientConfig != nil {
		copy := *clientConfig
		copy.FileNoTruncateExtensions = append([]string(nil), clientConfig.FileNoTruncateExtensions...)
		cfg = &copy
	}
	timeout := config.DefaultHTTPTimeout
	if cfg != nil && cfg.HTTPTimeout > 0 {
		timeout = cfg.HTTPTimeout
	}
	return &HTTPBackend{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		token:   token,
		userID:  userID,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		config: cfg,
	}
}

// doRequest performs an HTTP request and returns the response.
func (b *HTTPBackend) doRequest(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	url := b.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}

	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if b.userID != "" {
		req.Header.Set("X-External-User-Id", b.userID)
	}

	return b.httpClient.Do(req)
}

// decodeResponse decodes a JSON response into the given target.
//
// The server reports a string error code such as "object_not_found" alongside
// the HTTP status, so the code field is decoded as raw JSON to tolerate both
// the string form used by errors and the numeric zero used by successes.
func (b *HTTPBackend) decodeResponse(resp *http.Response, target interface{}) error {
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return decodeHTTPError(resp)
	}

	var wrapper struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
		return err
	}

	if code := decodeErrorCode(wrapper.Code); code != "" && code != "0" {
		return fmt.Errorf("API error %s: %s", code, wrapper.Message)
	}

	if target != nil && len(wrapper.Data) > 0 {
		return json.Unmarshal(wrapper.Data, target)
	}
	return nil
}

// decodeErrorCode normalizes a raw JSON code field to its string form. A
// numeric code is rendered as its decimal text so "0" still means success.
func decodeErrorCode(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString
	}
	var asNumber json.Number
	if err := json.Unmarshal(raw, &asNumber); err == nil {
		return asNumber.String()
	}
	return ""
}

// transportedError preserves the server's exact message while retaining a
// sentinel cause for errors.Is checks.
type transportedError struct {
	message string
	cause   error
}

func (e *transportedError) Error() string { return e.message }
func (e *transportedError) Unwrap() error { return e.cause }

// decodeHTTPError converts a non-success response into the server's detailed
// error. Raw-file endpoints use it too, so authentication and file errors do
// not degrade to an HTTP status line. HEAD responses carry the same metadata in
// headers because HTTP omits their response bodies.
func decodeHTTPError(resp *http.Response) error {
	defer resp.Body.Close()
	var errResp struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&errResp); err == nil {
		return mapHTTPError(resp.StatusCode, decodeErrorCode(errResp.Code), errResp.Message)
	}
	code := resp.Header.Get("X-Topsailai-Error-Code")
	message := resp.Header.Get("X-Topsailai-Error-Message")
	if message == "" {
		message = resp.Status
	}
	return mapHTTPError(resp.StatusCode, code, message)
}

// mapHTTPError preserves the server message and attaches a matching sentinel
// error when the status or machine-readable code identifies one.
func mapHTTPError(status int, code, message string) error {
	if message == "" {
		message = http.StatusText(status)
	}
	var cause error
	switch code {
	case "object_not_found":
		cause = apperrors.ErrObjectNotFound
	case "object_exists":
		cause = apperrors.ErrObjectExists
	case "object_locked":
		cause = apperrors.ErrObjectLocked
	case "version_conflict":
		cause = apperrors.ErrVersionConflict
	case "object_not_active":
		cause = apperrors.ErrObjectNotActive
	case "invalid_name":
		cause = apperrors.ErrInvalidName
	case "invalid_path":
		cause = apperrors.ErrInvalidPath
	case "invalid_argument":
		cause = apperrors.ErrInvalidArgument
	case "invalid_tag":
		cause = apperrors.ErrInvalidTag
	case "missing_markdown":
		cause = apperrors.ErrMissingMarkdown
	case "missing_description":
		cause = apperrors.ErrMissingDescription
	case "tag_not_found":
		cause = apperrors.ErrTagNotFound
	}
	if cause == nil && status == http.StatusNotFound {
		cause = apperrors.ErrObjectNotFound
	}
	if cause == nil {
		return fmt.Errorf("%s", message)
	}
	return &transportedError{message: message, cause: cause}
}

// Metadata operations

func (b *HTTPBackend) CreateObject(ctx context.Context, name string, opts manager.CreateObjectOptions) (*models.Object, error) {
	// Read the data into memory for JSON encoding
	var dataBytes []byte
	if opts.Data != nil {
		var err error
		dataBytes, err = io.ReadAll(opts.Data)
		if err != nil {
			return nil, err
		}
	}

	reqBody := map[string]interface{}{
		"name":        name,
		"description": opts.Description,
		"tags":        opts.Tags,
		"classify":    opts.Classify,
		"data":        dataBytes,
	}
	if opts.UpdatedAt != nil {
		reqBody["updated_at"] = opts.UpdatedAt.Format(time.RFC3339Nano)
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	resp, err := b.doRequest(ctx, http.MethodPost, "/api/v1/objects", bytes.NewReader(jsonData))
	if err != nil {
		return nil, err
	}

	var obj models.Object
	if err := b.decodeResponse(resp, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

func (b *HTTPBackend) GetObject(ctx context.Context, id models.ObjectID, includeDeleted bool) (*models.Object, error) {
	path := fmt.Sprintf("/api/v1/objects/%s", id)
	if includeDeleted {
		path += "?include_deleted=true"
	}

	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var obj models.Object
	if err := b.decodeResponse(resp, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

func (b *HTTPBackend) UpdateObject(ctx context.Context, id models.ObjectID, opts manager.UpdateObjectOptions) (*models.Object, error) {
	reqBody := map[string]interface{}{}
	if opts.Description != nil {
		reqBody["description"] = *opts.Description
	}
	if opts.UpdatedAt != nil {
		reqBody["updated_at"] = opts.UpdatedAt.Format(time.RFC3339Nano)
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	resp, err := b.doRequest(ctx, http.MethodPut, "/api/v1/objects/"+string(id), bytes.NewReader(jsonData))
	if err != nil {
		return nil, err
	}

	var obj models.Object
	if err := b.decodeResponse(resp, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

// TransferObject publishes one complete object version on the server: the
// payload archive, the description, and the whole tag set, under one object
// custody and one version precondition. The archive travels base64-encoded in
// the JSON body, the same encoding the create endpoint uses.
func (b *HTTPBackend) TransferObject(ctx context.Context, id models.ObjectID, opts manager.TransferObjectOptions) (*models.Object, error) {
	if opts.Data == nil {
		return nil, fmt.Errorf("%w: transfer requires a payload archive", apperrors.ErrInvalidArgument)
	}
	archive, err := io.ReadAll(opts.Data)
	if err != nil {
		return nil, err
	}

	reqBody := map[string]interface{}{
		"description":       opts.Description,
		"tags":              opts.Tags,
		"archive":           archive,
		"allow_destructive": opts.AllowDestructive,
	}
	if opts.ExpectedUpdatedAt != nil {
		reqBody["expected_updated_at"] = opts.ExpectedUpdatedAt.Format(time.RFC3339Nano)
	}
	if opts.UpdatedAt != nil {
		reqBody["updated_at"] = opts.UpdatedAt.Format(time.RFC3339Nano)
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	resp, err := b.doRequest(ctx, http.MethodPost, "/api/v1/objects/"+string(id)+"/transfer", bytes.NewReader(jsonData))
	if err != nil {
		return nil, err
	}

	var obj models.Object
	if err := b.decodeResponse(resp, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

func (b *HTTPBackend) ListObjects(ctx context.Context, opts models.ListOptions) ([]*models.Object, error) {
	path := "/api/v1/objects?"
	if opts.Offset > 0 {
		path += fmt.Sprintf("offset=%d&", opts.Offset)
	}
	if opts.Limit > 0 {
		path += fmt.Sprintf("limit=%d&", opts.Limit)
	}
	if len(opts.Tags) > 0 {
		path += fmt.Sprintf("tags=%s&", strings.Join(opts.Tags, ","))
	}
	// The server defaults include_deleted to false, so the flag must be sent
	// explicitly or "list --include-deleted" would silently return active
	// objects only on a server target.
	if opts.IncludeDeleted {
		path += "include_deleted=true&"
	}

	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var objects []*models.Object
	if err := b.decodeResponse(resp, &objects); err != nil {
		return nil, err
	}
	return objects, nil
}

func (b *HTTPBackend) SearchObjects(ctx context.Context, terms []string, opts models.ListOptions) ([]*models.Object, error) {
	query := strings.Join(terms, "|")
	path := fmt.Sprintf("/api/v1/search?q=%s", query)
	if opts.Offset > 0 {
		path += fmt.Sprintf("&offset=%d", opts.Offset)
	}
	if opts.Limit > 0 {
		path += fmt.Sprintf("&limit=%d", opts.Limit)
	}
	// Same reason as ListObjects: the server default is active-only.
	if opts.IncludeDeleted {
		path += "&include_deleted=true"
	}

	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var objects []*models.Object
	if err := b.decodeResponse(resp, &objects); err != nil {
		return nil, err
	}
	return objects, nil
}

// Lifecycle operations

func (b *HTTPBackend) DeleteObject(ctx context.Context, id models.ObjectID) error {
	resp, err := b.doRequest(ctx, http.MethodDelete, "/api/v1/objects/"+string(id), nil)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) RestoreObject(ctx context.Context, id models.ObjectID, r io.Reader) error {
	resp, err := b.doRequest(ctx, http.MethodPost, "/api/v1/objects/"+string(id)+"/restore", r)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) MoveObject(ctx context.Context, id models.ObjectID, classify []string) error {
	reqBody := map[string]interface{}{
		"classify": classify,
	}
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}

	resp, err := b.doRequest(ctx, http.MethodPost, "/api/v1/objects/"+string(id)+"/move", bytes.NewReader(jsonData))
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

// Tag operations

func (b *HTTPBackend) AddTag(ctx context.Context, id models.ObjectID, tag string) error {
	reqBody := map[string]interface{}{
		"tag": tag,
	}
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}

	resp, err := b.doRequest(ctx, http.MethodPost, "/api/v1/objects/"+string(id)+"/tags", bytes.NewReader(jsonData))
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) RemoveTag(ctx context.Context, id models.ObjectID, tag string) error {
	path := fmt.Sprintf("/api/v1/objects/%s/tags?tag=%s", id, tag)
	resp, err := b.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

// Actual data operations

// actualDataPath builds the request path for one payload file. The filename is
// validated, cleaned and each segment is escaped, so a name containing '#', '?',
// '%' or a traversal segment is sent literally and can never address another
// object. Cleaning here keeps the request path identical to the one the local
// adapter resolves, so "./x.txt" and "a//b.enc" address the same file on both
// targets instead of making the server redirect a write into a read.
func actualDataPath(id models.ObjectID, filename string) (string, error) {
	if err := adapters.ValidateActualFilename(filename); err != nil {
		return "", err
	}
	clean := filepath.ToSlash(filepath.Clean(filename))
	segments := strings.Split(clean, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return fmt.Sprintf("/api/v1/objects/%s/data/%s", id, strings.Join(segments, "/")), nil
}

func (b *HTTPBackend) ReadActualFile(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return nil, err
	}
	if manager.ReadTrackingDisabled(ctx) {
		path += "?track_read=false"
	}
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, decodeHTTPError(resp)
	}

	return resp.Body, nil
}

func (b *HTTPBackend) WriteActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return b.WriteActualFileWithOverwrite(ctx, id, filename, r, true)
}

func (b *HTTPBackend) WriteActualFileWithOverwrite(ctx context.Context, id models.ObjectID, filename string, r io.Reader, overwrite bool) error {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return err
	}
	if overwrite {
		path += "?overwrite=true"
	}
	resp, err := b.doRequest(ctx, http.MethodPut, path, r)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) AppendActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return err
	}
	resp, err := b.doRequest(ctx, http.MethodPut, path+"?append=true", r)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) WriteActualFileAt(ctx context.Context, id models.ObjectID, filename string, r io.Reader, seek int64, insert bool) error {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return err
	}
	path += "?seek=" + url.QueryEscape(strconv.FormatInt(seek, 10))
	if insert {
		path += "&insert=true"
	}
	resp, err := b.doRequest(ctx, http.MethodPut, path, r)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) EditActualFile(ctx context.Context, id models.ObjectID, filename string, planner manager.FileEditPlanner) error {
	// Read existing content
	existing, err := b.ReadActualFile(ctx, id, filename)
	var existingBytes []byte
	exists := err == nil
	if exists {
		existingBytes, err = io.ReadAll(existing)
		existing.Close()
		if err != nil {
			return err
		}
	}

	// Apply the planner
	edit, err := planner(bytes.NewReader(existingBytes), exists)
	if err != nil {
		return err
	}

	// Apply the edit to the existing content
	var result []byte
	start := edit.Start
	end := edit.End

	if start < 0 {
		start = 0
	}
	if start > int64(len(existingBytes)) {
		start = int64(len(existingBytes))
	}
	if end < start {
		end = start
	}
	if end > int64(len(existingBytes)) {
		end = int64(len(existingBytes))
	}

	result = append(result, existingBytes[:start]...)
	result = append(result, edit.Replacement...)
	if end < int64(len(existingBytes)) {
		result = append(result, existingBytes[end:]...)
	}

	return b.WriteActualFile(ctx, id, filename, bytes.NewReader(result))
}

func (b *HTTPBackend) UpdateActualFile(ctx context.Context, id models.ObjectID, filename string, fn func(existing []byte, exists bool) ([]byte, error)) error {
	// Read existing content
	existing, err := b.ReadActualFile(ctx, id, filename)
	var existingBytes []byte
	if err == nil {
		existingBytes, err = io.ReadAll(existing)
		existing.Close()
		if err != nil {
			return err
		}
	}

	newBytes, err := fn(existingBytes, err == nil)
	if err != nil {
		return err
	}

	return b.WriteActualFile(ctx, id, filename, bytes.NewReader(newBytes))
}

func (b *HTTPBackend) ReadActualArchive(ctx context.Context, id models.ObjectID) (io.ReadCloser, error) {
	path := fmt.Sprintf("/api/v1/objects/%s/archive", id)
	if manager.ReadTrackingDisabled(ctx) {
		path += "?track_read=false"
	}
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, decodeHTTPError(resp)
	}

	return resp.Body, nil
}

func (b *HTTPBackend) UpdateActualData(ctx context.Context, id models.ObjectID, r io.Reader) error {
	path := fmt.Sprintf("/api/v1/objects/%s/archive", id)
	resp, err := b.doRequest(ctx, http.MethodPut, path, r)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) StatActualFile(ctx context.Context, id models.ObjectID, filename string) (adapters.FileInfo, error) {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return adapters.FileInfo{}, err
	}
	resp, err := b.doRequest(ctx, http.MethodHead, path, nil)
	if err != nil {
		return adapters.FileInfo{}, err
	}

	if resp.StatusCode != http.StatusOK {
		return adapters.FileInfo{}, decodeHTTPError(resp)
	}
	defer resp.Body.Close()

	info := adapters.FileInfo{}
	if size := resp.Header.Get("X-File-Size"); size != "" {
		if parsed, err := strconv.ParseInt(size, 10, 64); err == nil {
			info.Size = parsed
		}
	}
	info.IsDir = resp.Header.Get("X-Is-Dir") == "true"
	return info, nil
}

func (b *HTTPBackend) ListActualFiles(ctx context.Context, id models.ObjectID) ([]string, error) {
	path := fmt.Sprintf("/api/v1/objects/%s/files", id)
	if manager.ReadTrackingDisabled(ctx) {
		path += "?track_read=false"
	}
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var files []string
	if err := b.decodeResponse(resp, &files); err != nil {
		return nil, err
	}
	return files, nil
}

func (b *HTTPBackend) DeleteActualFile(ctx context.Context, id models.ObjectID, filename string) error {
	return b.DeleteActualPath(ctx, id, filename, false)
}

func (b *HTTPBackend) DeleteActualPath(ctx context.Context, id models.ObjectID, filename string, recursive bool) error {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return err
	}
	if recursive {
		path += "?recursive=true"
	}
	resp, err := b.doRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) MoveActualFile(ctx context.Context, id models.ObjectID, source string, destination string, overwrite bool) error {
	requestBody, err := json.Marshal(map[string]interface{}{
		"source":      source,
		"destination": destination,
		"overwrite":   overwrite,
	})
	if err != nil {
		return err
	}
	path := fmt.Sprintf("/api/v1/objects/%s/files/move", url.PathEscape(string(id)))
	resp, err := b.doRequest(ctx, http.MethodPost, path, bytes.NewReader(requestBody))
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

// Statistics

func (b *HTTPBackend) GetObjectStat(ctx context.Context, id models.ObjectID) (*models.ObjectStat, error) {
	path := fmt.Sprintf("/api/v1/objects/%s/stat", id)
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var stat models.ObjectStat
	if err := b.decodeResponse(resp, &stat); err != nil {
		return nil, err
	}
	return &stat, nil
}

func (b *HTTPBackend) TopObjectStats(ctx context.Context, opts manager.TopStatsOptions) ([]*manager.ObjectStatEntry, error) {
	path := fmt.Sprintf("/api/v1/stats?by=%s&order=%s&limit=%d", opts.By, opts.Order, opts.Limit)
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var stats []*manager.ObjectStatEntry
	if err := b.decodeResponse(resp, &stats); err != nil {
		return nil, err
	}
	return stats, nil
}

// GC

func (b *HTTPBackend) GCObjects(ctx context.Context, force bool) error {
	path := "/api/v1/gc"
	if force {
		path += "?force=true"
	}
	resp, err := b.doRequest(ctx, http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

// GC and lifecycle enumeration

func (b *HTTPBackend) ListCreatingObjects(ctx context.Context) ([]*models.Object, error) {
	path := "/api/v1/creating"
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	var objects []*models.Object
	if err := b.decodeResponse(resp, &objects); err != nil {
		return nil, err
	}
	return objects, nil
}

// ListDeletedObjects returns objects in the "deleted" state.
//
// It calls a dedicated endpoint rather than filtering a list response, because
// the list endpoint paginates with a default limit of 1000 and a client-side
// filter over one truncated page would silently miss deleted records. A missed
// record is a payload that can never be collected, which is exactly the leak
// this method exists to close.
func (b *HTTPBackend) ListDeletedObjects(ctx context.Context) ([]*models.Object, error) {
	resp, err := b.doRequest(ctx, http.MethodGet, "/api/v1/deleted", nil)
	if err != nil {
		return nil, err
	}

	var objects []*models.Object
	if err := b.decodeResponse(resp, &objects); err != nil {
		return nil, err
	}
	return objects, nil
}

func (b *HTTPBackend) ListCeasedObjects(ctx context.Context) ([]*models.Object, error) {
	// For now, return empty; proper implementation would need an endpoint
	return []*models.Object{}, nil
}

func (b *HTTPBackend) CleanupCreatingObject(ctx context.Context, id models.ObjectID) error {
	path := fmt.Sprintf("/api/v1/objects/%s/cleanup", id)
	resp, err := b.doRequest(ctx, http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) Root() string {
	// Remote backend has no local root
	return ""
}

// Configuration

func (b *HTTPBackend) Config() *config.Config {
	if b.config != nil {
		return b.config
	}
	return &config.Config{}
}

func (b *HTTPBackend) Close() error {
	b.httpClient.CloseIdleConnections()
	return nil
}
