// Package backend provides the HTTP client backend implementation.
package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
}

// NewHTTPBackend creates a new HTTPBackend for the given server URL. The userID
// is sent as the x-external-user-id header on every request and selects the
// caller's space on the server; an empty userID sends no space header.
func NewHTTPBackend(baseURL, token, userID string) Backend {
	return &HTTPBackend{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		token:   token,
		userID:  userID,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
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
		var errResp struct {
			Code    json.RawMessage `json:"code"`
			Message string          `json:"message"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&errResp); err != nil {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
		}
		return mapHTTPError(resp.StatusCode, decodeErrorCode(errResp.Code), errResp.Message)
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

// mapHTTPError converts an HTTP status and server error code into the matching
// sentinel error so callers can inspect the cause with errors.Is.
func mapHTTPError(status int, code, message string) error {
	switch status {
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, message)
	case http.StatusConflict:
		switch code {
		case "object_exists":
			return fmt.Errorf("%w: %s", apperrors.ErrObjectExists, message)
		case "object_locked":
			return fmt.Errorf("%w: %s", apperrors.ErrObjectLocked, message)
		case "object_not_active":
			return fmt.Errorf("%w: %s", apperrors.ErrObjectNotActive, message)
		}
		return fmt.Errorf("HTTP %d %s: %s", status, code, message)
	case http.StatusBadRequest:
		switch code {
		case "invalid_name":
			return fmt.Errorf("%w: %s", apperrors.ErrInvalidName, message)
		case "invalid_tag":
			return fmt.Errorf("%w: %s", apperrors.ErrInvalidTag, message)
		case "missing_markdown":
			return fmt.Errorf("%w: %s", apperrors.ErrMissingMarkdown, message)
		case "missing_description":
			return fmt.Errorf("%w: %s", apperrors.ErrMissingDescription, message)
		}
		return fmt.Errorf("HTTP %d %s: %s", status, code, message)
	}
	return fmt.Errorf("HTTP %d %s: %s", status, code, message)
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

func (b *HTTPBackend) ReadActualFile(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	path := fmt.Sprintf("/api/v1/objects/%s/data/%s", id, filename)
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	return resp.Body, nil
}

func (b *HTTPBackend) WriteActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	path := fmt.Sprintf("/api/v1/objects/%s/data/%s", id, filename)
	resp, err := b.doRequest(ctx, http.MethodPut, path, r)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

func (b *HTTPBackend) AppendActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	// For append, we read the existing content and write it back with the new content appended
	// This is a simplified implementation; a proper implementation would use a dedicated append endpoint
	existing, err := b.ReadActualFile(ctx, id, filename)
	if err != nil {
		// File doesn't exist, just write
		return b.WriteActualFile(ctx, id, filename, r)
	}
	defer existing.Close()

	existingBytes, err := io.ReadAll(existing)
	if err != nil {
		return err
	}

	newBytes, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	combined := append(existingBytes, newBytes...)
	return b.WriteActualFile(ctx, id, filename, bytes.NewReader(combined))
}

func (b *HTTPBackend) WriteActualFileAt(ctx context.Context, id models.ObjectID, filename string, r io.Reader, seek int64, insert bool) error {
	// For seek writes, we read the existing content, modify it, and write it back
	existing, err := b.ReadActualFile(ctx, id, filename)
	if err != nil && !insert {
		// File doesn't exist and not inserting, just write
		return b.WriteActualFile(ctx, id, filename, r)
	}

	var existingBytes []byte
	if err == nil {
		existingBytes, err = io.ReadAll(existing)
		existing.Close()
		if err != nil {
			return err
		}
	}

	newBytes, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	var result []byte
	if insert {
		// Insert at seek position
		seek = int64(len(existingBytes)) - 1 - seek // Convert from end if negative
		if seek < 0 {
			seek = 0
		}
		if seek > int64(len(existingBytes)) {
			seek = int64(len(existingBytes))
		}
		result = append(existingBytes[:seek], newBytes...)
		result = append(result, existingBytes[seek:]...)
	} else {
		// Overwrite at seek position
		seek = int64(len(existingBytes)) - 1 - seek // Convert from end if negative
		if seek < 0 {
			seek = 0
		}
		if seek > int64(len(existingBytes)) {
			seek = int64(len(existingBytes))
		}
		end := seek + int64(len(newBytes))
		if end > int64(len(existingBytes)) {
			end = int64(len(existingBytes))
		}
		result = append(result, existingBytes[:seek]...)
		result = append(result, newBytes...)
		if end < int64(len(existingBytes)) {
			result = append(result, existingBytes[end:]...)
		}
	}

	return b.WriteActualFile(ctx, id, filename, bytes.NewReader(result))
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
	resp, err := b.doRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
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
	path := fmt.Sprintf("/api/v1/objects/%s/data/%s", id, filename)
	resp, err := b.doRequest(ctx, http.MethodHead, path, nil)
	if err != nil {
		return adapters.FileInfo{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return adapters.FileInfo{}, mapHTTPError(resp.StatusCode, "", resp.Status)
	}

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
	path := fmt.Sprintf("/api/v1/objects/%s/data/%s", id, filename)
	resp, err := b.doRequest(ctx, http.MethodDelete, path, nil)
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
	// Return a minimal config for remote mode
	return &config.Config{}
}

func (b *HTTPBackend) Close() error {
	b.httpClient.CloseIdleConnections()
	return nil
}
