package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"

	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// TransferGuardBackend checks the Git cleanliness required before a backend is
// used as a whole-object transfer destination.
type TransferGuardBackend interface {
	RequireTransferClean(ctx context.Context, id models.ObjectID) error
}

// RequireTransferClean asks the remote server to check its transfer boundary.
// A server with Git auditing disabled answers successfully without a Git check.
func (b *HTTPBackend) RequireTransferClean(ctx context.Context, id models.ObjectID) error {
	path := fmt.Sprintf("/api/v1/objects/%s/transfer-check", id)
	resp, err := b.doRequest(ctx, "POST", path, nil)
	if err != nil {
		return err
	}
	return b.decodeResponse(resp, nil)
}

// RequireTransferClean checks only this object's payload and metadata in the
// audited repository. Unrelated work elsewhere does not block a pull into a
// shared store such as /work.
func (b *auditedBackend) RequireTransferClean(ctx context.Context, id models.ObjectID) error {
	obj, err := b.GetObject(ctx, id, true)
	if err != nil {
		return fmt.Errorf("resolve destination object Git scope: %w", err)
	}
	digest := sha256.Sum256([]byte(id))
	hash := hex.EncodeToString(digest[:])
	metaPath := filepath.ToSlash(filepath.Join("meta", hash[:2], hash[2:4], hash[4:6], hash))
	return gitstore.RequireClean(ctx, b.Root(), filepath.ToSlash(filepath.Join("object", obj.DataRef)), metaPath)
}
