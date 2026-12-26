// Package cli implements the push, pull, and sync commands.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// transferMaxAttempts bounds how many times one transfer decision is repeated
// when the destination refuses the write. A refusal means another writer holds
// the object or published a newer version, so the decision is taken again from
// freshly read state instead of overwriting what the caller has not seen.
const transferMaxAttempts = 5

// transferRetryBaseDelay is the first backoff delay between two attempts. Each
// further attempt doubles it, so a burst of concurrent writers converges
// instead of hammering the destination.
const transferRetryBaseDelay = 20 * time.Millisecond

// declarePushFlags declares the flags of the "push" command. The run function
// and the version scan both call it, so the set of value-consuming options is
// derived from the declaration the parser actually uses rather than from a
// second hand-maintained list.
func declarePushFlags(fs *pflag.FlagSet) (force, dryRun *bool) {
	return fs.Bool("force", false, "force push even if remote is newer"),
		fs.Bool("dry-run", false, "show what would be pushed without making changes")
}

// runPush implements the "push" command.
// It pushes a local object to the remote server.
func runPush(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("push")
	force, dryRun := declarePushFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("push: %w", err)
	}

	id := models.ObjectID(remaining[0])

	// Get local object
	if _, err := b.GetObject(ctx, id, false); err != nil {
		return fmt.Errorf("push: get local object: %w", err)
	}

	// Check if remote backend is available
	remoteBackend := getRemoteBackend()
	if remoteBackend == nil {
		return fmt.Errorf("push: remote server not configured (set TOPSAILAI_DATA_SERVER_URL)")
	}

	return retryTransfer(ctx, func() error {
		return pushAttempt(ctx, b, remoteBackend, id, *force, *dryRun)
	})
}

// pushAttempt takes one push decision from freshly read state and performs it.
// A refusal from the destination is returned so the caller can decide again.
func pushAttempt(ctx context.Context, b backend.Backend, remoteBackend backend.Backend, id models.ObjectID, force, dryRun bool) error {
	localObj, err := b.GetObject(ctx, id, false)
	if err != nil {
		return fmt.Errorf("push: get local object: %w", err)
	}

	// Get remote object
	remoteObj, err := remoteBackend.GetObject(ctx, id, false)
	if err != nil {
		// Object doesn't exist on remote, create it
		if isObjectNotFoundError(err) {
			if dryRun {
				fmt.Printf("would push object %s to remote server (new object)\n", id)
			}
			return pushObjectWithOptions(ctx, b, remoteBackend, localObj, force, dryRun)
		}
		return fmt.Errorf("push: get remote object: %w", err)
	}

	// Compare timestamps
	if localObj.UpdatedAt.After(remoteObj.UpdatedAt) || force {
		if dryRun {
			fmt.Printf("would push object %s to remote server (local is newer)\n", id)
		}
		return pushObjectWithOptions(ctx, b, remoteBackend, localObj, force, dryRun)
	} else if remoteObj.UpdatedAt.After(localObj.UpdatedAt) {
		return fmt.Errorf("push: remote is newer than local for object %s; use --force to override", id)
	} else {
		fmt.Printf("object %s is up to date on remote server\n", id)
		return nil
	}
}

// declarePullFlags declares the flags of the "pull" command.
func declarePullFlags(fs *pflag.FlagSet) (force, dryRun *bool) {
	return fs.Bool("force", false, "force pull even if local is newer"),
		fs.Bool("dry-run", false, "show what would be pulled without making changes")
}

// runPull implements the "pull" command.
// It pulls a remote object to the local store.
func runPull(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("pull")
	force, dryRun := declarePullFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("pull: %w", err)
	}

	id := models.ObjectID(remaining[0])

	// Check if remote backend is available
	remoteBackend := getRemoteBackend()
	if remoteBackend == nil {
		return fmt.Errorf("pull: remote server not configured (set TOPSAILAI_DATA_SERVER_URL)")
	}

	return retryTransfer(ctx, func() error {
		return pullAttempt(ctx, b, remoteBackend, id, *force, *dryRun)
	})
}

