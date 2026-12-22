package backup

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	fastcdc "github.com/jotfs/fastcdc-go"
	"github.com/rpbox/server/internal/config"
)

// One scheduled writer per environment/database. Each manifest references
// immutable chunks directly, never a chain of older manifests.
type snapshotStore interface {
	PutObject(string, io.Reader, ...oss.Option) error
	GetObject(string, ...oss.Option) (io.ReadCloser, error)
	GetObjectDetailedMeta(string, ...oss.Option) (http.Header, error)
	ListObjects(...oss.Option) (oss.ListObjectsResult, error)
	DeleteObject(string, ...oss.Option) error
}

const maxBlock = 8 << 20
const maxManifest = 8 << 20

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var snapshotName = regexp.MustCompile("^[^/]+_[0-9]{8}_[0-9]{6}Z[.]dump[.]json$")
var crcTable = crc64.MakeTable(crc64.ECMA)

type snapshot struct {
	Version int
	SHA256  string
	Size    int64
	Blocks  []string
}

func listKeys(b snapshotStore, prefix string) ([]oss.ObjectProperties, error) {
	var objects []oss.ObjectProperties
	marker := ""
	for {
		page, err := b.ListObjects(oss.Prefix(prefix), oss.Marker(marker), oss.MaxKeys(1000))
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Objects {
			if strings.HasPrefix(obj.Key, prefix) {
				objects = append(objects, obj)
			}
		}
		if !page.IsTruncated {
			return objects, nil
		}
		if page.NextMarker <= marker {
			return nil, errors.New("invalid OSS pagination")
		}
		marker = page.NextMarker
	}
}

func (s *Service) snapshotPrefix() string { return s.ossBackupPrefix() + "incremental-v1/" }

func (s *Service) scheduleIncremental(interval time.Duration) {
	// Poll for due work. Use OSS commit time across restarts, including the first
	// transition from legacy dumps. A failed run retries after at most one hour.
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-timer.C:
		}
		timer.Reset(min(interval, time.Hour))
		b, err := s.getOSSBucket()
		if err != nil {
			log.Printf("[Backup] schedule: %v", err)
			continue
		}
		objects, err := listKeys(b, s.snapshotPrefix()+"snapshots/")
		if err != nil {
			log.Printf("[Backup] list snapshots: %v", err)
			continue
		}
		var last time.Time
		for _, o := range objects {
			if snapshotName.MatchString(path.Base(o.Key)) && o.LastModified.After(last) {
				last = o.LastModified
			}
		}
		if last.IsZero() {
			legacy, err := listKeys(b, s.ossBackupPrefix())
			if err != nil {
				log.Printf("[Backup] list prior dumps: %v", err)
				continue
			}
			for _, o := range legacy {
				if isBackupObject(o.Key) && o.LastModified.After(last) {
					last = o.LastModified
				}
			}
		}
		if remaining := time.Until(last.Add(interval)); remaining > 0 {
			log.Printf("[Backup] next incremental due %s", last.Add(interval).UTC().Format(time.RFC3339))
			timer.Reset(remaining)
			continue
		}
		s.RunOnce()
	}
}

func (s *Service) runIncremental() error {
	b, err := s.getOSSBucket()
	if err != nil {
		return err
	}
	file, key, err := s.dumpDatabase()
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(file); err != nil {
			log.Printf("[Backup] remove work file: %v", err)
		}
	}()
	if err := validateDump(file); err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	prefix := s.snapshotPrefix()
	name := path.Base(key) + ".json"
	uploaded, err := writeSnapshot(b, prefix, name, f)
	if err != nil {
		return err
	}
	log.Printf("[Backup] committed %s new compressed bytes=%d", name, uploaded)
	if days := s.retentionDays(); days > 0 {
		if err := pruneSnapshots(b, prefix, name, time.Now().UTC().AddDate(0, 0, -days)); err != nil {
			log.Printf("[Backup] retention cleanup stopped, preserving legacy dumps: %v", err)
			return nil
		}
		s.cleanupOSS()
	}
	return nil
}

// Only a missing object is an upload opportunity. Auth failures, timeouts
// and checksum mismatches must not overwrite an existing recovery point.
func storeVerified(b snapshotStore, key string, data []byte) (bool, error) {
	sum := crc64.Checksum(data, crcTable)
	meta, err := b.GetObjectDetailedMeta(key)
	if err == nil {
		return false, verifyObjectMeta(meta, int64(len(data)), sum)
	}
	var serviceErr oss.ServiceError
	if !errors.As(err, &serviceErr) || serviceErr.StatusCode != http.StatusNotFound {
		return false, err
	}
	// The production bucket defaults to cold storage. Manifests must be readable
	// for safe retention and shared blocks must be immediately restorable.
	if err = b.PutObject(key, bytes.NewReader(data), oss.ForbidOverWrite(true), oss.ObjectStorageClass(oss.StorageStandard)); err != nil {
		return false, err
	}
	meta, err = b.GetObjectDetailedMeta(key)
	if err != nil {
		return false, err
	}
	return true, verifyObjectMeta(meta, int64(len(data)), sum)
}

