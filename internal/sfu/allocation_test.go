package sfu

import (
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func addVideo(p *participant, id, source string, low, high int64) *track {
	t := &track{owner: &participant{id: id, q: newQueue()}, id: id, kind: webrtc.RTPCodecTypeVideo, source: source}
	t.kbps[layerLow].Store(low)
	t.kbps[layerHigh].Store(high)
	d := newDownTrack(t.id, id, vp8Codec, layerLow, &t.rings, &p.stats)
	p.subs[t] = subscription{down: d}
	t.addDown(d)
	return t
}

func TestSubscriberPriorities(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	screen := addVideo(p, "screen", sourceScreen, 500, 0)
	a := addVideo(p, "a", sourceCamera, 100, 400)
	b := addVideo(p, "b", sourceCamera, 100, 400)
	c := addVideo(p, "c", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "")
	p.setLayer("b", "b", layerHigh, "speaker")
	p.setLayer("c", "c", layerHigh, "pinned")
	p.bandwidth.budget = 1100
	p.allocate(false)
	if !c.demand()[1] || b.demand()[1] || a.demand()[1] || !screen.demand()[0] {
		t.Fatalf("one camera fits in HD, got a=%v b=%v c=%v screen=%v", a.demand(), b.demand(), c.demand(), screen.demand())
	}
	p.setLayer("c", "c", layerPaused, "")
	if c.demand()[0] || !b.demand()[1] || a.demand()[1] {
		t.Fatalf("hidden pin should give HD to the speaker, got a=%v b=%v c=%v", a.demand(), b.demand(), c.demand())
	}
	p.bandwidth.budget = 550
	p.allocate(false)
	if !screen.demand()[0] || !b.demand()[0] || a.demand()[0] || c.demand()[0] {
		t.Fatal("the screen and speaker must survive a further drop")
	}
}

func TestSubscriberRecovery(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	a := addVideo(p, "a", sourceCamera, 100, 400)
	b := addVideo(p, "b", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "")
	p.setLayer("b", "b", layerHigh, "speaker")
	now := time.Unix(1000, 0)
	report := func(kbps int64, loss uint8) {
		now = now.Add(time.Second)
		p.stats.rembKbps.Store(kbps)
		p.stats.rembAt.Store(now.UnixNano())
		p.stats.addReport(100, loss, 20*time.Millisecond)
		p.adjust(now)
	}
	report(90, 0)
	report(100, 0)
	if !a.demand()[1] || !b.demand()[1] {
		t.Fatal("low initial REMB reduced a healthy call")
	}
	report(1000, 0)
	report(300, 64)
	if a.demand()[1] || b.demand()[1] || !a.demand()[0] || !b.demand()[0] {
		t.Fatal("congested subscriber did not switch to low")
	}
	for range 3 {
		report(1000, 0)
	}
	if a.demand()[1] || b.demand()[1] {
		t.Fatal("switched back before the link settled")
	}
	report(1000, 0)
	if !b.demand()[1] || a.demand()[1] {
		t.Fatal("expected just the speaker to return to HD first")
	}
	for range 4 {
		report(1000, 0)
	}
	if !a.demand()[1] || !b.demand()[1] {
		t.Fatal("did not restart both high encodings")
	}
}

func TestLayerPriorityMessage(t *testing.T) {
	m, err := parseClientMessage([]byte(`{"type":"layer","id":"a","track":"v","layer":1,"priority":"speaker"}`))
	if err != nil || m.Priority != "speaker" {
		t.Fatalf("speaker request = %+v, %v", m, err)
	}
	if _, err := parseClientMessage([]byte(`{"type":"layer","id":"a","track":"v","layer":1,"priority":"admin"}`)); err == nil {
		t.Fatal("accepted unknown tile priority")
	}
}

func TestCongestionAfterProbe(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	a := addVideo(p, "a", sourceCamera, 100, 400)
	addVideo(p, "b", sourceCamera, 100, 400)
	addVideo(p, "c", sourceCamera, 100, 400)
	for _, id := range []string{"a", "b", "c"} {
		p.setLayer(id, id, layerHigh, "")
	}
	now := time.Unix(1000, 0)
	report := func(kbps int64, loss uint8) {
		now = now.Add(time.Second)
		p.stats.rembKbps.Store(kbps)
		p.stats.rembAt.Store(now.UnixNano())
		p.stats.addReport(100, loss, 20*time.Millisecond)
		p.adjust(now)
	}
	report(480, 26)
	for range 4 {
		report(480, 0)
	}
	if !a.demand()[1] {
		t.Fatal("no HD probe after four healthy intervals")
	}
	report(520, 26)
	if a.demand()[1] {
		t.Fatal("a failed probe kept HD because REMB fell by less than 15%")
	}
}

func TestFirstFrameWhileLimited(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	addVideo(p, "a", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "pinned")
	next := addVideo(p, "z", sourceCamera, 100, 400)
	p.bandwidth.budget = 100
	p.allocate(false)
	if !next.demand()[0] {
		t.Fatal("the viewer needs a first frame before it can request a layer")
	}
}

func TestProbeKeepsCheaperCameras(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	a := addVideo(p, "a", sourceCamera, 100, 400)
	b := addVideo(p, "b", sourceCamera, 400, 600)
	c := addVideo(p, "c", sourceCamera, 50, 100)
	d := addVideo(p, "d", sourceCamera, 50, 100)
	for _, id := range []string{"a", "b", "c", "d"} {
		p.setLayer(id, id, layerHigh, "")
	}
	p.bandwidth.budget = 300
	p.allocate(false)
	if b.demand()[0] || !c.demand()[1] || !d.demand()[1] {
		t.Fatal("expected two affordable upgrades")
	}
	p.allocate(true)
	if !b.demand()[0] || a.demand()[1] || !c.demand()[1] || !d.demand()[1] {
		t.Fatal("probe replaced existing layers")
	}
}

func TestDelayBeforeLoss(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	a := addVideo(p, "a", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "")
	now := time.Unix(1000, 0)
	p.stats.rembKbps.Store(500)
	p.stats.rembAt.Store(now.UnixNano())
	p.stats.addReport(100, 0, 20*time.Millisecond)
	p.adjust(now)
	now = now.Add(time.Second)
	p.stats.rembKbps.Store(200)
	p.stats.rembAt.Store(now.UnixNano())
	p.stats.addReport(100, 0, 140*time.Millisecond)
	p.adjust(now)
	if a.demand()[1] {
		t.Fatal("ignored a falling REMB and a 120ms increase in RTT")
	}
}

func TestLayerRateSkipsIdleWindows(t *testing.T) {
	var rate layerRate
	start := time.Unix(1000, 0).UnixNano()
	rate.add(start, 1000)
	rate.add(start+int64(500*time.Millisecond), 1000)
	if got := rate.add(start+int64(time.Second), 500); got != 16 {
		t.Fatalf("2 kB/s = %d kbit/s, want 16", got)
	}
	if got := rate.add(start+int64(5*time.Second), 1000); got != 0 {
		t.Fatalf("published a partial sample across idle time: %d", got)
	}
	if got := rate.add(start+int64(6*time.Second), 500); got != 8 {
		t.Fatalf("resumed at %d kbit/s, want 8", got)
	}
}

func TestStaleEstimateCannotReduceVideo(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	camera := addVideo(p, "a", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "")
	now := time.Unix(1000, 0)
	p.stats.rembKbps.Store(100)
	p.stats.rembAt.Store(now.Add(-10 * time.Second).UnixNano())
	p.stats.addReport(100, 32, 80*time.Millisecond)
	p.adjust(now)
	if !camera.demand()[1] {
		t.Fatal("used a stale estimate to downgrade video")
	}
}

func TestQueuePersistsAfterDowngrade(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	addVideo(p, "a", sourceCamera, 100, 400)
	b := addVideo(p, "b", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "speaker")
	p.setLayer("b", "b", layerHigh, "")
	now := time.Unix(1000, 0)
	p.stats.rembKbps.Store(220)
	p.stats.rembAt.Store(now.UnixNano())
	p.stats.addReport(100, 32, 20*time.Millisecond)
	p.adjust(now)
	if !b.demand()[0] || b.demand()[1] {
		t.Fatal("expected two low cameras after loss")
	}
	for range 3 {
		now = now.Add(time.Second)
		p.stats.addReport(100, 0, 140*time.Millisecond)
		p.stats.rembAt.Store(now.UnixNano())
		p.adjust(now)
	}
	if b.demand()[0] {
		t.Fatal("persistent queue delay with a steady estimate kept both cameras on")
	}
}

func TestOneViewersBudgetCannotChangeAnother(t *testing.T) {
	slow := &participant{subs: make(map[*track]subscription)}
	fast := &participant{subs: make(map[*track]subscription)}
	camera := addVideo(slow, "a", sourceCamera, 100, 400)
	other := newDownTrack(camera.id, "a", vp8Codec, layerLow, &camera.rings, &fast.stats)
	camera.addDown(other)
	fast.subs[camera] = subscription{down: other}
	slow.setLayer("a", "a", layerHigh, "")
	fast.setLayer("a", "a", layerHigh, "")
	slow.bandwidth.budget = 110
	slow.allocate(false)
	if slow.subs[camera].down.wanted() != layerLow || other.wanted() != layerHigh || !camera.demand()[layerHigh] {
		t.Fatal("the slow link changed the other viewer or stopped the high encoding")
	}
	fast.setLayer("a", "a", layerPaused, "")
	if camera.demand()[layerHigh] {
		t.Fatal("the hidden viewer kept the high encoding running")
	}
	slow.allocate(true)
	if !camera.demand()[layerHigh] || other.wanted() != layerPaused {
		t.Fatal("recovery must restart HD without resuming the hidden viewer")
	}
}

func TestReportsArrivingTogether(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	camera := addVideo(p, "a", sourceCamera, 100, 400)
	p.setLayer("a", "a", layerHigh, "")
	now := time.Unix(1000, 0)
	p.stats.rembKbps.Store(200)
	p.stats.rembAt.Store(now.Add(21 * time.Microsecond).UnixNano())
	p.stats.addReport(100, 32, 80*time.Millisecond)
	p.adjust(now)
	if camera.demand()[1] {
		t.Fatal("ignored REMB that arrived just after the matching RR")
	}
}

func TestFailedUpgradeKeepsAffordableLowLayers(t *testing.T) {
	p := &participant{subs: make(map[*track]subscription)}
	a := addVideo(p, "a", sourceCamera, 100, 400)
	b := addVideo(p, "b", sourceCamera, 100, 400)
	c := addVideo(p, "c", sourceCamera, 100, 400)
	for _, id := range []string{"a", "b", "c"} {
		p.setLayer(id, id, layerHigh, "")
	}
	p.bandwidth.budget = 300
	p.allocate(false)
	p.allocate(true)
	// After a pause, REMB can still reflect the previous low sending rate.
	p.bandwidth.estimate = 200
	now := time.Unix(1000, 0)
	p.stats.rembKbps.Store(200)
	p.stats.rembAt.Store(now.UnixNano())
	p.stats.addReport(100, 26, 2*time.Millisecond)
	p.adjust(now)
	if a.demand()[1] || !a.demand()[0] || !b.demand()[0] || !c.demand()[0] {
		t.Fatal("failed HD upgrade paused a camera that was already receiving low video")
	}
}
