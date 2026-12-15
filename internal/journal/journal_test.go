package journal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type faultFile struct {
	bytes.Buffer
	writeErr, syncErr, closeErr error
	short                       bool
	syncs, closes               int
}

func (f *faultFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	if f.short {
		return f.Buffer.Write(p[:len(p)-1])
	}
	return f.Buffer.Write(p)
}
func (f *faultFile) Sync() error  { f.syncs++; return f.syncErr }
func (f *faultFile) Close() error { f.closes++; return f.closeErr }

func TestAppendFailureCannotBeFollowedByAnotherLine(t *testing.T) {
	for _, kind := range []string{"write", "short", "sync"} {
		t.Run(kind, func(t *testing.T) {
			f := &faultFile{}
			problem := errors.New("injected disk failure")
			switch kind {
			case "write":
				f.writeErr = problem
			case "short":
				f.short = true
			case "sync":
				f.syncErr = problem
			}
			w := &Writer{f: f}
			if _, err := w.Append(map[string]any{"n": 1}); err == nil {
				t.Fatal("write/short write/sync failure accepted")
			}
			before := f.String()
			f.writeErr, f.syncErr, f.short = nil, nil, false
			if _, err := w.Append(map[string]any{"n": 2}); err == nil {
				t.Fatal("uncertain journal continued without restart")
			}
			if f.String() != before {
				t.Fatal("additional bytes written after uncertain commit")
			}
		})
	}
}

func TestAppendSyncsEachRecordAndReturnsExactBytes(t *testing.T) {
	f := &faultFile{}
	w := &Writer{f: f}
	for i := 1; i <= 3; i++ {
		line, err := w.Append(map[string]any{"n": i})
		if err != nil {
			t.Fatal(err)
		}
		if f.syncs != i || !bytes.HasSuffix(f.Bytes(), append(line, '\n')) {
			t.Fatalf("record %d not durably appended: %q, syncs=%d", i, f.Bytes(), f.syncs)
		}
	}
	if _, err := w.Append(make(chan int)); err == nil {
		t.Fatal("unserializable value accepted")
	}
	if f.syncs != 3 {
		t.Fatal("marshal error wrote to the file")
	}
	if _, err := w.Append(map[string]any{"n": 4}); err != nil {
		t.Fatal("pre-write validation failure should allow retry", err)
	}
}

func TestCloseReportsSyncFailureAndStillCloses(t *testing.T) {
	problem := errors.New("sync failed")
	f := &faultFile{syncErr: problem}
	if err := (&Writer{f: f}).Close(); !errors.Is(err, problem) || f.closes != 1 {
		t.Fatalf("error=%v, closes=%d", err, f.closes)
	}
}

func TestLastRecordRejectsTruncatedOrMalformedInputWithoutRewriting(t *testing.T) {
	// The last three are what a power loss can leave of unsynced lines:
	// zero bytes where lines were, with or without a line end.
	for _, raw := range []string{"{", "{}\n", "\n", "{\"stream_id\":\"s\"}\n", "null\n", "\x00\x00\x00", "{}\n\x00\x00", "\x00\x00\n"} {
		t.Run(raw, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "journal.jsonl")
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			w, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			if _, err := w.LastRecord("s"); err == nil {
				t.Fatal("invalid existing journal accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != raw {
				t.Fatal("invalid journal was changed")
			}
		})
	}
}

// Group commit: unsynced appends share one Sync.
func TestUnsyncedAppendsShareOneSync(t *testing.T) {
	f := &faultFile{}
	w := New(f, "")
	for i := 0; i < 3; i++ {
		line, err := w.AppendUnsynced(map[string]any{"n": i})
		if err != nil || !bytes.Contains(f.Bytes(), append(line, '\n')) {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if f.syncs != 0 {
		t.Fatalf("unsynced appends synced %d times", f.syncs)
	}
	if err := w.Sync(); err != nil || f.syncs != 1 {
		t.Fatalf("Sync: err=%v, syncs=%d, want one", err, f.syncs)
	}
}

// A failed Sync leaves it unknown which lines reached the disk: the journal
// stops, as after a failed synced append.
func TestSyncFailureStopsTheJournal(t *testing.T) {
	problem := errors.New("injected disk failure")
	f := &faultFile{}
	w := New(f, "")
	if _, err := w.AppendUnsynced(map[string]any{"n": 1}); err != nil {
		t.Fatal(err)
	}
	f.syncErr = problem
	if err := w.Sync(); !errors.Is(err, problem) {
		t.Fatalf("Sync error = %v", err)
	}
	f.syncErr = nil
	before := f.String()
	if _, err := w.AppendUnsynced(map[string]any{"n": 2}); err == nil {
		t.Fatal("append accepted after a failed sync")
	}
	if _, err := w.Append(map[string]any{"n": 3}); err == nil {
		t.Fatal("synced append accepted after a failed sync")
	}
	if err := w.Sync(); err == nil {
		t.Fatal("a later sync must not report success for lines of the failed one")
	}
	if f.String() != before {
		t.Fatal("bytes written after a failed sync")
	}
}

// A failed unsynced write stops the journal too.
func TestUnsyncedWriteFailureStopsTheJournal(t *testing.T) {
	for _, kind := range []string{"write", "short"} {
		t.Run(kind, func(t *testing.T) {
			f := &faultFile{writeErr: errors.New("injected disk failure")}
			if kind == "short" {
				f.writeErr, f.short = nil, true
			}
			w := New(f, "")
			if _, err := w.AppendUnsynced(map[string]any{"n": 1}); err == nil {
				t.Fatal("failed write accepted")
			}
			f.writeErr, f.short = nil, false
			if err := w.Sync(); err == nil {
				t.Fatal("sync reported success after a failed write")
			}
		})
	}
}
