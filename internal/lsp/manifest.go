package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// One manifest and writer lock per server/platform. Active identifies an
// immutable generation, so a repair can retain even the same release twice.
type manifest struct {
	Pending  []string                `json:"pendingRemoval,omitempty"`
	Pinned   bool                    `json:"pinned,omitempty"`
	Previous string                  `json:"previous,omitempty"`
	Schema   int                     `json:"schema"`
	Server   string                  `json:"server"`
	Platform string                  `json:"platform"`
	Active   string                  `json:"active"`
	Versions map[string]installation `json:"versions"`
}
type installation struct {
	Version     string    `json:"version"`
	Source      string    `json:"source"`
	Digest      string    `json:"digest"`
	Runtime     string    `json:"runtime"`
	Entry       string    `json:"entry"`
	InstalledAt time.Time `json:"installedAt"`
}

func (r release) read(dir string) (manifest, error) {
	var m manifest
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if errors.Is(err, os.ErrNotExist) {
		return manifest{Schema: 1, Server: r.server, Platform: platform, Versions: make(map[string]installation)}, nil
	}
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if m.Schema != 1 || m.Server != r.server || m.Platform != platform || m.Versions == nil {
		return m, fmt.Errorf("invalid LSP manifest in %s", dir)
	}
	for id := range m.Versions {
		if !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
			return m, fmt.Errorf("invalid generation %q", id)
		}
	}
	for _, id := range m.Pending {
		_, live := m.Versions[id]
		if live || !generationPattern.MatchString(id) {
			return m, fmt.Errorf("invalid pending generation %q", id)
		}
	}
	if m.Active == "" && len(m.Versions) == 0 {
		return m, nil
	}
	if _, ok := m.Versions[m.Active]; !ok {
		return m, fmt.Errorf("unknown active installation in %s", dir)
	}
	return m, nil
}

func (r release) managed() string {
	if !r.supported() {
		return ""
	}
	dir, err := r.directory()
	if err != nil {
		return ""
	}
	m, err := r.read(dir)
	if err != nil || m.Active == "" {
		return ""
	}
	v := m.Versions[m.Active]
	r, err = r.forVersion(v.Version)
	if err != nil || v.Entry != r.entry() || v.Source != r.source || !r.validDigest(v.Digest) || v.Version != r.version {
		return ""
	}
	path := filepath.Join(dir, m.Active, v.Entry)
	if f, err := os.Stat(path); err == nil && f.Mode().IsRegular() {
		return path
	}
	return ""
}

func (m manifest) save(dir string) error {
	f, err := os.CreateTemp(dir, "manifest-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(m)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "manifest.json"))
}
