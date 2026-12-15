// Package chain seals records into one hash chain per stream and persists the
// chain position (seq, last chain_hash) so sequence numbers survive restarts.
package chain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/RainerGewalt/trailsource/internal/evidence"
)

// State is the persisted chain position of one stream.
type State struct {
	StreamID  string `json:"stream_id"`
	Seq       uint64 `json:"seq"`        // seq of the last sealed record
	ChainHash string `json:"chain_hash"` // chain_hash of the last sealed record
	UpdatedAt string `json:"updated_at"`
	Sealed    bool   `json:"sealed"` // false until the first record exists
}

// Store persists State. The file implementation writes atomically (tmp+rename).
type Store interface {
	Load() (State, bool, error)
	Save(State) error
}

// FileStore keeps the state in one JSON file.
type FileStore struct{ Path string }

// Load reads the state file. The boolean is false when no file exists yet.
func (f FileStore) Load() (State, bool, error) {
	raw, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, err
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return State{}, false, fmt.Errorf("parse chain state %s: %w", f.Path, err)
	}
	return s, true, nil
}

// Save writes the state atomically.
func (f FileStore) Save(s State) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err = out.Write(raw); err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, f.Path)
}

// MemoryStore is a Store for tests.
type MemoryStore struct {
	state State
	has   bool
}

func (m *MemoryStore) Load() (State, bool, error) { return m.state, m.has, nil }
func (m *MemoryStore) Save(s State) error         { m.state, m.has = s, true; return nil }

// Sealer assigns seq/prev_hash, seals records and persists the position.
type Sealer struct {
	mu       sync.Mutex
	store    Store
	producer evidence.Producer
	stream   string
	state    State
	restart  bool // true until the first record of this process is sealed
	now      func() time.Time
	failed   error   // uncertain journal/state commit: no further records until restart
	nextSeq  *uint64 // restart after state ahead: never reuse a possibly published sequence

	// Records staged since the last commit: sealed and handed to the
	// journal, their position neither synced nor saved yet. state is the
	// position after the last staged record; saved, savedRestart and
	// savedNextSeq are what it was before the first of them.
	staged       int
	journaled    bool // a staged record was appended to a journal
	saved        State
	savedRestart bool
	savedNextSeq *uint64
}

// New loads the stream position from store. The first record sealed by the
// returned Sealer carries chain_restart=true with the last known chain_hash
// (or genesis) as anchor_hash.
func New(store Store, producer evidence.Producer, streamID string) (*Sealer, error) {
	state, found, err := store.Load()
	if err != nil {
		return nil, err
	}
	if found && state.StreamID != streamID {
		return nil, fmt.Errorf("chain state belongs to stream %q, not %q", state.StreamID, streamID)
	}
	if !found {
		state = State{StreamID: streamID, ChainHash: evidence.GenesisHash}
	}
	return &Sealer{store: store, producer: producer, stream: streamID, state: state, restart: true, now: time.Now}, nil
}

// Position returns the seq and chain_hash of the last committed record:
// staged records do not count before Commit made them durable.
func (s *Sealer) Position() (uint64, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.staged > 0 {
		return s.saved.Seq, s.saved.ChainHash, s.saved.Sealed
	}
	return s.state.Seq, s.state.ChainHash, s.state.Sealed
}

// Seal fills producer, stream_id, seq, prev_hash, chain_restart/anchor_hash and
// time.recorded_at, seals r and persists the new position. The record is only
// considered sealed when the state was persisted; on a persistence error the
// in-memory position is left unchanged.
//
// Seal is a commit of its own. It refuses while records are staged: they
// belong to a group whose Commit syncs their journal lines first.
func (s *Sealer) Seal(r *evidence.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.staged > 0 {
		return errStaged
	}
	if err := s.stage(r, nil); err != nil {
		return err
	}
	return s.commit(nil)
}

var errStaged = errors.New("records are staged; commit them before sealing a record on its own")