// pullAttempt takes one pull decision from freshly read state and performs it.
// A refusal from the destination is returned so the caller can decide again.
func pullAttempt(ctx context.Context, b backend.Backend, remoteBackend backend.Backend, id models.ObjectID, force, dryRun bool) error {
	// Get remote object
	remoteObj, err := remoteBackend.GetObject(ctx, id, false)
	if err != nil {
		return fmt.Errorf("pull: get remote object: %w", err)
	}

	// Get local object
	localObj, err := b.GetObject(ctx, id, false)
	if err != nil {
		// Object doesn't exist locally, create it
		if isObjectNotFoundError(err) {
			if dryRun {
				fmt.Printf("would pull object %s from remote server (new object)\n", id)
			}
			return pullObjectWithOptions(ctx, b, remoteBackend, remoteObj, force, dryRun)
		}
		return fmt.Errorf("pull: get local object: %w", err)
	}

	// Compare timestamps. Pull refuses to overwrite a newer local copy, which
	// mirrors push refusing to overwrite a newer remote copy, so neither
	// direction can silently discard the newer side.
	if remoteObj.UpdatedAt.After(localObj.UpdatedAt) || force {
		if dryRun {
			fmt.Printf("would pull object %s from remote server (remote is newer)\n", id)
		}
		return pullObjectWithOptions(ctx, b, remoteBackend, remoteObj, force, dryRun)
	}
	if localObj.UpdatedAt.After(remoteObj.UpdatedAt) {
		return fmt.Errorf("pull: local is newer than remote for object %s; use --force to override", id)
	}
	fmt.Printf("object %s is up to date locally\n", id)
	return nil
}

// declareSyncFlags declares the flags of the "sync" command.
func declareSyncFlags(fs *pflag.FlagSet) (force, dryRun *bool) {
	return fs.Bool("force", false, "force sync even when both sides hold the same content"),
		fs.Bool("dry-run", false, "show what would be synced without making changes")
}

// runSync implements the "sync" command.
// It synchronizes an object between local and remote, using timestamps to determine direction.
func runSync(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("sync")
	force, dryRun := declareSyncFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("sync: %w", err)
	}

	id := models.ObjectID(remaining[0])

	// Check if remote backend is available
	remoteBackend := getRemoteBackend()
	if remoteBackend == nil {
		return fmt.Errorf("sync: remote server not configured (set TOPSAILAI_DATA_SERVER_URL)")
	}

	return retryTransfer(ctx, func() error {
		return syncAttempt(ctx, b, remoteBackend, id, *force, *dryRun)
	})
}

// syncAttempt takes one sync decision from freshly read state and performs it.
// A refusal from the destination is returned so the caller can decide again,
// which is what lets two concurrent syncs converge instead of one failing.
func syncAttempt(ctx context.Context, b backend.Backend, remoteBackend backend.Backend, id models.ObjectID, force, dryRun bool) error {
	// Get local object
	localObj, localErr := b.GetObject(ctx, id, false)

	// Get remote object
	remoteObj, remoteErr := remoteBackend.GetObject(ctx, id, false)

	// Handle cases where object doesn't exist on one side
	if localErr != nil && remoteErr != nil {
		return fmt.Errorf("sync: object not found on local or remote: %w", localErr)
	}

	if localErr != nil {
		// Only exists on remote, pull it
		if isObjectNotFoundError(localErr) {
			if dryRun {
				fmt.Printf("would pull object %s from remote server (new object)\n", id)
			}
			return pullObjectWithOptions(ctx, b, remoteBackend, remoteObj, force, dryRun)
		}
		return fmt.Errorf("sync: get local object: %w", localErr)
	}

	if remoteErr != nil {
		// Only exists locally, push it
		if isObjectNotFoundError(remoteErr) {
			if dryRun {
				fmt.Printf("would push object %s to remote server (new object)\n", id)
			}
			return pushObjectWithOptions(ctx, b, remoteBackend, localObj, force, dryRun)
		}
		return fmt.Errorf("sync: get remote object: %w", remoteErr)
	}

	// Both exist, compare timestamps
	if localObj.UpdatedAt.After(remoteObj.UpdatedAt) {
		// Local is newer, push
		if dryRun {
			fmt.Printf("would push object %s to remote server (local is newer)\n", id)
		}
		return pushObjectWithOptions(ctx, b, remoteBackend, localObj, force, dryRun)
	} else if remoteObj.UpdatedAt.After(localObj.UpdatedAt) {
		// Remote is newer, pull
		if dryRun {
			fmt.Printf("would pull object %s from remote server (remote is newer)\n", id)
		}
		return pullObjectWithOptions(ctx, b, remoteBackend, remoteObj, force, dryRun)
	}

	// Timestamps are equal, so the timestamp cannot decide the direction.
	// --force pushes without looking at the content; otherwise the content
	// decides, because a change that leaves UpdatedAt unchanged would
	// otherwise be skipped silently.
	if force {
		// Force sync: push local to remote
		if dryRun {
			fmt.Printf("would push object %s to remote server (force)\n", id)
		}
		return pushObjectWithOptions(ctx, b, remoteBackend, localObj, force, dryRun)
	}
	same, err := sameContent(ctx, b, remoteBackend, localObj, remoteObj)
	if err != nil {
		return fmt.Errorf("sync: compare content: %w", err)
	}
	if !same {
		if dryRun {
			fmt.Printf("would push object %s to remote server (content differs)\n", id)
		}
		return pushObjectWithOptions(ctx, b, remoteBackend, localObj, force, dryRun)
	}
	fmt.Printf("object %s is already synchronized\n", id)
	return nil
}