func writeSnapshot(b snapshotStore, prefix, name string, r io.Reader) (int64, error) {
	if !snapshotName.MatchString(name) {
		return 0, errors.New("invalid snapshot name")
	}
	whole := sha256.New()
	chunks, err := fastcdc.NewChunker(io.TeeReader(r, whole), fastcdc.Options{MinSize: 512 << 10, AverageSize: 2 << 20, MaxSize: maxBlock})
	if err != nil {
		return 0, err
	}
	m := snapshot{Version: 1}
	var uploaded int64
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	seen := make(map[string]bool)
	for {
		c, err := chunks.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return uploaded, err
		}
		buf.Reset()
		gz.Reset(&buf)
		if _, err = gz.Write(c.Data); err != nil {
			return uploaded, err
		}
		if err = gz.Close(); err != nil {
			return uploaded, err
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
		if !seen[hash] {
			added, err := storeVerified(b, prefix+"blocks/"+hash, buf.Bytes())
			if err != nil {
				return uploaded, fmt.Errorf("block %s: %w", hash, err)
			}
			if added {
				uploaded += int64(buf.Len())
			}
			seen[hash] = true
		}
		m.Blocks = append(m.Blocks, hash)
		m.Size += int64(c.Length)
	}
	if m.Size == 0 {
		return uploaded, errors.New("empty snapshot")
	}
	m.SHA256 = fmt.Sprintf("%x", whole.Sum(nil))
	data, err := json.Marshal(m)
	if err != nil {
		return uploaded, err
	}
	if len(data) > maxManifest {
		return uploaded, errors.New("snapshot manifest too large")
	}
	_, err = storeVerified(b, prefix+"snapshots/"+name, data)
	return uploaded, err
}

func fetch(b snapshotStore, key string, limit int64) ([]byte, error) {
	r, err := b.GetObject(key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("oversized snapshot object")
	}
	return data, nil
}

func readSnapshot(b snapshotStore, prefix, name string) (snapshot, error) {
	var m snapshot
	if !snapshotName.MatchString(name) {
		return m, errors.New("invalid snapshot filename")
	}
	data, err := fetch(b, prefix+"snapshots/"+name, maxManifest)
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if m.Version != 1 || len(m.Blocks) == 0 || m.Size <= 0 || !digestPattern.MatchString(m.SHA256) {
		return m, errors.New("invalid snapshot manifest")
	}
	for _, h := range m.Blocks {
		if !digestPattern.MatchString(h) {
			return m, errors.New("invalid block identifier")
		}
	}
	return m, nil
}

func unpackSnapshot(b snapshotStore, prefix, name string, w io.Writer) error {
	m, err := readSnapshot(b, prefix, name)
	if err != nil {
		return err
	}
	sum := sha256.New()
	var total int64
	for _, h := range m.Blocks {
		data, err := fetch(b, prefix+"blocks/"+h, maxBlock+65536)
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != h {
			return fmt.Errorf("block %s corrupt", h)
		}
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		n, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(gz, maxBlock+1))
		closeErr := gz.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if n > maxBlock || n <= 0 {
			return errors.New("invalid decompressed block length")
		}
		total += n
	}
	if total != m.Size || fmt.Sprintf("%x", sum.Sum(nil)) != m.SHA256 {
		return errors.New("restored dump integrity check failed")
	}
	return nil
}

// RestoreSnapshot rebuilds a verified pg_restore archive without touching a database.
func RestoreSnapshot(scfg *config.Config, name, output string) error {
	s := &Service{cfg: scfg}
	b, err := s.getOSSBucket()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = unpackSnapshot(b, s.snapshotPrefix(), name, f)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = validateDump(output)
	}
	if err != nil {
		return errors.Join(err, os.Remove(output))
	}
	return nil
}

// Read every retained manifest before deleting anything. Only this database's
// versioned namespace is eligible. Unreferenced recent uploads have a grace period.
func pruneSnapshots(b snapshotStore, prefix, current string, cutoff time.Time) error {
	objects, err := listKeys(b, prefix)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	blocks := make(map[string]time.Time)
	var expired []string
	found := false
	for _, o := range objects {
		name := strings.TrimPrefix(o.Key, prefix+"snapshots/")
		if name != o.Key {
			if !snapshotName.MatchString(name) {
				return errors.New("unknown snapshot format")
			}
			if name != current && !o.LastModified.After(cutoff) {
				expired = append(expired, o.Key)
				continue
			}
			m, err := readSnapshot(b, prefix, name)
			if err != nil {
				return err
			}
			if name == current {
				found = true
			}
			for _, h := range m.Blocks {
				keep[prefix+"blocks/"+h] = true
			}
		} else if h, ok := strings.CutPrefix(o.Key, prefix+"blocks/"); ok && digestPattern.MatchString(h) && o.Size > 0 {
			blocks[o.Key] = o.LastModified
		}
	}
	if !found {
		return errors.New("latest manifest missing from listing")
	}
	// A retained snapshot may need a block first uploaded well before the
	// cutoff. Keep every older recovery point if the listing is incomplete.
	for key := range keep {
		if _, ok := blocks[key]; !ok {
			return fmt.Errorf("retained snapshot references a missing or empty block: %s", key)
		}
	}
	for _, k := range expired {
		if err := b.DeleteObject(k); err != nil {
			return err
		}
	}
	for k, modified := range blocks {
		if !keep[k] && !modified.After(cutoff) {
			if err := b.DeleteObject(k); err != nil {
				return err
			}
		}
	}
	return nil
}
