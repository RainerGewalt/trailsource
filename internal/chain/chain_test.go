package chain

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RainerGewalt/trailsource/internal/evidence"
)

func newRecord(i int) *evidence.Record {
	return &evidence.Record{
		EventType: "test.value.observed",
		Actor:     evidence.Actor{Auth: evidence.ActorAuthSelfDeclared, ID: "t"},
		Policy:    evidence.NoPolicy(),
		Payload:   map[string]any{"i": i},
	}
}

func TestSeqPersistsAcrossRestart(t *testing.T) {
	store := FileStore{Path: filepath.Join(t.TempDir(), "state", "stream.json")}
	producer := evidence.Producer{Kind: evidence.ProducerSourceBridge, ID: "p", Version: "test"}

	s1, err := New(store, producer, "s")
	if err != nil {
		t.Fatal(err)
	}
	var last *evidence.Record
	for i := 0; i < 3; i++ {
		r := newRecord(i)
		if err := s1.Seal(r); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if !r.ChainRestart || r.AnchorHash != evidence.GenesisHash || r.PrevHash != evidence.GenesisHash || r.Seq != 0 {
				t.Fatalf("first record of a fresh stream wrong: %+v", r)
			}
		} else {
			if r.ChainRestart || r.PrevHash != last.ChainHash || r.Seq != last.Seq+1 {
				t.Fatalf("record %d not linked: %+v", i, r)
			}
		}
		last = r
	}

	// Process restart: new Sealer on the same store.
	s2, err := New(store, producer, "s")
	if err != nil {
		t.Fatal(err)
	}
	r := newRecord(3)
	if err := s2.Seal(r); err != nil {
		t.Fatal(err)
	}
	if r.Seq != 3 {
		t.Fatalf("seq must continue after restart, got %d", r.Seq)
	}
	if !r.ChainRestart || r.AnchorHash != last.ChainHash || r.PrevHash != last.ChainHash {
		t.Fatalf("restart record must anchor to the last persisted chain_hash: %+v", r)
	}
	r2 := newRecord(4)
	_ = s2.Seal(r2)
	if r2.ChainRestart || r2.Seq != 4 || r2.PrevHash != r.ChainHash {
		t.Fatalf("second record after restart wrong: %+v", r2)
	}
}

func TestRejectsForeignStreamState(t *testing.T) {
	store := &MemoryStore{state: State{StreamID: "other", Sealed: true}, has: true}
	_, err := New(store, evidence.Producer{Kind: "source-bridge", ID: "p", Version: "t"}, "mine")
	if err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatalf("expected foreign-stream error, got %v", err)
	}
}

// countingStore counts saves and can fail them.
type countingStore struct {
	MemoryStore
	saves int
	err   error
}

func (c *countingStore) Save(s State) error {
	if c.err != nil {
		return c.err
	}
	c.saves++
	return c.MemoryStore.Save(s)
}

var groupProducer = evidence.Producer{Kind: evidence.ProducerSourceBridge, ID: "p", Version: "test"}