// retryTransfer runs one transfer decision, repeating it with bounded
// exponential backoff when the destination refuses the write because another
// writer holds the object or published a newer version. Each attempt re-reads
// both sides and decides again, so a retry never overwrites a version the
// caller has not seen.
func retryTransfer(ctx context.Context, attempt func() error) error {
	delay := transferRetryBaseDelay
	var err error
	for i := 0; i < transferMaxAttempts; i++ {
		err = attempt()
		if err == nil || !isRetryableTransferError(err) {
			return err
		}
		if i == transferMaxAttempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
		delay *= 2
	}
	return err
}

// isRetryableTransferError reports whether a refusal means the decision should
// be taken again from freshly read state. A version conflict and a held object
// lock both say another writer got there first; every other error is final.
func isRetryableTransferError(err error) bool {
	return errors.Is(err, apperrors.ErrVersionConflict) || errors.Is(err, apperrors.ErrObjectLocked)
}

// pushObject pushes a local object to the remote server. The whole payload
// archive is transferred, so extra files and subdirectories arrive too. A new
// remote copy keeps the source classify path and the source UpdatedAt, so the
// two sides compare equal afterwards and a repeated push is a no-op.
//
// An existing remote copy is replaced by one transfer that carries the archive,
// the description, and the whole tag set under one object custody and one
// version precondition, so a concurrent writer cannot interleave its payload
// with this writer's metadata.
func pushObject(ctx context.Context, local backend.Backend, remote backend.Backend, obj *models.Object) error {
	return pushObjectWithOptions(ctx, local, remote, obj, false, false)
}

// pushObjectWithOptions plans and executes one push. The source archive is read
// once, while an existing destination archive is read only for the mandatory
// preflight report and destructive-shrink decision.
func pushObjectWithOptions(ctx context.Context, local backend.Backend, remote backend.Backend, obj *models.Object, force, dryRun bool) error {
	remoteObj, err := remote.GetObject(ctx, obj.ID, false)
	if err != nil && !isObjectNotFoundError(err) {
		return fmt.Errorf("push: get remote object: %w", err)
	}
	exists := err == nil

	archive, err := readArchiveBytes(ctx, local, obj.ID)
	if err != nil {
		return fmt.Errorf("push: read archive: %w", err)
	}
	if err := preflightTransfer(ctx, remote, obj.ID, archive, exists, force, dryRun); err != nil {
		return fmt.Errorf("push: preflight: %w", err)
	}
	if dryRun {
		return nil
	}

	if !exists {
		_, err = remote.CreateObject(ctx, string(obj.ID), manager.CreateObjectOptions{
			Description: obj.Description,
			Classify:    manager.ClassifyFromPath(obj.Path, obj.Name),
			Tags:        obj.Tags,
			Data:        bytes.NewReader(archive),
			UpdatedAt:   &obj.UpdatedAt,
		})
		if err != nil {
			return fmt.Errorf("push: create remote object: %w", err)
		}
		fmt.Printf("pushed object %s to remote server\n", obj.ID)
		return nil
	}

	expected := remoteObj.UpdatedAt
	if _, err := remote.TransferObject(ctx, obj.ID, manager.TransferObjectOptions{
		ExpectedUpdatedAt: &expected,
		Description:       obj.Description,
		Tags:              obj.Tags,
		Data:              bytes.NewReader(archive),
		UpdatedAt:         &obj.UpdatedAt,
		AllowDestructive:  force,
	}); err != nil {
		return fmt.Errorf("push: transfer remote object: %w", err)
	}
	fmt.Printf("pushed object %s to remote server\n", obj.ID)
	return nil
}

