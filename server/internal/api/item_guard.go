package api

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log"
	"os"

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

func (s *Server) scanPlayerCode(kind, code, previous string) *trp3.Report {
	if kind != "item" && kind != "game" {
		return nil
	}
	return trp3.Scan(code, previous, s.itemKey)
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