// Group commit: staged records are chained to each other, the journal is
// synced once and the position saved once, after the sync.
func TestStagedRecordsShareOneSyncAndOneSave(t *testing.T) {
	store := &countingStore{}
	s, err := New(store, groupProducer, "s")
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	var recs []*evidence.Record
	for i := 0; i < 4; i++ {
		r := newRecord(i)
		if err := s.Stage(r, func(*evidence.Record) error { order = append(order, "append"); return nil }); err != nil {
			t.Fatal(err)
		}
		if i > 0 && (r.PrevHash != recs[i-1].ChainHash || r.Seq != recs[i-1].Seq+1 || r.ChainRestart) {
			t.Fatalf("staged record %d not linked to the one before: %+v", i, r)
		}
		recs = append(recs, r)
	}
	if store.saves != 0 {
		t.Fatalf("position saved %d times before the commit", store.saves)
	}
	if _, _, sealed := s.Position(); sealed {
		t.Fatal("Position reports staged records before they are committed")
	}
	if err := s.Commit(func() error {
		order = append(order, "sync")
		if store.saves != 0 {
			t.Fatal("position saved before the journal was synced")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(order, ","); got != "append,append,append,append,sync" || store.saves != 1 {
		t.Fatalf("order %s, saves %d; want four appends, one sync, one save", got, store.saves)
	}
	if seq, hash, sealed := s.Position(); !sealed || seq != 3 || hash != recs[3].ChainHash {
		t.Fatalf("position after commit: seq %d sealed %v", seq, sealed)
	}
	if state, _, _ := store.Load(); state.Seq != 3 || state.ChainHash != recs[3].ChainHash {
		t.Fatalf("saved state %+v is not the last staged record", state)
	}
	if err := s.Commit(nil); err != nil || store.saves != 1 {
		t.Fatalf("commit without staged records: err=%v saves=%d", err, store.saves)
	}
}

// A failed sync, a failed save after a journal append, a failed append and
// a missing sync function all latch the sealer: no further record.
func TestCommitFailuresLatch(t *testing.T) {
	problem := errors.New("injected disk failure")
	appendOK := func(*evidence.Record) error { return nil }
	for _, kind := range []string{"sync", "save", "append", "no sync function"} {
		t.Run(kind, func(t *testing.T) {
			store := &countingStore{}
			s, err := New(store, groupProducer, "s")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Stage(newRecord(0), appendOK); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "sync":
				err = s.Commit(func() error { return problem })
			case "save":
				store.err = problem
				err = s.Commit(func() error { return nil })
				store.err = nil
			case "append":
				err = s.Stage(newRecord(1), func(*evidence.Record) error { return problem })
			case "no sync function":
				err = s.Commit(nil)
			}
			if err == nil {
				t.Fatal("failure accepted")
			}
			if store.saves != 0 {
				t.Fatal("position saved despite the failure")
			}
			if err := s.Stage(newRecord(2), appendOK); err == nil {
				t.Fatal("sealer staged a record after an uncertain commit")
			}
			if err := s.Commit(func() error { return nil }); err == nil || store.saves != 0 {
				t.Fatal("sealer committed after an uncertain commit")
			}
		})
	}
}

// Without a journal a failed save takes the staged record back: the next
// record gets the same seq, as Seal promised before group commit.
func TestSealWithoutJournalRetriesAfterFailedSave(t *testing.T) {
	store := &countingStore{}
	s, err := New(store, groupProducer, "s")
	if err != nil {
		t.Fatal(err)
	}
	first := newRecord(0)
	if err := s.Seal(first); err != nil {
		t.Fatal(err)
	}
	store.err = errors.New("injected disk failure")
	if err := s.Seal(newRecord(1)); err == nil {
		t.Fatal("failed save accepted")
	}
	store.err = nil
	if seq, hash, _ := s.Position(); seq != 0 || hash != first.ChainHash {
		t.Fatalf("position moved by a failed save: seq %d", seq)
	}
	r := newRecord(2)
	if err := s.Seal(r); err != nil {
		t.Fatal(err)
	}
	if r.Seq != 1 || r.PrevHash != first.ChainHash {
		t.Fatalf("record after a failed save: seq %d, want 1 linked to the first", r.Seq)
	}
}

// Seal and SealAndAppend are commits of their own and refuse while records
// are staged: SealAndAppend's commit does not sync, and would save the
// position over staged lines that no sync covered. The refusal does not
// latch: the staged group can still be committed.
func TestSealOnItsOwnRefusesWhileRecordsAreStaged(t *testing.T) {
	store := &countingStore{}
	s, err := New(store, groupProducer, "s")
	if err != nil {
		t.Fatal(err)
	}
	appended := 0
	appendOK := func(*evidence.Record) error { appended++; return nil }
	if err := s.Stage(newRecord(0), appendOK); err != nil {
		t.Fatal(err)
	}
	if err := s.SealAndAppend(newRecord(1), appendOK); err == nil {
		t.Fatal("SealAndAppend accepted a record while another was staged")
	}
	if err := s.Seal(newRecord(2)); err == nil {
		t.Fatal("Seal accepted a record while another was staged")
	}
	if appended != 1 || store.saves != 0 {
		t.Fatalf("%d appends and %d saves; the refused records must not reach the journal or the state", appended, store.saves)
	}
	synced := false
	if err := s.Commit(func() error { synced = true; return nil }); err != nil || !synced || store.saves != 1 {
		t.Fatalf("the staged record could not be committed after the refusal: %v", err)
	}
	if err := s.SealAndAppend(newRecord(3), appendOK); err != nil {
		t.Fatalf("SealAndAppend with nothing staged: %v", err)
	}
}

// A record that cannot be sealed latches the sealer when records are
// staged before it: committing them later would leave them unpublished.
// With nothing staged it is only refused, as before.
func TestUnsealableRecordLatchesOnlyInsideAGroup(t *testing.T) {
	bad := func() *evidence.Record { r := newRecord(9); r.Policy = evidence.Policy{}; return r }
	appendOK := func(*evidence.Record) error { return nil }
	store := &countingStore{}
	s, err := New(store, groupProducer, "s")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Stage(bad(), appendOK); err == nil {
		t.Fatal("a record without a policy was sealed")
	}
	if err := s.Stage(newRecord(0), appendOK); err != nil {
		t.Fatalf("a refused record with nothing staged must not latch: %v", err)
	}
	if err := s.Stage(bad(), appendOK); err == nil {
		t.Fatal("a record without a policy was sealed")
	}
	if err := s.Commit(func() error { return nil }); err == nil || store.saves != 0 {
		t.Fatal("the first part of a broken group was committed")
	}
}

// Fail latches: nothing is staged or committed afterwards.
func TestFailLatches(t *testing.T) {
	store := &countingStore{}
	s, err := New(store, groupProducer, "s")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Stage(newRecord(0), nil); err != nil {
		t.Fatal(err)
	}
	s.Fail(errors.New("the caller could not complete the group"))
	if err := s.Commit(nil); err == nil || store.saves != 0 {
		t.Fatal("committed after Fail")
	}
	if err := s.Stage(newRecord(1), nil); err == nil {
		t.Fatal("staged after Fail")
	}
}
