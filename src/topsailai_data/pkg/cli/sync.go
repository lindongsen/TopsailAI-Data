// Package cli implements the push, pull, and sync commands.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// runPush implements the "push" command.
// It pushes a local object to the remote server.
func runPush(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("push")
	force := fs.Bool("force", false, "force push even if remote is newer")
	dryRun := fs.Bool("dry-run", false, "show what would be pushed without making changes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("push: %w", err)
	}

	id := models.ObjectID(remaining[0])

	// Get local object
	localObj, err := b.GetObject(ctx, id, false)
	if err != nil {
		return fmt.Errorf("push: get local object: %w", err)
	}

	// Check if remote backend is available
	remoteBackend := getRemoteBackend()
	if remoteBackend == nil {
		return fmt.Errorf("push: remote server not configured (set TOPSAILAI_DATA_SERVER_URL)")
	}

	// Get remote object
	remoteObj, err := remoteBackend.GetObject(ctx, id, false)
	if err != nil {
		// Object doesn't exist on remote, create it
		if isObjectNotFoundError(err) {
			if *dryRun {
				fmt.Printf("would push object %s to remote server (new object)\n", id)
				return nil
			}
			return pushObject(ctx, b, remoteBackend, localObj)
		}
		return fmt.Errorf("push: get remote object: %w", err)
	}

	// Compare timestamps
	if localObj.UpdatedAt.After(remoteObj.UpdatedAt) || *force {
		if *dryRun {
			fmt.Printf("would push object %s to remote server (local is newer)\n", id)
			return nil
		}
		return pushObject(ctx, b, remoteBackend, localObj)
	} else {
		fmt.Printf("object %s is up to date on remote server\n", id)
		return nil
	}
}

// runPull implements the "pull" command.
// It pulls a remote object to the local store.
func runPull(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("pull")
	force := fs.Bool("force", false, "force pull even if local is newer")
	dryRun := fs.Bool("dry-run", false, "show what would be pulled without making changes")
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
			if *dryRun {
				fmt.Printf("would pull object %s from remote server (new object)\n", id)
				return nil
			}
			return pullObject(ctx, b, remoteBackend, remoteObj)
		}
		return fmt.Errorf("pull: get local object: %w", err)
	}

	// Compare timestamps
	if remoteObj.UpdatedAt.After(localObj.UpdatedAt) || *force {
		if *dryRun {
			fmt.Printf("would pull object %s from remote server (remote is newer)\n", id)
			return nil
		}
		return pullObject(ctx, b, remoteBackend, remoteObj)
	} else {
		fmt.Printf("object %s is up to date locally\n", id)
		return nil
	}
}

// runSync implements the "sync" command.
// It synchronizes an object between local and remote, using timestamps to determine direction.
func runSync(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("sync")
	force := fs.Bool("force", false, "force sync even if timestamps are equal")
	dryRun := fs.Bool("dry-run", false, "show what would be synced without making changes")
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
			if *dryRun {
				fmt.Printf("would pull object %s from remote server (new object)\n", id)
				return nil
			}
			return pullObject(ctx, b, remoteBackend, remoteObj)
		}
		return fmt.Errorf("sync: get local object: %w", localErr)
	}

	if remoteErr != nil {
		// Only exists locally, push it
		if isObjectNotFoundError(remoteErr) {
			if *dryRun {
				fmt.Printf("would push object %s to remote server (new object)\n", id)
				return nil
			}
			return pushObject(ctx, b, remoteBackend, localObj)
		}
		return fmt.Errorf("sync: get remote object: %w", remoteErr)
	}

	// Both exist, compare timestamps
	if localObj.UpdatedAt.After(remoteObj.UpdatedAt) {
		// Local is newer, push
		if *dryRun {
			fmt.Printf("would push object %s to remote server (local is newer)\n", id)
			return nil
		}
		return pushObject(ctx, b, remoteBackend, localObj)
	} else if remoteObj.UpdatedAt.After(localObj.UpdatedAt) {
		// Remote is newer, pull
		if *dryRun {
			fmt.Printf("would pull object %s from remote server (remote is newer)\n", id)
			return nil
		}
		return pullObject(ctx, b, remoteBackend, remoteObj)
	} else {
		// Timestamps are equal
		if *force {
			// Force sync: push local to remote
			if *dryRun {
				fmt.Printf("would push object %s to remote server (force)\n", id)
				return nil
			}
			return pushObject(ctx, b, remoteBackend, localObj)
		}
		fmt.Printf("object %s is already synchronized\n", id)
		return nil
	}
}
// pushObject pushes a local object to the remote server.
func pushObject(ctx context.Context, local backend.Backend, remote backend.Backend, obj *models.Object) error {
	// Get the object's markdown content
	markdownReader, err := local.ReadActualFile(ctx, obj.ID, string(obj.ID)+".md")
	if err != nil {
		return fmt.Errorf("push: read markdown: %w", err)
	}
	defer markdownReader.Close()

	// Read the content
	markdown, err := io.ReadAll(markdownReader)
	if err != nil {
		return fmt.Errorf("push: read markdown content: %w", err)
	}

	// Create the object on remote
	_, err = remote.CreateObject(ctx, string(obj.ID), manager.CreateObjectOptions{
		Description: obj.Description,
		Tags:        obj.Tags,
		Data:        strings.NewReader(string(markdown)),
	})
	if err != nil {
		return fmt.Errorf("push: create remote object: %w", err)
	}

	return nil
}

// pullObject pulls a remote object to the local store.
func pullObject(ctx context.Context, local backend.Backend, remote backend.Backend, obj *models.Object) error {
	// Get the object's markdown content
	markdownReader, err := remote.ReadActualFile(ctx, obj.ID, string(obj.ID)+".md")
	if err != nil {
		return fmt.Errorf("pull: read markdown: %w", err)
	}
	defer markdownReader.Close()

	// Read the content
	markdown, err := io.ReadAll(markdownReader)
	if err != nil {
		return fmt.Errorf("pull: read markdown content: %w", err)
	}

	// Create the object locally
	_, err = local.CreateObject(ctx, string(obj.ID), manager.CreateObjectOptions{
		Description: obj.Description,
		Tags:        obj.Tags,
		Data:        strings.NewReader(string(markdown)),
	})
	if err != nil {
		return fmt.Errorf("pull: create local object: %w", err)
	}

	return nil
}

// getRemoteBackend returns a backend for the remote server, or nil if not configured.
func getRemoteBackend() backend.Backend {
	serverURL := os.Getenv("TOPSAILAI_DATA_SERVER_URL")
	if serverURL == "" {
		return nil
	}

	token := os.Getenv("TOPSAILAI_DATA_SERVER_TOKEN")
	return backend.NewHTTPBackend(serverURL, token)
}

// isObjectNotFoundError checks if an error is an object not found error.
func isObjectNotFoundError(err error) bool {
	return err != nil && (err.Error() == "object not found" || 
		len(err.Error()) > 15 && err.Error()[:15] == "object not found")
}

// formatTimestamp formats a time for display.
func formatTimestamp(t time.Time) string {
	return t.Format(time.RFC3339)
}