package trp3

import (
	"errors"
	"strings"
	"testing"
)

// Produced independently with AceSerializer and LibDeflate-compatible encoding.
const fixture = "!144Ukimquq0VidUj(OEJ2yHxbNLa2mWkjGIjOKCTBn)dwzRD(NLVdz9bdmndZHdn0rXqXmEMHskXg)jkz0rKBJTyjgE8kegEEV)wFiqLy9Y40ICc7v9W52rBR81nefuMtuwqKMKLmLql(HwjC7iw5ik9QpE3quFuRA91eDA1LUVQKh1yp1prM8hLs(g"

func TestPlayerExportRoundTrip(t *testing.T) {
	player, err := ParseExport(fixture)
	if err != nil {
		t.Fatal(err)
	}
	source, err := ParseSource(`TRP3_Extended_ImpExport = {["id"]="Oak", ["object"]={TY="IT",BA={NA="private"}, MD={CB="Author-Realm",V=11}}}`)
	if err != nil {
		t.Fatal(err)
	}
	code, err := player.Upgrade(source, 1063, "2.3.7")
	if err != nil {
		t.Fatal(err)
	}
	next, err := ParseExport(code)
	if err != nil {
		t.Fatal(err)
	}
	if next.Root != player.Root || next.Creator != player.Creator || next.Revision != 12 || next.build != 1063 || next.savedBuild != 1063 || next.meta["^SdV"] != "^S2.3.7" || next.tuple["^N4"] != "^S2.3.7" {
		t.Fatal("incorrect target or identity")
	}
	for key, old := range player.class {
		if key != "^SMD" && next.class[key] != old {
			t.Fatalf("player field %s changed", key)
		}
	}
	if _, err := next.Upgrade(source, 1063, "2.3.7"); !errors.Is(err, ErrCurrent) {
		t.Fatal("repeated offer", err)
	}
	if _, err := next.Upgrade(source, 1062, "2.3.6"); !errors.Is(err, ErrCurrent) {
		t.Fatal("downgrade", err)
	}
	if _, err := next.Upgrade(Identity{Root: "different", Creator: source.Creator}, 1064, "2.3.8"); err == nil {
		t.Fatal("accepted different root")
	}
}

func TestRejectIncompleteItemSources(t *testing.T) {
	for _, bad := range []string{"!bad", fixture[:len(fixture)/2], "^1^T^t^^", "return 42", `TRP3_Extended_ImpExport = {id="Oak",object={TY="IT",BA={},MD={CB="Author-Realm", V=1},value=loadstring("x")}}`, strings.Repeat("^T", 150)} {
		if _, err := ParseSource(bad); err == nil {
			t.Fatal("accepted invalid source")
		}
	}
}
