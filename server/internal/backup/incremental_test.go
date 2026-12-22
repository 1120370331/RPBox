package backup

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/rpbox/server/internal/config"
)

type memoryStore struct {
	data     map[string][]byte
	fail     string
	modified map[string]time.Time
}

func (s memoryStore) PutObject(k string, r io.Reader, _ ...oss.Option) error {
	if s.fail != "" && strings.Contains(k, s.fail) {
		return errors.New("upload interrupted")
	}
	if _, ok := s.data[k]; ok {
		return errors.New("overwrite")
	}
	d, err := io.ReadAll(r)
	s.data[k] = d
	return err
}
func (s memoryStore) GetObject(k string, _ ...oss.Option) (io.ReadCloser, error) {
	d, ok := s.data[k]
	if !ok {
		return nil, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(d)), nil
}
func (s memoryStore) GetObjectDetailedMeta(k string, _ ...oss.Option) (http.Header, error) {
	d, ok := s.data[k]
	if !ok {
		return nil, oss.ServiceError{StatusCode: 404}
	}
	h := http.Header{}
	h.Set("Content-Length", strconv.Itoa(len(d)))
	h.Set(oss.HTTPHeaderOssCRC64, strconv.FormatUint(crc64.Checksum(d, crcTable), 10))
	return h, nil
}
func (s memoryStore) ListObjects(_ ...oss.Option) (oss.ListObjectsResult, error) {
	var page oss.ListObjectsResult
	for k, data := range s.data {
		page.Objects = append(page.Objects, oss.ObjectProperties{Key: k, Size: int64(len(data)), LastModified: s.modified[k]})
	}
	return page, nil
}
func (s memoryStore) DeleteObject(k string, _ ...oss.Option) error { delete(s.data, k); return nil }

func TestSevenDayWindowPreservesSharedBlocksAndRestoresEveryDay(t *testing.T) {
	const prefix = "prod/rpbox/incremental-v1/"
	b := memoryStore{data: map[string][]byte{}, modified: map[string]time.Time{}}
	start := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	var names [8]string
	var payloads [8][]byte
	for i := range names {
		at := start.AddDate(0, 0, i)
		names[i] = "rpbox_" + at.Format("20060102_150405Z") + ".dump.json"
		// The oldest kept day reuses a block from the expired baseline, and
		// no newer day references it. Checking only the latest would lose it.
		payloads[i] = []byte(fmt.Sprintf("data for day %d", max(1, i)))
		if _, err := writeSnapshot(b, prefix, names[i], bytes.NewReader(payloads[i])); err != nil {
			t.Fatal(err)
		}
		for k := range b.data {
			if _, ok := b.modified[k]; !ok {
				b.modified[k] = at
			}
		}
	}
	orphan := prefix + "blocks/" + strings.Repeat("b", 64)
	b.data[orphan] = []byte("unreferenced")
	b.modified[orphan] = start
	cutoff := start.AddDate(0, 0, 7-config.DefaultBackupRetentionDays)
	first, err := readSnapshot(b, prefix, names[1])
	if err != nil {
		t.Fatal(err)
	}
	key := prefix + "blocks/" + first.Blocks[0]
	original := b.data[key]
	if !b.modified[key].Equal(start) {
		t.Fatal("test requires an old shared block")
	}
	delete(b.data, key)
	if err := pruneSnapshots(b, prefix, names[7], cutoff); err == nil || b.data[orphan] == nil || b.data[prefix+"snapshots/"+names[0]] == nil {
		t.Fatal("a missing reference must stop cleanup before deletion")
	}
	b.data[key] = original
	if err := pruneSnapshots(b, prefix, names[7], cutoff); err != nil {
		t.Fatal(err)
	}
	if b.data[orphan] != nil || b.data[prefix+"snapshots/"+names[0]] != nil {
		t.Fatal("expired objects still present")
	}
	for i := 1; i < len(names); i++ {
		var recovered bytes.Buffer
		if err := unpackSnapshot(b, prefix, names[i], &recovered); err != nil || !bytes.Equal(recovered.Bytes(), payloads[i]) {
			t.Fatalf("recovery day %d failed: %v", i, err)
		}
	}
}

func TestIncrementalRoundTripAndRetention(t *testing.T) {
	b := memoryStore{data: map[string][]byte{}}
	first, second := "rpbox_20261212_000000Z.dump.json", "rpbox_20261213_000000Z.dump.json"
	data := make([]byte, 24<<20)
	_, _ = rand.New(rand.NewSource(123)).Read(data)
	total, err := writeSnapshot(b, "v1/", first, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	edited := append([]byte("inserted in header"), data...)
	delta, err := writeSnapshot(b, "v1/", second, bytes.NewReader(edited))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("initial=%d changed=%d", total, delta)
	if delta <= 0 || delta >= total/2 {
		t.Fatalf("failed to reuse unchanged data: %d/%d", delta, total)
	}
	b.data["legacy.dump"] = []byte("keep")
	if err = pruneSnapshots(b, "v1/", second, time.Now()); err != nil {
		t.Fatal(err)
	}
	if b.data["v1/snapshots/"+first] != nil || b.data["legacy.dump"] == nil {
		t.Fatal("wrong retention scope")
	}
	var got bytes.Buffer
	if err = unpackSnapshot(b, "v1/", second, &got); err != nil || !bytes.Equal(got.Bytes(), edited) {
		t.Fatalf("restore: %v", err)
	}
	m, err := readSnapshot(b, "v1/", second)
	if err != nil {
		t.Fatal(err)
	}
	b.data["v1/blocks/"+m.Blocks[0]][5] ^= 1
	if err = unpackSnapshot(b, "v1/", second, io.Discard); err == nil {
		t.Fatal("accepted corrupt block")
	}
	if _, err = writeSnapshot(b, "v1/", first, bytes.NewReader(edited)); err == nil {
		t.Fatal("accepted corrupt remote block")
	}
	if b.data["v1/snapshots/"+first] != nil {
		t.Fatal("published incomplete snapshot")
	}
}
func TestIncrementalFailureCannotPublishOrPrune(t *testing.T) {
	b := memoryStore{data: map[string][]byte{}, fail: "blocks/"}
	name := "rpbox_20261213_000000Z.dump.json"
	if _, err := writeSnapshot(b, "v1/", name, strings.NewReader("dump")); err == nil || len(b.data) != 0 {
		t.Fatal("failed write committed")
	}
	b.data["v1/snapshots/"+name] = []byte("broken")
	b.data["v1/blocks/"+strings.Repeat("a", 64)] = []byte("keep")
	if err := pruneSnapshots(b, "v1/", name, time.Now()); err == nil || len(b.data) != 2 {
		t.Fatal("pruned on missing references")
	}
}
