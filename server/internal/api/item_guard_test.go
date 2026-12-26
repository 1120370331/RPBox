package api

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/testutil"
)

func TestGuardModerationDistribution(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sign.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RPBOX_ITEM_SIGNING_KEY_FILE", path)
	db := testutil.NewTestDB(t, &model.User{}, &model.Item{}, &model.ItemPendingEdit{}, &model.ItemDownload{}, &model.UserActivityLog{}, &model.Notification{}, &model.ItemTag{}, &model.ItemFollow{}, &model.AdminActionLog{}, &model.UserHiddenContent{}, &model.UserBlock{}, &model.ItemUpdateSource{})
	author := model.User{Username: "author", Email: "author@example.test", PassHash: "hash"}
	mod := model.User{Username: "mod", Email: "review@example.test", PassHash: "hash", Role: "moderator"}
	if err := db.Create(&[]*model.User{&author, &mod}).Error; err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, db)
	a, m := newTestToken(t, author), newTestToken(t, mod)
	req := func(method, uri, token string, body any, status int) string {
		t.Helper()
		res := performRequest(s.router, method, "/api/v1"+uri, body, token)
		if res.Code != status {
			t.Fatalf("%s: %d %s", uri, res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	req(http.MethodGet, "/item-signing", "", nil, 404)
	payload := map[string]any{"name": "Oak", "type": "item", "status": "published", "import_code": oldPlayerExport}
	created := req("POST", "/items", a, payload, 201)
	if strings.Contains(created, "guard") || strings.Contains(created, "scanned_at") {
		t.Fatal("private report leaked")
	}
	var item model.Item
	if err := db.First(&item).Error; err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprint(item.ID)
	download := "/items/" + id + "/download"
	req("POST", download, m, nil, 404)
	req("GET", "/moderator/review/items", a, nil, 403)
	queue := req("GET", "/moderator/review/items", m, nil, 200)
	if !strings.Contains(queue, codeHash(oldPlayerExport)) || !strings.Contains(queue, "scanned_at") ||
		!strings.Contains(queue, `"signature_verified":true`) || strings.Contains(queue, `"signature":`) {
		t.Fatal(queue)
	}
	review := "/moderator/review/items/" + id
	req("POST", review, m, map[string]string{"action": "approve", "scan_hash": "obsolete"}, 409)
	req("POST", review, m, map[string]string{"action": "approve", "scan_hash": codeHash(oldPlayerExport)}, 200)
	get := func(body any) string {
		data := req("POST", download, a, body, 200)
		if strings.Contains(data, "scanned_at") || strings.Contains(data, "guard") || strings.Contains(data, "signature") {
			t.Fatal("private report leaked")
		}
		var envelope struct {
			Data struct {
				Code string `json:"import_code"`
			}
		}
		if err := json.Unmarshal([]byte(data), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data.Code
	}
	x := get(nil)
	if x != oldPlayerExport || x != get(map[string]string{"pairing": strings.Repeat("b", 128)}) {
		t.Fatal("download changed the author's export")
	}
	var unchanged model.Item
	if err := db.First(&unchanged, item.ID).Error; err != nil || unchanged.ImportCode != oldPlayerExport || !strings.Contains(unchanged.GuardReport, `"signature":`) {
		t.Fatal("expected separate private review record")
	}
	risky := strings.Replace(oldPlayerExport, "^SBA", "^SUS^T^SSC^Suse^t^SSC^T^Suse^T^SST^T^S1^T^St^Slist^Se^T^N1^T^Sid^Srun_workflow^Sargs^T^N1^So^N2^Suse^t^t^t^t^t^t^t^SBA", 1)
	req("PUT", "/items/"+id, a, map[string]any{"import_code": risky}, 200)
	queue = req("GET", "/moderator/review/item-edits", m, nil, 200)
	if !strings.Contains(queue, "工作流无条件递归") {
		t.Fatal(queue)
	}
	if get(nil) != x {
		t.Fatal("pending leaked")
	}
	var edit model.ItemPendingEdit
	if err := db.First(&edit).Error; err != nil {
		t.Fatal(err)
	}
	decision := fmt.Sprintf("/moderator/review/item-edits/%d", edit.ID)
	req("POST", decision, m, map[string]string{"action": "approve"}, 409)
	req("POST", decision, m, map[string]string{"action": "approve", "scan_hash": codeHash(risky)}, 200)
	if get(nil) != risky {
		t.Fatal("modified high-risk release")
	}
}
