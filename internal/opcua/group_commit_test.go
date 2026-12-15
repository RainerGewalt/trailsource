package opcua

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/chain"
	"github.com/RainerGewalt/trailsource/internal/evidence"
	"github.com/RainerGewalt/trailsource/internal/inventory"
	"github.com/RainerGewalt/trailsource/internal/journal"
)

// Seams for the group commit tests (docs/ARCHITECTURE.md, "Decisions"):
// the journal file, the chain state store and the publisher write what
// they are asked to do into one log, in order, and fail on request. No
// test here depends on how long a disk takes.
type eventLog struct{ events []string }

func (l *eventLog) add(e string) { l.events = append(l.events, e) }
func (l *eventLog) String() string {
	return strings.Join(l.events, " ")
}
func (l *eventLog) count(e string) int {
	n := 0
	for _, x := range l.events {
		if x == e {
			n++
		}
	}
	return n
}

type logFile struct {
	f           *os.File
	log         *eventLog
	writes      int
	failWriteAt int // 1-based write that fails; 0: none
	syncErr     error
}

func (f *logFile) Write(p []byte) (int, error) {
	if f.writes++; f.writes == f.failWriteAt {
		return 0, errors.New("injected write failure")
	}
	f.log.add("write")
	return f.f.Write(p)
}
func (f *logFile) Sync() error {
	if f.syncErr != nil {
		return f.syncErr
	}
	f.log.add("sync")
	return f.f.Sync()
}
func (f *logFile) Close() error { return f.f.Close() }

type logStore struct {
	chain.Store
	log *eventLog
	err error
}

func (s *logStore) Save(st chain.State) error {
	if s.err != nil {
		return s.err
	}
	s.log.add("save")
	return s.Store.Save(st)
}

type logPublisher struct {
	log    *eventLog
	topics []string
	health []map[string]any
}

func (p *logPublisher) Publish(topic string, _ []byte) error {
	p.log.add("publish")
	p.topics = append(p.topics, topic)
	return nil
}
func (p *logPublisher) PublishHealth(v any) error {
	if m, ok := v.(map[string]any); ok {
		p.health = append(p.health, m)
	}
	return nil
}

type groupFixture struct {
	a     *Adapter
	mon   *monitor
	items []*ua.MonitoredItemNotification
	log   *eventLog
	file  *logFile
	store *logStore
	pub   *logPublisher
	dir   string
}

