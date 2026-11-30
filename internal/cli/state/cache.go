// Package state manages the on-disk tab cache, activity feed, change detection,
// notifications, and internal log ring buffer.
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
)

const maxCacheAge = 7 * 24 * time.Hour

// CacheEntry stores one tab's last fetched items on disk.
type CacheEntry struct {
	SavedAt    time.Time         `json:"saved_at"`
	FilterName string            `json:"filter_name"`
	Kind       config.FilterKind `json:"kind"`
	PRs        []ghclient.PR     `json:"prs,omitempty"`
	Runs       []ghclient.Run    `json:"runs,omitempty"`
}

// DiskCache reads and writes per-tab JSON cache files with private permissions.
type DiskCache struct {
	Dir string
	Now func() time.Time
}

// NewDiskCache returns a cache rooted at dir.
func NewDiskCache(dir string) *DiskCache {
	return &DiskCache{Dir: dir, Now: time.Now}
}

func (c *DiskCache) filePath(filterName string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(filterName) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	slug := strings.Trim(b.String(), "_")
	if slug == "" {
		slug = "filter"
	}
	if len(slug) > 40 {
		slug = slug[:40]
	}
	sum := sha256.Sum256([]byte(filterName))
	return filepath.Join(c.Dir, slug+"-"+hex.EncodeToString(sum[:4])+".json")
}

// Load returns a cached tab snapshot if it exists, matches kind, and is under 7 days old.
func (c *DiskCache) Load(filterName string, kind config.FilterKind) (CacheEntry, bool) {
	if c == nil || c.Dir == "" {
		return CacheEntry{}, false
	}
	data, err := os.ReadFile(c.filePath(filterName))
	if err != nil {
		return CacheEntry{}, false
	}
	var e CacheEntry
	if err := json.Unmarshal(data, &e); err != nil {
		return CacheEntry{}, false
	}
	if e.Kind != kind || c.Now().Sub(e.SavedAt) > maxCacheAge {
		return CacheEntry{}, false
	}
	return e, true
}

// Save writes one tab snapshot atomically with 0600 permissions.
func (c *DiskCache) Save(e CacheEntry) error {
	if c == nil || c.Dir == "" {
		return nil
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	if e.SavedAt.IsZero() {
		e.SavedAt = c.Now()
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomicWriteFile(c.filePath(e.FilterName), data, 0o600)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
