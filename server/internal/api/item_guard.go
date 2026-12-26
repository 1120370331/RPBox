package api

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"log"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/trp3"
)

// Local development can run unsigned. An unreadable key never silently rotates.
func itemSigningKey() ed25519.PrivateKey {
	file := os.Getenv("RPBOX_ITEM_SIGNING_KEY_FILE")
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err == nil {
		block, _ := pem.Decode(data)
		if block != nil && block.Type == "PRIVATE KEY" {
			parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if key, ok := parsed.(ed25519.PrivateKey); ok && err == nil {
				return key
			}
		}
	}
	log.Print("[ItemGuard] signing unavailable: invalid or missing key")
	return nil
}

// Only a fixed domain-separated readiness proof, never caller-supplied content.
func (s *Server) itemSigningInfo(c *gin.Context) {
	if len(s.itemKey) != ed25519.PrivateKeySize {
		c.JSON(503, gin.H{"error": "签发服务未配置"})
		return
	}
	c.JSON(200, gin.H{"public_key": hex.EncodeToString(s.itemKey.Public().(ed25519.PublicKey)),
		"proof": hex.EncodeToString(ed25519.Sign(s.itemKey, []byte("RPBox/item-key/v1")))})
}

func scanPlayerCode(kind, code, previous string) *trp3.Report {
	if kind != "item" && kind != "game" {
		return nil
	}
	return trp3.Scan(code, previous)
}

var errStaleGuard = errors.New("道具内容或扫描结果已变更，请刷新审核列表后复核")

func checkReview(report *trp3.Report, req ReviewRequest) error {
	if report != nil && req.Action == "approve" &&
		(req.ScanHash != "" && req.ScanHash != report.Hash ||
			(report.Status == "high" || report.Status == "review") && req.ScanHash == "") {
		return errStaleGuard
	}
	return nil
}

func (s *Server) itemDistributionCode(item model.Item, pairing string) string {
	if len(pairing) != 128 || len(s.itemKey) != ed25519.PrivateKeySize ||
		!item.IsPublic || item.Status != "published" || item.ReviewStatus != "approved" {
		return item.ImportCode
	}
	report := scanPlayerCode(item.Type, item.ImportCode, item.GuardReport)
	if report == nil {
		return item.ImportCode
	}
	if stored := report.Stored(); stored != item.GuardReport {
		// Backfill legacy releases without modifying the edit timestamp or a newer version.
		result := database.DB.Model(&model.Item{}).Where("id = ? AND import_code = ? AND status = ? AND review_status = ? AND is_public = ?", item.ID, item.ImportCode, "published", "approved", true).UpdateColumn("guard_report", stored)
		if result.Error != nil || result.RowsAffected != 1 {
			return item.ImportCode
		}
	}
	code, err := report.Issue(s.itemKey, item.ImportCode, item.ID, item.AuthorID, pairing)
	if err != nil {
		return item.ImportCode
	}
	return code
}