// SealAndAppend seals r, durably appends it, then saves the chain position.
// appendRecord must sync the journal before returning. Any append or state
// error latches the sealer closed: the caller must restart and reconcile.
func (s *Sealer) SealAndAppend(r *evidence.Record, appendRecord func(*evidence.Record) error) error {
	if appendRecord == nil {
		return errors.New("journal append function is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Its commit does not sync: appendRecord did, for this record only.
	// Lines staged before would be saved as the position without a sync.
	if s.staged > 0 {
		return errStaged
	}
	if err := s.stage(r, appendRecord); err != nil {
		return err
	}
	return s.commit(func() error { return nil })
}

// Stage seals r as the next record of the chain and hands it to
// appendRecord (nil without a journal), which may leave it unsynced. The
// record is not durable and must not be published before Commit returned
// nil; several staged records share one Commit (group commit,
// docs/ARCHITECTURE.md, "Decisions"). An append error latches the sealer
// closed and leaves the position where it was. So does any other error
// while records are staged: the group is broken, and committing its first
// part later would leave records that were never published.
func (s *Sealer) Stage(r *evidence.Record, appendRecord func(*evidence.Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stage(r, appendRecord)
}

// Fail latches the sealer closed: nothing is staged or committed after it.
// For a caller that cannot complete a group it has staged. The first
// failure is kept.
func (s *Sealer) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed == nil && err != nil {
		s.failed = err
	}
}

func (s *Sealer) stage(r *evidence.Record, appendRecord func(*evidence.Record) error) error {
	if s.failed != nil {
		return fmt.Errorf("evidence persistence stopped; restart and reconcile: %w", s.failed)
	}
	if s.state.Sealed && s.state.Seq == math.MaxUint64 {
		return errors.New("chain sequence exhausted")
	}

	r.Schema = evidence.Schema
	r.Producer = s.producer
	r.StreamID = s.stream
	r.Time.RecordedAt = evidence.FormatTime(s.now())
	if r.Time.Source == "" {
		r.Time.Source = evidence.TimeSourceSystem
	}

	anchor := s.state.ChainHash
	if !s.state.Sealed {
		anchor = evidence.GenesisHash
	}
	if s.restart {
		r.ChainRestart = true
		r.AnchorHash = anchor
	} else {
		r.ChainRestart = false
		r.AnchorHash = ""
	}
	r.PrevHash = anchor
	if s.state.Sealed {
		r.Seq = evidence.Seq(s.state.Seq + 1)
	} else {
		r.Seq = 0
	}
	if s.restart && s.nextSeq != nil {
		r.Seq = evidence.Seq(*s.nextSeq)
	}

	if err := evidence.Seal(r); err != nil {
		if s.staged > 0 {
			s.failed = fmt.Errorf("seal record in a staged group: %w", err)
		}
		return err
	}
	next := State{
		StreamID:  s.stream,
		Seq:       uint64(r.Seq),
		ChainHash: r.ChainHash,
		UpdatedAt: r.Time.RecordedAt,
		Sealed:    true,
	}
	if appendRecord != nil {
		if err := appendRecord(r); err != nil {
			s.failed = fmt.Errorf("append journal: %w", err)
			return s.failed
		}
	}
	if s.staged == 0 {
		s.saved, s.savedRestart, s.savedNextSeq = s.state, s.restart, s.nextSeq
	}
	s.staged++
	s.journaled = s.journaled || appendRecord != nil
	s.state = next
	s.restart = false
	s.nextSeq = nil
	return nil
}

// Commit makes the staged records durable: syncJournal first (required
// when a staged record went to a journal), then one save of the chain
// position of the last of them. Without staged records it does nothing.
// A sync error, or a save error after a journal append, latches the sealer
// closed: what reached the disk is uncertain, and the caller must restart
// and reconcile. Without a journal a save error takes the staged records
// back: the position is the saved one again.
func (s *Sealer) Commit(syncJournal func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commit(syncJournal)
}

func (s *Sealer) commit(syncJournal func() error) error {
	if s.failed != nil {
		return fmt.Errorf("evidence persistence stopped; restart and reconcile: %w", s.failed)
	}
	if s.staged == 0 {
		return nil
	}
	if s.journaled {
		if syncJournal == nil {
			s.failed = errors.New("journal sync function is required")
			return s.failed
		}
		if err := syncJournal(); err != nil {
			s.failed = fmt.Errorf("sync journal: %w", err)
			return s.failed
		}
	}
	if err := s.store.Save(s.state); err != nil {
		if s.journaled {
			s.failed = fmt.Errorf("persist chain state after journal append: %w", err)
		} else {
			s.state, s.restart, s.nextSeq = s.saved, s.savedRestart, s.savedNextSeq
			s.staged = 0
		}
		return fmt.Errorf("persist chain state: %w", err)
	}
	s.staged, s.journaled = 0, false
	return nil
}