// newGroupFixture is an adapter on real files in a temporary directory,
// seen through the logging seams, with the start record already committed
// and the log cleared, and one publish response with n values.
func newGroupFixture(t *testing.T, n int) *groupFixture {
	t.Helper()
	g := &groupFixture{dir: t.TempDir(), log: &eventLog{}}
	a := fixtureAdapter(g.dir)
	a.contextValues = map[string]any{}
	a.inventoryHash, a.generation = evidence.GenesisHash, 1
	g.store = &logStore{Store: chain.FileStore{Path: filepath.Join(a.cfg.StateDir, "source.chain.json")}, log: g.log}
	sealer, err := chain.New(g.store, testProducer, "source")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(a.cfg.Journal.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	g.file = &logFile{f: f, log: g.log}
	g.pub = &logPublisher{log: g.log}
	a.sealer, a.journal, a.pub = sealer, journal.New(g.file, a.cfg.Journal.Path), g.pub
	if err := a.emitStart(false, false); err != nil {
		t.Fatal(err)
	}
	if got := g.log.String(); got != "write sync save publish" {
		t.Fatalf("a record on its own: %s; want write sync save publish", got)
	}
	g.log.events, g.file.writes, g.pub.topics = nil, 0, nil
	g.mon = &monitor{byHandle: map[uint32]*boundNode{}, notifyCh: make(chan notification, notifyBuffer)}
	for h := uint32(1); h <= uint32(n); h++ {
		g.mon.byHandle[h] = &boundNode{node: VariableNode{Item: inventory.Item{NodeID: fmt.Sprintf("ns=2;i=%d", h), BrowsePath: fmt.Sprintf("Plant/V%d", h)}}}
		g.items = append(g.items, &ua.MonitoredItemNotification{ClientHandle: h, Value: &ua.DataValue{Value: ua.MustVariant(int32(h))}})
	}
	g.a = a
	return g
}

func (g *groupFixture) record(ctx context.Context) int {
	return g.a.recordValues(ctx, g.mon, g.items, time.Now(), nil)
}

// restart opens the same files as a new process would and writes its start
// record; it returns the recovery the start found.
func (g *groupFixture) restart(t *testing.T) *chain.Recovery {
	t.Helper()
	b := fixtureAdapter(g.dir)
	if err := b.openEvidence(testProducer); err != nil {
		t.Fatalf("restart does not reconcile: %v", err)
	}
	defer b.journal.Close()
	recovery := b.recovery
	if err := b.emitStart(true, true); err != nil {
		t.Fatal(err)
	}
	if err := b.emit(valueRecord(), "values"); err != nil {
		t.Fatal(err)
	}
	v, err := evidence.VerifyJournal(bytes.NewReader(readFile(t, b.cfg.Journal.Path)))
	if err != nil || !v.OK() {
		t.Fatalf("journal does not verify after the restart: %+v, %v", v, err)
	}
	return recovery
}

func seq(n int, e string) string { return strings.TrimSpace(strings.Repeat(e+" ", n)) }

// One publish response: every value is written, then the journal is synced
// once and the chain state saved once, and only then are the records
// handed to MQTT.
func TestResponseIsCommittedOnceAndPublishedAfterTheSync(t *testing.T) {
	g := newGroupFixture(t, 5)
	if left := g.record(context.Background()); left != 0 {
		t.Fatalf("left %d values", left)
	}
	want := seq(5, "write") + " sync save " + seq(5, "publish")
	if got := g.log.String(); got != want {
		t.Fatalf("order of a response with 5 values:\n got %s\nwant %s", got, want)
	}
	if n := g.a.recordsEmitted; n != 6 {
		t.Fatalf("records_emitted = %d, want 6 (start and 5 values)", n)
	}
}

// A response larger than maxBatch is committed every maxBatch records;
// within each batch the order is the same.
func TestLargeResponseIsCommittedInBatches(t *testing.T) {
	g := newGroupFixture(t, maxBatch+3)
	g.record(context.Background())
	want := seq(maxBatch, "write") + " sync save " + seq(maxBatch, "publish") + " " + seq(3, "write") + " sync save " + seq(3, "publish")
	if got := g.log.String(); got != want {
		t.Fatalf("a response with %d values: %d syncs, %d saves, order differs", maxBatch+3, g.log.count("sync"), g.log.count("save"))
	}
}

// Per-node topics carry the same record and wait for the same commit.
func TestNodeTopicsWaitForTheCommit(t *testing.T) {
	g := newGroupFixture(t, 2)
	g.a.cfg.MQTT.PublishNodeTopics = true
	g.record(context.Background())
	if got, want := g.log.String(), "write write sync save "+seq(4, "publish"); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if got, want := strings.Join(g.pub.topics, " "), "test/values test/nodes/"+inventory.Token("Plant/V1")+" test/values test/nodes/"+inventory.Token("Plant/V2"); got != want {
		t.Fatalf("topics: %s, want %s", got, want)
	}
}

// A write fails in the middle of a response: nothing of that response is
// published, recording stops, and the next start reconciles the lines that
// did reach the file.
func TestWriteFailureInABatchPublishesNothingAndRestartReconciles(t *testing.T) {
	g := newGroupFixture(t, 5)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.a.stop = cancel
	g.file.failWriteAt = 3
	g.record(ctx)
	if got := g.log.String(); got != "write write" {
		t.Fatalf("after a failed third write: %s; want two writes, no sync, no save, no publish", got)
	}
	if g.a.persistenceErr == nil || ctx.Err() == nil {
		t.Fatal("a failed write did not stop recording")
	}
	if err := g.a.emit(valueRecord(), "values"); err == nil || g.log.count("publish") != 0 {
		t.Fatal("a record was accepted after the failure")
	}
	r := g.restart(t)
	if r == nil || r.Reason != "state_behind_journal" || r.Previous.Seq != 0 || r.Journal.Seq != 2 {
		t.Fatalf("recovery = %+v, want state_behind_journal from seq 0 to the journal's seq 2", r)
	}
}

// The sync of a response fails: nothing of it is published, the chain state
// is not saved, recording stops.
func TestSyncFailurePublishesNothingAndStops(t *testing.T) {
	g := newGroupFixture(t, 3)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.a.stop = cancel
	g.file.syncErr = errors.New("injected sync failure")
	g.record(ctx)
	if got := g.log.String(); got != "write write write" {
		t.Fatalf("after a failed sync: %s; want three writes and nothing else", got)
	}
	if g.a.persistenceErr == nil || ctx.Err() == nil {
		t.Fatal("a failed sync did not stop recording")
	}
	if seq, _, _ := g.a.sealer.Position(); seq != 0 {
		t.Fatalf("position moved to seq %d by an uncommitted response", seq)
	}
}

// The process dies between the journal sync and the save of the chain
// state (here: the save fails, which leaves the same files): the records
// are durable, none was published, and the next start finds the journal
// ahead of the state and says so in its start record.
func TestCrashBetweenJournalSyncAndStateSaveIsReconciled(t *testing.T) {
	g := newGroupFixture(t, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.a.stop = cancel
	g.store.err = errors.New("injected crash before the state save")
	g.record(ctx)
	if got := g.log.String(); got != seq(4, "write")+" sync" {
		t.Fatalf("got %s; want four writes and the sync, no save, no publish", got)
	}
	if g.a.persistenceErr == nil || ctx.Err() == nil {
		t.Fatal("a failed state save did not stop recording")
	}
	r := g.restart(t)
	if r == nil || r.Reason != "state_behind_journal" || r.Previous.Seq != 0 || r.Journal.Seq != 4 {
		t.Fatalf("recovery = %+v, want state_behind_journal from seq 0 to the journal's seq 4", r)
	}
	var start string
	for _, line := range strings.Split(string(readFile(t, g.a.cfg.Journal.Path)), "\n") {
		if strings.Contains(line, `"seq":"5"`) {
			start = line
		}
	}
	if !strings.Contains(start, "state_behind_journal") || !strings.Contains(start, `"chain_restart":true`) {
		t.Fatalf("the start record after the crash does not carry the recovery: %s", start)
	}
}

// A stop in the middle of a response: the records staged so far are
// committed and published, the rest is left and counted (4494541).
func TestStopCommitsTheStagedRecordsAndLeavesTheRest(t *testing.T) {
	g := newGroupFixture(t, 6)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorded := 0
	left := g.a.recordValues(ctx, g.mon, g.items, time.Now(), func(*boundNode, *ua.MonitoredItemNotification) {
		if recorded++; recorded == 2 {
			cancel()
		}
	})
	if left != 4 {
		t.Fatalf("left %d values, want 4", left)
	}
	if got := g.log.String(); got != "write write sync save publish publish" {
		t.Fatalf("got %s; want the two staged records committed and published", got)
	}
}

// Recording lag: the time since the response being recorded arrived, 0
// when nothing waits; in the health message; logged above the threshold at
// most once per interval.
func TestRecordingLagIsReportedAndLoggedRateLimited(t *testing.T) {
	g := newGroupFixture(t, 1)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	if lag := g.a.recordingLag(now); lag != 0 {
		t.Fatalf("lag with nothing waiting: %s", lag)
	}
	g.a.recordingFrom.Store(now.Add(-42 * time.Second).UnixNano())
	if lag := g.a.recordingLag(now); lag != 42*time.Second {
		t.Fatalf("lag = %s, want 42s", lag)
	}
	g.a.publishHealth("up")
	if len(g.pub.health) != 1 {
		t.Fatal("no health message")
	}
	if ms, ok := g.pub.health[0]["recording_lag_ms"].(int64); !ok || ms < 42000 {
		t.Fatalf("recording_lag_ms = %v", g.pub.health[0]["recording_lag_ms"])
	}

	b := &Adapter{}
	steps := []struct {
		lag  time.Duration
		at   time.Duration
		want bool
	}{
		{lagLogThreshold, 0, false},                             // at the threshold: not over it
		{lagLogThreshold + time.Second, 0, true},                // over it: logged
		{lagLogThreshold + time.Minute, lagLogEvery / 2, false}, // again too soon
		{lagLogThreshold + time.Minute, lagLogEvery, true},      // an interval later
		{0, 2 * lagLogEvery, false},                             // caught up
	}
	for i, s := range steps {
		if got := b.lagWorthLogging(s.lag, now.Add(s.at)); got != s.want {
			t.Fatalf("step %d: lag %s after %s logged=%v, want %v", i, s.lag, s.at, got, s.want)
		}
	}
}
