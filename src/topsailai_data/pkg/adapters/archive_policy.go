package adapters

import "context"

const (
	// DestructiveDeleteMinFiles is the smallest deletion count considered a
	// destructive whole-payload shrink.
	DestructiveDeleteMinFiles = 10
	// DestructiveDeletePercent is the minimum percentage of destination files
	// removed before a whole-payload shrink is considered destructive.
	DestructiveDeletePercent = 25
)

type destructiveArchiveKey struct{}

// WithDestructiveArchiveAllowed carries explicit caller intent to replace a
// payload even when the replacement crosses the destructive-shrink threshold.
func WithDestructiveArchiveAllowed(ctx context.Context) context.Context {
	return context.WithValue(ctx, destructiveArchiveKey{}, true)
}

// DestructiveArchiveAllowed reports whether the caller explicitly accepted a
// destructive whole-payload shrink.
func DestructiveArchiveAllowed(ctx context.Context) bool {
	allowed, _ := ctx.Value(destructiveArchiveKey{}).(bool)
	return allowed
}

type admittedTransferDeletionKey struct{}

// WithAdmittedTransferDeletion carries the fact that a transfer admission gate
// reviewed the payload diff and admitted the deletion this mutation performs.
// The audit deletion ceiling still refuses a deletion no admission decision
// authorized.
func WithAdmittedTransferDeletion(ctx context.Context) context.Context {
	return context.WithValue(ctx, admittedTransferDeletionKey{}, true)
}

// TransferDeletionAdmitted reports whether a transfer admission gate admitted
// the deletion performed by this mutation.
func TransferDeletionAdmitted(ctx context.Context) bool {
	admitted, _ := ctx.Value(admittedTransferDeletionKey{}).(bool)
	return admitted
}

// BulkDeletion reports whether one operation removes enough files to require
// separate operator review even when the containing store is very large.
func BulkDeletion(deleted int) bool {
	return deleted >= DestructiveDeleteMinFiles
}

// DestructiveDeletion reports whether deleting deleted files from one payload
// crosses both the absolute and percentage thresholds.
func DestructiveDeletion(before, deleted int) bool {
	if before <= 0 || deleted < DestructiveDeleteMinFiles {
		return false
	}
	return deleted*100 >= before*DestructiveDeletePercent
}
