package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/testutil"
	"github.com/rpbox/server/internal/trp3"
)

const oldPlayerExport = "^1^T^N1^N1061^N2^SOak^N3^T^STY^SIT^SBA^T^SNA^SOak^t^SMD^T^SCB^SAuthor-Realm^SV^N7^StV^N1061^SdV^S2.3.5^t^t^N4^S2.3.5^t^^"
const privateSource = `TRP3_Extended_ImpExport = { id = "Oak", version = 1061, object = { TY = "IT", BA = { NA = "PRIVATE author copy" }, MD = { CB = "Author-Realm", V = 9 } } }`

func TestItemUpdateLooksUpNewReleaseBuild(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("ref") != "2.4.0" || !strings.HasSuffix(r.URL.Path, "/totalRP3_Extended/Main.lua") {
			t.Errorf("unexpected release path %s", r.URL)
		}
		fmt.Fprintln(w, "Globals.extended_version = 1078;")
	}))
	defer upstream.Close()
	s := &Server{cfg: testutil.NewTestConfig(t), trp3LatestCacheUntil: time.Now().Add(time.Hour), trp3LatestCache: &TRP3LatestResponse{Addons: []TRP3AddonLatestInfo{{ID: "total-rp-3-extended", LatestVersion: "2.4.0"}}}}
	s.cfg.TRP3Addons.GitHubAPIBaseURL = upstream.URL
	for i := 0; i < 2; i++ {
		target, err := s.itemUpdateTarget(context.Background())
		if err != nil || target.Build != 1078 || target.Release != "2.4.0" {
			t.Fatal(target, err)
		}
	}
	if calls != 1 {
		t.Fatalf("expected cached build, got %d queries", calls)
	}
	s.trp3LatestCache.Addons[0].fallback = true
	if _, err := s.itemUpdateTarget(context.Background()); err == nil {
		t.Fatal("offered an unverified fallback release")
	}
}

