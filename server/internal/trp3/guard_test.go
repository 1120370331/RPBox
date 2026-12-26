package trp3

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

const guardExport = "^1^T^N1^N1061^N2^SOak^N3^T^STY^SIT^SBA^T^SNA^SOak^t^SMD^T^SCB^SAuthor-Realm^SV^N7^t^t^N4^S2.3.5^t^^"

func TestGuardExport(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{guardExport, fixture} {
		r := Scan(raw, "", private)
		if r.Status != "pass" {
			e, err := ParseExport(raw)
			if err != nil {
				t.Fatal(err)
			}
			t.Fatalf("%+v: %v", r, inspect(context.Background(), e, r))
		}
		var record storedReport
		if err := json.Unmarshal([]byte(r.Stored()), &record); err != nil || !r.Verified || !ed25519.Verify(pub, record.message(), record.Signature) {
			t.Fatal("missing internal signature", err)
		}
		if reused := Scan(raw, r.Stored(), private); !reused.Verified || reused.Stored() != r.Stored() {
			t.Fatal("valid report not reused")
		}
		modified := strings.Replace(r.Stored(), `"pass"`, `"high"`, 1)
		if next := Scan(raw, modified, private); !next.Verified || next.Status != "pass" {
			t.Fatal("altered report reused")
		}
		// Whitespace is ignored by TRP3, but the private report binds the exact bytes.
		if next := Scan(raw+"\n", r.Stored(), private); !next.Verified || next.Hash == r.Hash || ed25519.Verify(pub, next.message(), record.Signature) {
			t.Fatal("old signature applied to a different export")
		}
		if unsigned := Scan(raw, r.Stored(), nil); unsigned.Verified || unsigned.Status != "pass" {
			t.Fatal("keyless review")
		}
	}
}

func TestGuardRisk(t *testing.T) {
	script := "^SUS^T^SSC^Suse^t^SSC^T^Suse^T^SST^T^S1^T^St^Slist^Se^T^N1^T^Sid^Sitem_add^Sargs^T^N1^SOak^N2^S128^t^t^N2^T^Sid^Srun_workflow^Sargs^T^N1^So^N2^Suse^t^t^t^t^t^t^t"
	bad := strings.Replace(guardExport, "^SBA", script+"^SBA", 1)
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := Scan(bad, Scan(guardExport, "", key).Stored(), key)
	if r.Status != "high" || len(r.Findings) != 2 {
		t.Fatalf("%+v", r)
	}
	if Scan("invalid", r.Stored(), key).Status != "error" {
		t.Fatal("invalid")
	}
	if Scan(strings.Replace(bad, "^Suse^t^SSC", "^Sother^t^SSC", 1), "", key).Status != "pass" {
		t.Fatal("draft")
	}
	legacy := strings.Replace(bad, "^SCB", "^SRPBOX_SIGNATURE^Suntrusted^SCB", 1)
	if Scan(legacy, "", key).Status != "high" {
		t.Fatal("metadata must not affect risk detection")
	}
}
