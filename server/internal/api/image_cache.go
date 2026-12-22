package api

import (
	"bytes"
	"container/list"
	"crypto/md5"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	publicImageCache    = "public, max-age=86400"
	immutableImageCache = "public, max-age=31536000, immutable"
)

// ServeContent handles conditional GETs (including weak or multiple ETags) and ranges.
func serveImageBytes(c *gin.Context, data []byte, contentType, cacheControl string) {
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	c.Header("Cache-Control", cacheControl)
	c.Header("ETag", fmt.Sprintf(`"%x"`, md5.Sum(data)))
	c.Header("Content-Type", contentType)
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(data))
}

// Only keep immutable image objects and game icons in memory. In particular
// comment images must never be copied to the local uploads directory.
func cacheableOSSImage(key string) bool {
	switch path.Ext(key) {
	case ".jpg", ".jpeg", ".gif", ".png", ".webp":
		return immutableUploadFilePattern.MatchString(path.Base(key)) || path.Base(path.Dir(key)) == iconOSSSubdir
	}
	return false
}

const (
	ossImageCacheBytes   = 64 << 20
	ossImageCacheEntries = 2048
	ossImageCacheTTL     = 10 * time.Minute
)

type ossImageCache struct {
	mu      sync.Mutex
	entries map[string]*ossImageEntry
	lru     list.List
	bytes   int
}

type ossImageEntry struct {
	key         string
	ready       chan struct{}
	data        []byte
	contentType string
	err         error
	expires     time.Time
	element     *list.Element
}

// Concurrent readers share one OSS GET. Callers must treat data as read-only.
func (cache *ossImageCache) load(key string, fetch func(string) ([]byte, string, error)) ([]byte, string, error) {
	cache.mu.Lock()
	if item := cache.entries[key]; item != nil {
		if item.element == nil || time.Now().Before(item.expires) {
			if item.element != nil {
				cache.lru.MoveToFront(item.element)
			}
			cache.mu.Unlock()
			<-item.ready
			return item.data, item.contentType, item.err
		}
		cache.remove(item)
	}
	if cache.entries == nil {
		cache.entries = make(map[string]*ossImageEntry)
	}
	item := &ossImageEntry{key: key, ready: make(chan struct{})}
	cache.entries[key] = item
	cache.mu.Unlock()

	item.data, item.contentType, item.err = fetch(key)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	close(item.ready)
	// An upload or deletion while the GET was running supersedes this result.
	if cache.entries[key] == item {
		if item.err != nil || len(item.data) == 0 || cap(item.data) > ossImageCacheBytes {
			delete(cache.entries, key)
		} else {
			item.expires = time.Now().Add(ossImageCacheTTL)
			item.element = cache.lru.PushFront(item)
			cache.bytes += cap(item.data)
			for cache.bytes > ossImageCacheBytes || cache.lru.Len() > ossImageCacheEntries {
				cache.remove(cache.lru.Back().Value.(*ossImageEntry))
			}
		}
	}
	return item.data, item.contentType, item.err
}

func (cache *ossImageCache) invalidate(key string) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if item := cache.entries[key]; item != nil {
		cache.remove(item)
	}
}

func (cache *ossImageCache) remove(item *ossImageEntry) {
	delete(cache.entries, item.key)
	if item.element != nil {
		cache.lru.Remove(item.element)
		cache.bytes -= cap(item.data)
	}
}

// Publish only complete files, even when two requests resize the same image.
func writeImageCacheFile(target string, data []byte) {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".image-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return
	}
	_ = os.Rename(tmp.Name(), target)
}