func TestItemAutoUpdateAuthorReviewLifecycle(t *testing.T) {
	db := testutil.NewTestDB(t, &model.User{}, &model.Item{}, &model.ItemPendingEdit{}, &model.ItemUpdateSource{}, &model.ItemUpdateProposal{}, &model.Notification{}, &model.ItemFollow{}, &model.ItemDownload{}, &model.UserActivityLog{}, &model.ItemTag{})
	author := model.User{Username: "author", Email: "a@example.test", PassHash: "h"}
	mod := model.User{Username: "mod", Email: "m@example.test", Role: "moderator", PassHash: "h"}
	if err := db.Create(&[]*model.User{&author, &mod}).Error; err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, db)
	release := func(version string) {
		server.trp3LatestCache = &TRP3LatestResponse{Addons: []TRP3AddonLatestInfo{{ID: "total-rp-3-extended", LatestVersion: version}}}
		server.trp3LatestCacheUntil = time.Now().Add(time.Hour)
	}
	release("2.3.6")
	token, other := newTestToken(t, author), newTestToken(t, mod)
	call := func(method, path, auth string, body any, status int) string {
		t.Helper()
		res := performRequest(server.router, method, "/api/v1"+path, body, auth)
		if res.Code != status {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		return res.Body.String()
	}
	scan := func() {
		t.Helper()
		if err := server.scanItemUpdates(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
	}
	checkCount := func(m any, want int64) {
		t.Helper()
		var n int64
		if err := db.Model(m).Count(&n).Error; err != nil || n != want {
			t.Fatalf("%T: count=%d want %d: %v", m, n, want, err)
		}
	}
	settings := map[string]any{"enabled": true, "source": privateSource}
	create := map[string]any{"name": "Oak", "type": "item", "status": "draft", "import_code": oldPlayerExport, "auto_update": settings}
	body := call("POST", "/items", token, create, 201)
	if strings.Contains(body, "PRIVATE") {
		t.Fatal("full source leaked on create")
	}
	var item model.Item
	if err := db.First(&item).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/items/%d", item.ID)
	call("PUT", path, token, map[string]string{"import_code": strings.Replace(oldPlayerExport, "^SOak", "^SMismatch", 1)}, 400)
	scan()
	checkCount(&model.Notification{}, 0)
	call("PUT", path, other, map[string]any{"auto_update": settings}, 403)
	// Publish the fixture and make sure a non-enrolled sibling gets no proposal.
	db.Model(&item).Updates(map[string]any{"status": "published", "review_status": "approved", "is_public": false, "enable_watermark": false})
	sibling := model.Item{Name: "Other", AuthorID: author.ID, Type: "item", ImportCode: oldPlayerExport, Status: "published", ReviewStatus: "approved"}
	if err := db.Create(&sibling).Error; err != nil {
		t.Fatal(err)
	}
	scan()
	scan()
	if err := server.scanItemUpdates(context.Background(), item.ID); err != nil {
		t.Fatal(err)
	}
	checkCount(&model.Notification{}, 1)
	checkCount(&model.ItemPendingEdit{}, 0)
	var note model.Notification
	if err := db.First(&note).Error; err != nil || note.UserID != author.ID || note.TargetType != "item_update" {
		t.Fatal(note, err)
	}
	previewPath := fmt.Sprintf("/item-updates/%d", note.TargetID)
	call("GET", previewPath, other, nil, 404)
	confirmed := map[string]any{"confirmed": true}
	call("POST", previewPath+"/submit", other, confirmed, 404)
	call("POST", previewPath+"/submit", token, map[string]any{}, 400)
	release("2.3.7")
	call("POST", previewPath+"/submit", token, confirmed, 409)
	scan()
	checkCount(&model.Notification{}, 2)
	var newest model.Notification
	if err := db.Order("id DESC").Take(&newest).Error; err != nil {
		t.Fatal(err)
	}
	previewPath = fmt.Sprintf("/item-updates/%d", newest.TargetID)
	var preview struct {
		Code    string `json:"import_code"`
		Release string
	}
	if err := json.Unmarshal([]byte(call("GET", previewPath, token, nil, 200)), &preview); err != nil {
		t.Fatal(err)
	}
	decoded, err := trp3.ParseExport(preview.Code)
	if err != nil || decoded.Revision != 10 || preview.Release != "2.3.7" {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	download := func() string {
		var res struct {
			Data struct {
				Code string `json:"import_code"`
			}
		}
		if err := json.Unmarshal([]byte(call("POST", path+"/download", token, nil, 200)), &res); err != nil {
			t.Fatal(err)
		}
		return res.Data.Code
	}
	if download() != oldPlayerExport {
		t.Fatal("preview changed live download")
	}
	call("PUT", path, token, map[string]string{"name": "manual edit"}, 200)
	call("POST", previewPath+"/submit", token, confirmed, 409)
	var pending model.ItemPendingEdit
	if err := db.First(&pending).Error; err != nil || pending.Name != "manual edit" {
		t.Fatal(pending, err)
	}
	db.Delete(&pending)
	call("POST", previewPath+"/submit", token, confirmed, 200)
	call("POST", previewPath+"/submit", token, confirmed, 200)
	checkCount(&model.ItemPendingEdit{}, 1)
	if download() != oldPlayerExport {
		t.Fatal("submitted code became public before review")
	}
	pending = model.ItemPendingEdit{}
	if err := db.First(&pending).Error; err != nil || pending.ImportCode != preview.Code || pending.IsPublic || pending.EnableWatermark {
		t.Fatal("review snapshot mismatch", err)
	}
	db.Model(&item).Update("description", "concurrent moderator correction")
	call("POST", fmt.Sprintf("/moderator/review/item-edits/%d", pending.ID), other, map[string]string{"action": "approve"}, 200)
	if download() != preview.Code {
		t.Fatal("approved download differs from tested bytes")
	}
	if err := db.First(&item, item.ID).Error; err != nil || item.Description != "concurrent moderator correction" || item.IsPublic {
		t.Fatal("approval overwrote unrelated changes", err)
	}
	scan()
	checkCount(&model.Notification{}, 2)
	call("PUT", path, token, map[string]any{"auto_update": map[string]bool{"enabled": false}}, 200)
	checkCount(&model.ItemUpdateSource{}, 0)
	call("GET", previewPath, token, nil, 404)
	checkCount(&model.ItemPendingEdit{}, 0)
}
