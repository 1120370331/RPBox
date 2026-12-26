package trp3

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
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
		r := Scan(raw, "")
		if r.Status != "pass" {
			e, err := ParseExport(raw)
			if err != nil {
				t.Fatal(err)
			}
			t.Fatalf("%+v: %v", r, inspect(context.Background(), e, r))
		}
		issued, err := r.Issue(private, raw, 1, 2)
		if err != nil {
			t.Fatal(err)
		}
		e, err := ParseExport(issued)
		if err != nil {
			t.Fatal(err)
		}
		value, err := stringValue(e.meta["^S"+signatureField])
		if err != nil || !strings.HasPrefix(value, "rpbox2:1:2:") || e.class["^SRPBOX_RECEIPT"] != "" {
			t.Fatalf("signature not embedded in MD: %v", err)
		}
		last := strings.LastIndex(value, ":")
		if last < 0 {
			t.Fatal("missing receipt")
		}
		sig, _ := hex.DecodeString(value[last+1:])
		if !ed25519.Verify(pub, []byte(value[:last]), sig) || !strings.HasSuffix(value[:last], r.Digest) {
			t.Fatal("signature")
		}
		if _, err := r.Issue(private, raw+"x", 1, 2); err == nil {
			t.Fatal("substitution")
		}
		if Scan(issued, "").Status == "pass" {
			t.Fatal("resigned a receipt")
		}
	}
}

func TestGuardRisk(t *testing.T) {
	script := "^SUS^T^SSC^Suse^t^SSC^T^Suse^T^SST^T^S1^T^St^Slist^Se^T^N1^T^Sid^Sitem_add^Sargs^T^N1^SOak^N2^S128^t^t^N2^T^Sid^Srun_workflow^Sargs^T^N1^So^N2^Suse^t^t^t^t^t^t^t"
	bad := strings.Replace(guardExport, "^SBA", script+"^SBA", 1)
	r := Scan(bad, Scan(guardExport, "").Stored())
	if r.Status != "high" || len(r.Findings) != 2 {
		t.Fatalf("%+v", r)
	}
	if Scan("invalid", r.Stored()).Status != "error" {
		t.Fatal("invalid")
	}
	if Scan(strings.Replace(bad, "^Suse^t^SSC", "^Sother^t^SSC", 1), "").Status != "pass" {
		t.Fatal("draft")
	}
}
