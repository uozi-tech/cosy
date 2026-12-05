package logintake

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Spool layout: <SpoolDir>/store-<first 16 hex of sha256(store ID)>/, one
// file per batch named <created unix nano>-<instance>-<first seq>-<lines>.json.gz
// (zero-padded so names sort by age). A file is exactly a request body, so a
// resend after a restart is the same lines under the same instance and seq.
// The token is never written: it is read from the configuration on resend.
const (
	spoolSuffix      = ".json.gz"
	quarantineSuffix = ".bad"
	tmpPrefix        = ".tmp-"
	maxQuarantined   = 8
	staleTmpAge      = 10 * time.Minute
)

var errSpoolFull = errors.New("spool full")

type spoolFile struct {
	name  string
	size  int64
	lines int64
}

type spool struct {
	dir    string
	limit  int64
	stream *Stream

	mu      sync.Mutex
	files   []spoolFile
	bytes   int64
	sending string
	stamp   int64
}

func storeDirName(storeID string) string {
	sum := sha256.Sum256([]byte(storeID))
	return "store-" + hex.EncodeToString(sum[:8])
}

func openSpool(base, storeID string, limit int64, s *Stream) (*spool, error) {
	_, statErr := os.Stat(base)
	dir := filepath.Join(base, storeDirName(storeID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// MkdirAll's mode is filtered by the umask and leaves existing
	// directories alone; batches hold audit records, so tighten what this
	// process owns.
	if os.IsNotExist(statErr) {
		_ = os.Chmod(base, 0o700)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	sp := &spool{dir: dir, limit: limit, stream: s}
	if err := sp.scan(); err != nil {
		return nil, err
	}
	return sp, nil
}

func parseSpoolName(name string) (lines int64, ok bool) {
	if !strings.HasSuffix(name, spoolSuffix) || strings.HasPrefix(name, ".") {
		return 0, false
	}
	parts := strings.Split(strings.TrimSuffix(name, spoolSuffix), "-")
	if len(parts) < 4 {
		return 0, false
	}
	for _, p := range []string{parts[0], parts[len(parts)-2], parts[len(parts)-1]} {
		if _, err := strconv.ParseUint(p, 10, 63); err != nil {
			return 0, false
		}
	}
	n, _ := strconv.ParseInt(parts[len(parts)-1], 10, 64)
	return n, true
}

// scan picks up what earlier instances left: their batches to resend, and
// temporary files of a write that never reached its rename.
func (sp *spool) scan() error {
	entries, err := os.ReadDir(sp.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, tmpPrefix) {
			// Young temporary files may belong to another live process
			// sharing the directory.
			if time.Since(info.ModTime()) > staleTmpAge {
				_ = os.Remove(filepath.Join(sp.dir, name))
			}
			continue
		}
		if lines, ok := parseSpoolName(name); ok {
			sp.files = append(sp.files, spoolFile{name: name, size: info.Size(), lines: lines})
			sp.bytes += info.Size()
		}
	}
	sort.Slice(sp.files, func(i, j int) bool { return sp.files[i].name < sp.files[j].name })
	return nil
}

func (sp *spool) usage() (files, bytes int64) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return int64(len(sp.files)), sp.bytes
}

// write stores one batch atomically: a temporary file in the same directory,
// synced, then renamed, so a crash leaves either the whole file or none.
// When the spool goes over its limit the oldest files are evicted (never the
// one being sent); evicted reports their lines.
func (sp *spool) write(storeID string, src Source, lines []Line, body []byte) (evicted int64, err error) {
	if len(lines) == 0 {
		return 0, nil
	}
	if body == nil {
		body, _, err = encodeBatch(storeID, src, lines)
		if err != nil {
			return 0, err
		}
	}
	size := int64(len(body))
	if size > sp.limit {
		return 0, errSpoolFull
	}

	// Names must sort in write order even if the wall clock steps back.
	sp.mu.Lock()
	sp.stamp = max(time.Now().UnixNano(), sp.stamp+1)
	stamp := sp.stamp
	sp.mu.Unlock()
	name := fmt.Sprintf("%020d-%s-%020d-%d%s", stamp, src.Instance, lines[0].Seq, len(lines), spoolSuffix)

	tmp, err := os.CreateTemp(sp.dir, tmpPrefix+"*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	if err := writeAndSync(tmp, body); err != nil {
		_ = os.Remove(tmpName)
		return 0, err
	}
	if err := os.Rename(tmpName, filepath.Join(sp.dir, name)); err != nil {
		_ = os.Remove(tmpName)
		return 0, err
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.files = append(sp.files, spoolFile{name: name, size: size, lines: int64(len(lines))})
	sort.Slice(sp.files, func(i, j int) bool { return sp.files[i].name < sp.files[j].name })
	sp.bytes += size
	sp.stream.spooledBatches.Add(1)
	for i := 0; sp.bytes > sp.limit && i < len(sp.files); {
		f := sp.files[i]
		if f.name == sp.sending || f.name == name {
			i++
			continue
		}
		_ = os.Remove(filepath.Join(sp.dir, f.name))
		sp.files = append(sp.files[:i], sp.files[i+1:]...)
		sp.bytes -= f.size
		evicted += f.lines
	}
	return evicted, nil
}

func writeAndSync(f *os.File, body []byte) error {
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// next loads the oldest spooled batch. A file that cannot be read back as a
// batch of this store is moved aside, so it never blocks the files after it.
func (sp *spool) next(storeID string) *job {
	for {
		sp.mu.Lock()
		if len(sp.files) == 0 {
			sp.sending = ""
			sp.mu.Unlock()
			return nil
		}
		f := sp.files[0]
		sp.sending = f.name
		sp.mu.Unlock()

		path := filepath.Join(sp.dir, f.name)
		body, b, err := readSpoolFile(path, storeID)
		if err == nil {
			return &job{source: b.Source, file: f.name, parts: []part{{lines: b.Lines, body: body}}}
		}
		if errors.Is(err, os.ErrNotExist) {
			// Another process sharing the directory sent it.
			sp.forget(f.name)
			continue
		}
		sp.quarantine(f, err)
	}
}

func readSpoolFile(path, storeID string) ([]byte, *Batch, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.Size() > MaxWireBytes {
		return nil, nil, fmt.Errorf("%d bytes, over the intake limit", info.Size())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("not gzip: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(zr, MaxBodyBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("truncated: %w", err)
	}
	if len(raw) > MaxBodyBytes {
		return nil, nil, errors.New("inflates past the intake limit")
	}
	var b Batch
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, nil, fmt.Errorf("not a batch: %w", err)
	}
	switch {
	case b.LogStoreID != storeID:
		return nil, nil, errors.New("batch of another log store")
	case b.Source.Instance == "" || b.Source.Host == "" || b.Source.Service == "":
		return nil, nil, errors.New("batch without instance, host or service")
	case len(b.Lines) == 0 || len(b.Lines) > MaxLines:
		return nil, nil, fmt.Errorf("%d lines", len(b.Lines))
	}
	for _, l := range b.Lines {
		if l.TimeUnixNano <= 0 || l.Seq < 0 {
			return nil, nil, errors.New("line with a non-positive time or negative seq")
		}
	}
	return body, &b, nil
}

func (sp *spool) forget(name string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for i, f := range sp.files {
		if f.name == name {
			sp.files = append(sp.files[:i], sp.files[i+1:]...)
			sp.bytes -= f.size
			break
		}
	}
	if sp.sending == name {
		sp.sending = ""
	}
}

func (sp *spool) remove(name string) {
	_ = os.Remove(filepath.Join(sp.dir, name))
	sp.forget(name)
}

// quarantine renames a bad file to *.bad and keeps only the newest few, so
// they stay for inspection without growing the directory forever.
func (sp *spool) quarantine(f spoolFile, cause error) {
	sp.forget(f.name)
	src := filepath.Join(sp.dir, f.name)
	if err := os.Rename(src, src+quarantineSuffix); err != nil {
		_ = os.Remove(src)
	}
	sp.stream.quarantined.Add(1)
	sp.stream.diag.limited("quarantine", "set aside unreadable spool file %s: %v", f.name, cause)

	entries, err := os.ReadDir(sp.dir)
	if err != nil {
		return
	}
	var bad []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), quarantineSuffix) {
			bad = append(bad, e.Name())
		}
	}
	sort.Strings(bad)
	for len(bad) > maxQuarantined {
		_ = os.Remove(filepath.Join(sp.dir, bad[0]))
		bad = bad[1:]
	}
}
