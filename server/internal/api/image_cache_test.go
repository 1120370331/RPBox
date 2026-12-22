package api

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/testutil"
)

func TestImageCacheRoutes(t *testing.T) {
	db := testutil.NewTestDB(t, &model.Item{}, &model.ItemImage{}, &model.User{})
	s := newTestServer(t, db)
	for _, file := range []string{"cache/icons/book.jpg", "emotes/basic/ok.gif", "uploads/gallery/one.gif"} {
		full := filepath.Join(s.cfg.Storage.Path, file)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, minimalGIF, 0644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := []byte(`{"packs":[{"id":"basic","icon":"/emotes/basic/ok.gif","items":[{"file":"/emotes/basic/ok.gif"}]}]}`)
	if err := os.WriteFile(filepath.Join(s.cfg.Storage.Path, "emotes/manifest.json"), manifest, 0644); err != nil {
		t.Fatal(err)
	}
	packs := performRequest(s.router, http.MethodGet, "/api/v1/emotes", nil, "")
	if packs.Code != 200 || strings.Count(packs.Body.String(), "/emotes/basic/ok.gif?v=") != 2 {
		t.Fatalf("expected versioned emote URLs: %s", packs.Body)
	}

	item := model.Item{Type: "artwork", Name: "gallery"}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	if preview := buildItemPreviewURL(item, false); preview != "" {
		t.Fatalf("artwork without a preview must not advertise a nonexistent image: %s", preview)
	}
	img := model.ItemImage{ItemID: item.ID, ImageData: "/uploads/gallery/one.gif"}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	art := fmt.Sprintf("/api/v1/items/%d/images/%d", item.ID, img.ID)
	for url, policy := range map[string]string{
		"/api/v1/icons/book":               immutableImageCache,
		"/emotes/basic/ok.gif":             publicImageCache,
		"/emotes/basic/ok.gif?v=2":         immutableImageCache,
		"/uploads/gallery/one.gif":         publicImageCache,
		art:                                publicImageCache,
		art + fmt.Sprintf("?v=%d", img.ID): immutableImageCache,
		art + "/download?watermark=false":  "private, max-age=300",
	} {
		first := performRequest(s.router, http.MethodGet, url, nil, "")
		etag := first.Header().Get("ETag")
		if first.Code != 200 || !bytes.Equal(first.Body.Bytes(), minimalGIF) || etag == "" || first.Header().Get("Cache-Control") != policy {
			t.Fatalf("first %s: %d %v %s", url, first.Code, first.Header(), first.Body)
		}
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("If-None-Match", "\"other\", W/"+strings.TrimPrefix(etag, "W/"))
		second := httptest.NewRecorder()
		s.router.ServeHTTP(second, req)
		if second.Code != 304 || second.Body.Len() != 0 || second.Header().Get("ETag") != etag || second.Header().Get("Cache-Control") != policy {
			t.Fatalf("conditional %s: %d %v", url, second.Code, second.Header())
		}
	}
	for _, url := range []string{"/uploads/missing.gif?v=1", "/emotes/missing.gif?v=1", art + "5?v=1"} {
		resp := performRequest(s.router, http.MethodGet, url, nil, "")
		if resp.Code != 404 || strings.Contains(resp.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("missing %s: %d %v", url, resp.Code, resp.Header())
		}
	}
}

func TestImageCacheOSSReusesObjectAcrossRequestsAndInvalidates(t *testing.T) {
	s := newTestServer(t, testutil.NewTestDB(t, &model.Item{}))
	store := &fakeOSSStore{bucket: "rpbox-cache", objects: make(map[string]fakeOSSObject)}
	var reads atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			reads.Add(1)
		}
		store.serveHTTP(w, r)
	}))
	defer backend.Close()
	configureFakeCommentImageOSS(s, backend.URL, store.bucket)
	file := "images/abcdef0123456789abcdef0123456789.gif"
	key := s.buildOSSKey(file, "")
	if err := s.uploadToOSS(key, minimalGIF, "image/gif"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, ct, err := s.readImageFromOSS(key)
			if err != nil || ct != "image/gif" || !bytes.Equal(data, minimalGIF) {
				t.Errorf("OSS read: %s %v", ct, err)
			}
		}()
	}
	wg.Wait()
	url := "/uploads/" + file
	resp := performRequest(s.router, http.MethodGet, url, nil, "")
	if resp.Code != 200 || resp.Header().Get("Cache-Control") != immutableImageCache || reads.Load() != 1 {
		t.Fatalf("expected one GET, got %d reads, response %d %v", reads.Load(), resp.Code, resp.Header())
	}
	if err := s.uploadToOSS(key, []byte("replacement"), "image/gif"); err != nil {
		t.Fatal(err)
	}
	resp = performRequest(s.router, http.MethodGet, url, nil, "")
	if resp.Body.String() != "replacement" || reads.Load() != 2 {
		t.Fatalf("replacement was not reloaded: %d %s", resp.Code, resp.Body)
	}
	if err := s.deleteFromOSS(key); err != nil {
		t.Fatal(err)
	}
	if resp := performRequest(s.router, http.MethodGet, url, nil, ""); resp.Code != 404 {
		t.Fatalf("deleted object was still visible: %d", resp.Code)
	}
}

func TestImageCacheAvatarTracksApprovalAndSource(t *testing.T) {
	db := testutil.NewTestDB(t, &model.User{})
	s := newTestServer(t, db)
	reviewed := time.Now()
	u := model.User{Username: "cache", Email: "cache@example.org", AvatarReviewStatus: "approved", AvatarReviewedAt: &reviewed}
	dir := filepath.Join(s.cfg.Storage.Path, "uploads")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		var data bytes.Buffer
		picture := image.NewGray(image.Rect(0, 0, 100, 100))
		picture.SetGray(0, 0, color.Gray{Y: uint8(100 * i)})
		if err := png.Encode(&data, picture); err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("%032x.png", i)
		if err := os.WriteFile(filepath.Join(dir, name), data.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
		u.Avatar = "/uploads/" + name
		if err := db.Save(&u).Error; err != nil {
			t.Fatal(err)
		}
		path := userAvatarURL("", u)
		u.UpdatedAt = u.UpdatedAt.Add(time.Hour)
		if userAvatarURL("", u) != path {
			t.Fatal("ordinary profile change invalidated approved avatar")
		}
		resp := performRequest(s.router, http.MethodGet, path, nil, "")
		if resp.Code != 200 || resp.Header().Get("Cache-Control") != immutableImageCache {
			t.Fatalf("avatar %d: %d %v", i, resp.Code, resp.Header())
		}
	}
	files, _ := filepath.Glob(filepath.Join(s.cfg.Storage.Path, "cache/images/*.jpg"))
	if len(files) != 2 {
		t.Fatalf("distinct sources shared a thumbnail: %v", files)
	}
	path := userAvatarURL("", u)
	if err := db.Model(&u).Update("avatar_review_status", "pending").Error; err != nil {
		t.Fatal(err)
	}
	if resp := performRequest(s.router, http.MethodGet, path, nil, ""); resp.Code != 404 {
		t.Fatalf("served thumbnail after approval revoked: %d", resp.Code)
	}
}
