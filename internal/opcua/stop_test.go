package opcua

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"

	"github.com/RainerGewalt/trailsource/internal/evidence"
	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// stopFixture is an adapter with a journal and a monitor with n bound
// items (client handles 1..n), and one publish response that carries a
// value for each of them, with the heartbeat item in the middle.
func stopFixture(t *testing.T, n int) (*Adapter, *monitor, []*ua.MonitoredItemNotification) {
	t.Helper()
	a := fixtureAdapter(t.TempDir())
	a.contextValues = map[string]any{}
	a.inventoryHash, a.generation = evidence.GenesisHash, 1
	if err := a.openEvidence(testProducer); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.journal.Close() })
	m := &monitor{byHandle: map[uint32]*boundNode{}, notifyCh: make(chan notification, notifyBuffer)}
	var items []*ua.MonitoredItemNotification
	for h := uint32(1); h <= uint32(n); h++ {
		m.byHandle[h] = &boundNode{node: VariableNode{Item: inventory.Item{NodeID: "ns=2;i=" + string(rune('0'+h)), BrowsePath: "Plant/V"}}}
		items = append(items, &ua.MonitoredItemNotification{ClientHandle: h, Value: &ua.DataValue{Value: ua.MustVariant(int32(h))}})
		if int(h) == n/2 {
			items = append(items, &ua.MonitoredItemNotification{ClientHandle: heartbeatHandle})
		}
	}
	return a, m, items
}

func journaled(t *testing.T, a *Adapter) int {
	t.Helper()
	v, err := evidence.VerifyJournal(bytes.NewReader(readFile(t, a.cfg.Journal.Path)))
	if err != nil || !v.OK() {
		t.Fatalf("journal does not verify: %+v, %v", v, err)
	}
	return v.Records
}

// A stop ends recording after the record in progress: the rest of the
// publish response is counted, not recorded. Before 0.1.5 the adapter
// recorded the whole response first, each record waiting for the disk, and
// with a slow disk a SIGTERM was not answered within the 10 s that
// scripts/scenario.sh (and a container runtime) allows.
func TestStopEndsRecordingBetweenTwoRecords(t *testing.T) {
	a, m, items := stopFixture(t, 6)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorded := 0
	left := a.recordValues(ctx, m, items, time.Now(), func(*boundNode, *ua.MonitoredItemNotification) {
		if recorded++; recorded == 2 {
			cancel() // the stop arrives while the second record is written
		}
	})
	if recorded != 2 || left != 4 {
		t.Fatalf("recorded %d values and left %d, want 2 and 4 (the heartbeat item is no value)", recorded, left)
	}
	if n := journaled(t, a); n != 2 {
		t.Fatalf("journal has %d records, want 2", n)
	}
}

// Control: without a stop every value of the response is recorded.
func TestWithoutStopEveryValueIsRecorded(t *testing.T) {
	a, m, items := stopFixture(t, 6)
	if left := a.recordValues(context.Background(), m, items, time.Now(), nil); left != 0 {
		t.Fatalf("left %d values unrecorded without a stop", left)
	}
	if n := journaled(t, a); n != 6 {
		t.Fatalf("journal has %d records, want 6", n)
	}
}

// Publish responses that wait when the adapter stops are counted from the
// arrival of the oldest; keep-alives, errors and heartbeat-only responses
// are not values.
func TestPendingCountsWaitingValuesFromTheOldest(t *testing.T) {
	_, m, items := stopFixture(t, 4)
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	data := func(items ...*ua.MonitoredItemNotification) *opcua.PublishNotificationData {
		return &opcua.PublishNotificationData{Value: &ua.DataChangeNotification{MonitoredItems: items}}
	}
	m.notifyCh <- notification{nil, t0}
	m.notifyCh <- notification{data(&ua.MonitoredItemNotification{ClientHandle: heartbeatHandle}), t0.Add(time.Second)}
	m.notifyCh <- notification{data(items...), t0.Add(2 * time.Second)}
	m.notifyCh <- notification{&opcua.PublishNotificationData{Error: ua.StatusBadTimeout}, t0.Add(3 * time.Second)}
	m.notifyCh <- notification{data(items[0], &ua.MonitoredItemNotification{ClientHandle: 99}), t0.Add(4 * time.Second)}
	from, values := m.pending()
	if values != 5 || !from.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("pending = %d values from %s, want 5 from %s", values, from, t0.Add(2*time.Second))
	}
	if from, values := m.pending(); values != 0 || !from.IsZero() {
		t.Fatalf("second call found %d values from %s, want none", values, from)
	}
}

// The source.connection_closed record names unrecorded values and carries
// nothing extra when there are none.
func TestUnrecordedPayload(t *testing.T) {
	if p := (unrecorded{}).payload(); p != nil {
		t.Fatalf("payload without unrecorded values: %v", p)
	}
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	p := unrecorded{from: t0, values: 3}.payload()
	u, _ := p["unrecorded"].(map[string]any)
	if u["values"] != 3 || u["from"] != evidence.FormatTime(t0) {
		t.Fatalf("payload = %v", p)
	}
}
