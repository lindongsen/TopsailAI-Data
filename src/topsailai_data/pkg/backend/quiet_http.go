package backend

import (
	"context"
	"io"
	"net/http"

	"github.com/topsailai/topsailai_data/pkg/models"
)

// Quiet payload reads for the HTTP backend. The same endpoints answer a
// "quiet=1" request without recording a read on the server, so an inspection
// command leaves the remote object's read counter untouched as well.

// ListActualFilesQuiet lists payload files without recording a remote read.
func (b *HTTPBackend) ListActualFilesQuiet(ctx context.Context, id models.ObjectID) ([]string, error) {
	path := "/api/v1/objects/" + string(id) + "/files?quiet=1"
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

// ReadActualFileQuiet reads one payload file without recording a remote read.
func (b *HTTPBackend) ReadActualFileQuiet(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	path, err := actualDataPath(id, filename)
	if err != nil {
		return nil, err
	}
	resp, err := b.doRequest(ctx, http.MethodGet, path+"?quiet=1", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, decodeHTTPError(resp)
	}
	return resp.Body, nil
}
