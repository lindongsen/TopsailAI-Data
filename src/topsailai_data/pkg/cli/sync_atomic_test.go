package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// archiveBytes encodes one regular file into a complete tar archive.
func archiveBytes(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o644,
		Size:     int64(len(content)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write header: %v", err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatalf("write body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

// archivePutRequest builds the raw HTTP request header for an archive upload.
func archivePutRequest(t *testing.T, serverURL, objectID string, bodyLen int) (string, string) {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	header := fmt.Sprintf(
		"PUT /api/v1/objects/%s/archive HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nX-External-User-Id: %s\r\nContent-Type: application/x-tar\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		objectID, parsed.Host, testServerToken, testSpaceID, bodyLen,
	)
	return parsed.Host, header
}

// sendTruncatedArchivePut announces the full archive length, sends only part of
// the body, and closes the connection the way a client timeout does.
func sendTruncatedArchivePut(t *testing.T, serverURL, objectID string, archive []byte) {
	t.Helper()
	host, header := archivePutRequest(t, serverURL, objectID, len(archive))
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	if _, err := conn.Write([]byte(header)); err != nil {
		_ = conn.Close()
		t.Fatalf("write request header: %v", err)
	}
	if _, err := conn.Write(archive[:len(archive)/2]); err != nil {
		_ = conn.Close()
		t.Fatalf("write partial body: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close connection: %v", err)
	}
}

// sendCompleteArchivePut sends a complete archive upload and requires HTTP 200.
func sendCompleteArchivePut(t *testing.T, serverURL, objectID string, archive []byte) {
	t.Helper()
	host, header := archivePutRequest(t, serverURL, objectID, len(archive))
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(header)); err != nil {
		t.Fatalf("write request header: %v", err)
	}
	if _, err := conn.Write(archive); err != nil {
		t.Fatalf("write body: %v", err)
	}
	response := make([]byte, 4096)
	n, err := conn.Read(response)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if !strings.Contains(string(response[:n]), "200 OK") {
		t.Fatalf("unexpected response: %s", response[:n])
	}
}

// serverURLForTest returns the server URL the test client is pointed at.
func serverURLForTest(t *testing.T) string {
	t.Helper()
	value := os.Getenv("TOPSAILAI_DATA_SERVER_URL")
	if value == "" {
		t.Fatal("TOPSAILAI_DATA_SERVER_URL is not set")
	}
	return strings.TrimSuffix(value, "/")
}

// seedRemoteArchiveObject creates a remote object with a marker and one extra
// file, so a replacement has something to destroy.
func seedRemoteArchiveObject(t *testing.T, remote *manager.Manager, ctx context.Context) {
	t.Helper()
	if _, err := remote.CreateObject(ctx, "obj", manager.CreateObjectOptions{
		Description: "atomic archive",
		Data:        tarBytes("obj.md", []byte("# original\n")),
	}); err != nil {
		t.Fatalf("create remote object: %v", err)
	}
	if err := remote.WriteActualFile(ctx, models.ObjectID("obj"), "keep.txt", strings.NewReader("keep\n")); err != nil {
		t.Fatalf("write remote extra file: %v", err)
	}
}

// TestArchivePutAbortedMidBodyPreservesRemotePayload proves a client timeout in
// the middle of an archive upload leaves the remote object's previous payload
// intact instead of a truncated one.
func TestArchivePutAbortedMidBodyPreservesRemotePayload(t *testing.T) {
	_, remote, ctx := newRealHarness(t)
	seedRemoteArchiveObject(t, remote, ctx)

	archive := archiveBytes(t, "obj.md", "# replaced\n")
	sendTruncatedArchivePut(t, serverURLForTest(t), "obj", archive)

	if got := remoteMarkdown(t, remote, ctx, "obj", "obj.md"); got != "# original\n" {
		t.Fatalf("remote obj.md = %q, want the previous payload", got)
	}
	if got := remoteMarkdown(t, remote, ctx, "obj", "keep.txt"); got != "keep\n" {
		t.Fatalf("remote keep.txt = %q, want the previous payload", got)
	}
}

// TestArchivePutCompleteReplacesRemotePayload proves a complete upload replaces
// the remote payload and drops the previous files.
func TestArchivePutCompleteReplacesRemotePayload(t *testing.T) {
	_, remote, ctx := newRealHarness(t)
	seedRemoteArchiveObject(t, remote, ctx)

	archive := archiveBytes(t, "obj.md", "# replaced\n")
	sendCompleteArchivePut(t, serverURLForTest(t), "obj", archive)

	if got := remoteMarkdown(t, remote, ctx, "obj", "obj.md"); got != "# replaced\n" {
		t.Fatalf("remote obj.md = %q, want the new payload", got)
	}
	files, err := remote.ListActualFiles(ctx, models.ObjectID("obj"))
	if err != nil {
		t.Fatalf("list remote files: %v", err)
	}
	for _, name := range files {
		if name == "keep.txt" {
			t.Fatalf("previous payload file survived replacement: %v", files)
		}
	}
}