// readArchiveBytes reads an object's complete payload archive into memory.
func readArchiveBytes(ctx context.Context, b backend.Backend, id models.ObjectID) ([]byte, error) {
	rc, err := b.ReadActualArchive(ctx, id)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// pullObject pulls a remote object to the local store with normal safeguards.
func pullObject(ctx context.Context, local backend.Backend, remote backend.Backend, obj *models.Object) error {
	return pullObjectWithOptions(ctx, local, remote, obj, false, false)
}

// pullObjectWithOptions plans and executes one pull through the same preflight
// and explicit destructive authorization used by push and timestamp-led sync.
func pullObjectWithOptions(ctx context.Context, local backend.Backend, remote backend.Backend, obj *models.Object, force, dryRun bool) error {
	localObj, err := local.GetObject(ctx, obj.ID, false)
	if err != nil && !isObjectNotFoundError(err) {
		return fmt.Errorf("pull: get local object: %w", err)
	}
	exists := err == nil

	archive, err := readArchiveBytes(ctx, remote, obj.ID)
	if err != nil {
		return fmt.Errorf("pull: read archive: %w", err)
	}
	if err := preflightTransfer(ctx, local, obj.ID, archive, exists, force, dryRun); err != nil {
		return fmt.Errorf("pull: preflight: %w", err)
	}
	if dryRun {
		return nil
	}

	if !exists {
		_, err = local.CreateObject(ctx, string(obj.ID), manager.CreateObjectOptions{
			Description: obj.Description,
			Classify:    manager.ClassifyFromPath(obj.Path, obj.Name),
			Tags:        obj.Tags,
			Data:        bytes.NewReader(archive),
			UpdatedAt:   &obj.UpdatedAt,
		})
		if err != nil {
			return fmt.Errorf("pull: create local object: %w", err)
		}
		fmt.Printf("pulled object %s from remote server\n", obj.ID)
		return nil
	}

	expected := localObj.UpdatedAt
	if _, err := local.TransferObject(ctx, obj.ID, manager.TransferObjectOptions{
		ExpectedUpdatedAt: &expected,
		Description:       obj.Description,
		Tags:              obj.Tags,
		Data:              bytes.NewReader(archive),
		UpdatedAt:         &obj.UpdatedAt,
		AllowDestructive:  force,
	}); err != nil {
		return fmt.Errorf("pull: transfer local object: %w", err)
	}
	fmt.Printf("pulled object %s from remote server\n", obj.ID)
	return nil
}

// preflightTransfer reports the complete payload effect, refuses an
// unconfirmed destructive shrink, and checks the destination Git scope before
// a real write. Dry-run reports the effect without requiring a clean target.
func preflightTransfer(ctx context.Context, destination backend.Backend, id models.ObjectID, sourceArchive []byte, exists, force, dryRun bool) error {
	after, err := archiveManifest(sourceArchive)
	if err != nil {
		return err
	}
	before := make(map[string]transferFile)
	if exists {
		destinationArchive, err := readArchiveBytes(ctx, destination, id)
		if err != nil {
			return fmt.Errorf("read destination archive: %w", err)
		}
		before, err = archiveManifest(destinationArchive)
		if err != nil {
			return fmt.Errorf("inspect destination archive: %w", err)
		}
	}
	diff := compareManifests(before, after)
	fmt.Println(diff.String())
	if diff.Destructive() && !force {
		return fmt.Errorf("replacement would delete %d of %d destination files; review the data diff and repeat with --force to authorize it", diff.Deleted, diff.BeforeFiles)
	}
	if dryRun {
		return nil
	}
	if !exists {
		return nil
	}
	guard, ok := destination.(backend.TransferGuardBackend)
	if !ok {
		return nil
	}
	return guard.RequireTransferClean(ctx, id)
}

// getRemoteBackend returns a backend for the remote server, or nil if not configured.
func getRemoteBackend() backend.Backend {
	serverURL := os.Getenv("TOPSAILAI_DATA_SERVER_URL")
	if serverURL == "" {
		return nil
	}

	token := os.Getenv("TOPSAILAI_DATA_SERVER_TOKEN")
	userID := os.Getenv("TOPSAILAI_DATA_SERVER_USER_ID")
	cfg := &config.Config{HTTPTimeout: config.DefaultHTTPTimeout}
	if raw := os.Getenv(config.EnvPrefix + "HTTP_TIMEOUT"); raw != "" {
		if timeout, err := time.ParseDuration(raw); err == nil && timeout > 0 {
			cfg.HTTPTimeout = timeout
		}
	}
	return backend.NewHTTPBackendWithConfig(serverURL, token, userID, cfg)
}

// isObjectNotFoundError checks if an error is an object not found error.
func isObjectNotFoundError(err error) bool {
	return errors.Is(err, apperrors.ErrObjectNotFound)
}
