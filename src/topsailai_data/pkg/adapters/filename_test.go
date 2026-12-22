package adapters

import (
	"errors"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestValidateActualFilenameAccepts verifies that ordinary relative names,
// nested paths, non-ASCII names and names that merely start with two dots are
// accepted.
func TestValidateActualFilenameAccepts(t *testing.T) {
	names := []string{
		"a.txt",
		"notes/a.txt",
		"sp ace.enc",
		"uni-é.enc",
		"a#b.txt",
		"q?x.enc",
		"100%.txt",
		"plus+x.enc",
		"..enc",
		"..hidden",
		"a/..enc",
	}
	for _, name := range names {
		if err := ValidateActualFilename(name); err != nil {
			t.Errorf("ValidateActualFilename(%q) = %v, want nil", name, err)
		}
	}
}

// TestValidateActualFilenameRejects verifies that an empty name, an absolute
// path, a Windows separator or drive colon, a name that cleans to nothing, and
// any parent traversal segment are refused.
func TestValidateActualFilenameRejects(t *testing.T) {
	cases := []struct {
		name    string
		wantErr error
	}{
		{"", apperrors.ErrInvalidArgument},
		{".", apperrors.ErrInvalidArgument},
		{"./", apperrors.ErrInvalidArgument},
		{"./.", apperrors.ErrInvalidArgument},
		{"a/..", apperrors.ErrInvalidArgument},
		{"a\\b", apperrors.ErrInvalidArgument},
		{"a:b", apperrors.ErrInvalidArgument},
		{"/abs", apperrors.ErrInvalidArgument},
		{"nl\nname.txt", apperrors.ErrInvalidArgument},
		{"tab\tname.txt", apperrors.ErrInvalidArgument},
		{"ctl\x01.txt", apperrors.ErrInvalidArgument},
		{"del\x7f.txt", apperrors.ErrInvalidArgument},
		{"..", apperrors.ErrInvalidPath},
		{"../x", apperrors.ErrInvalidPath},
		{"a/../b", apperrors.ErrInvalidPath},
		{"a/../../b", apperrors.ErrInvalidPath},
	}
	for _, tc := range cases {
		err := ValidateActualFilename(tc.name)
		if err == nil {
			t.Errorf("ValidateActualFilename(%q) = nil, want %v", tc.name, tc.wantErr)
			continue
		}
		if !errors.Is(err, tc.wantErr) {
			t.Errorf("ValidateActualFilename(%q) = %v, want %v", tc.name, err, tc.wantErr)
		}
	}
}
