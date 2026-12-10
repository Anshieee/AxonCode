package ocr

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestORTExtractionDoesNotPublishCorruptLibrary(t *testing.T) {
	const body = "original runtime library bytes"
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.CreateHeader(&zip.FileHeader{Name: "lib/runtime.dll", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, body); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Replace(archive.Bytes(), []byte(body), []byte("X"+body[1:]), 1)
	dir := t.TempDir()
	source, dest := filepath.Join(dir, "ort.zip"), filepath.Join(dir, "runtime.dll")
	if err := os.WriteFile(source, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if err := extractFromZip(source, "lib/runtime.dll", dest); err == nil {
		t.Fatal("extraction should report the corrupt entry")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("corrupt library reached its final path: %v", err)
	}
	if err := os.WriteFile(source, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := extractFromZip(source, "lib/runtime.dll", dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != body {
		t.Fatalf("extracted library = %q, error = %v", got, err)
	}
}

func TestOCRAssetVerifiesDownloadsAndCache(t *testing.T) {
	const valid = "trusted"
	const invalid = "altered"
	var serveValid atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveValid.Load() {
			_, _ = io.WriteString(w, valid)
			return
		}
		_, _ = io.WriteString(w, invalid)
	}))
	defer server.Close()

	dir := t.TempDir()
	asset := ocrAsset{
		name: "model.onnx", url: server.URL, size: int64(len(valid)),
		digest: fmt.Sprintf("%x", sha256.Sum256([]byte(valid))),
	}
	dest := filepath.Join(dir, asset.name)
	if err := asset.ensure(dir, nil); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected a digest failure for the same-size download, got %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("invalid download was published: %v", err)
	}
	if err := os.WriteFile(dest, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	serveValid.Store(true)
	if err := asset.ensure(dir, nil); err != nil {
		t.Fatal(err)
	}
	if err := asset.verify(dest); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if err := asset.ensure(dir, nil); err != nil {
		t.Fatalf("expected to reuse a verified cache without a request: %v", err)
	}
}

func TestOCRLegacyReadyMarkerDoesNotBypassVerification(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".ready", ortLibName, detModelFile, recModelFile, dictFile} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("legacy"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if isReady(dir) {
		t.Fatal("legacy marker allowed unverified assets")
	}
}
