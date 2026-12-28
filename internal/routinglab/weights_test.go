package routinglab

import (
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

var now = time.Unix(1800000000, 0)

func win(r float64) Window { return Window{Status: "active", Remaining: r, Observed: now} }
func pool(w map[string]int64) []*auth.Auth {
	var a []*auth.Auth
	for _, id := range slices.Sorted(maps.Keys(w)) {
		a = append(a, &auth.Auth{ID: id, Provider: "codex", Attributes: map[string]string{auth.AttributeWeight: strconv.FormatInt(w[id], 10)}})
	}
	return a
}
func pick(s *auth.WeightedRoundRobinSelector, a []*auth.Auth, bound string, commit bool) string {
	id, end := s.ReserveCandidates("codex:test", a, bound)
	if id == "" {
		panic("empty pick")
	}
	end(commit)
	return id
}
func fixture() (map[string]int64, map[string]Sample) {
	return map[string]int64{"A": 1, "B": 1, "C": 1, "off": 0}, map[string]Sample{
		"A": {0, 2, []Window{win(80), win(60)}}, "B": {1, 2, []Window{win(95), win(90)}}, "C": {0, 2, []Window{win(40), win(80)}}}
}
func TestDistribution(t *testing.T) {
	base, samples := fixture()
	w, ok := Propose(now, "test", base, samples)
	if !ok {
		t.Fatal(w)
	}
	a := pool(w)
	var s auth.WeightedRoundRobinSelector
	counts := map[string]int{}
	for range 10000 {
		counts[pick(&s, a, "", true)]++
	}
	t.Log(w, counts)
	if counts["off"] != 0 || math.Abs(float64(counts["A"])-4993) > 15 || math.Abs(float64(counts["B"])-2293) > 15 || math.Abs(float64(counts["C"])-2714) > 15 {
		t.Fatal(counts)
	}
	for range 100 {
		if pick(&s, a, "B", true) != "B" {
			t.Fatal("bound moved")
		}
	}
}
func TestWindows(t *testing.T) {
	short := win(20)
	short.Duration = 5 * time.Hour
	short.Reset = now.Add(10 * time.Minute)
	long := short
	long.Reset = now.Add(4 * time.Hour)
	week := win(10)
	week.Duration = 168 * time.Hour
	week.Reset = now.Add(120 * time.Hour)
	f := func(ws ...Window) float64 {
		x, ok := factor(now, "test", Sample{Windows: ws})
		if !ok {
			t.Fatal(ws)
		}
		return x
	}
	if f(short) <= f(long) || f(short, week) != f(week) {
		t.Fatal("pace")
	}
	short.Status = "inactive"
	if f(short, week) != f(week) {
		t.Fatal("removed")
	}
	short.Status = "active"
	short.Model = "other"
	if f(short, week) != f(week) {
		t.Fatal("scope")
	}
	base, samples := fixture()
	for _, bad := range []Window{{}, win(math.NaN()), win(101), {Status: "pending_absent", Observed: now}, {Status: "active", Observed: now, Reset: now}, {Status: "active", Observed: now.Add(-16 * time.Minute)}} {
		for id := range samples {
			samples[id] = Sample{Windows: []Window{bad}}
		}
		if got, ok := Propose(now, "test", base, samples); ok || !maps.Equal(got, base) {
			t.Fatal(got)
		}
	}
}
func TestDrift(t *testing.T) {
	var raw, stable auth.WeightedRoundRobinSelector
	var e Epoch
	var completed int64
	var x, y int
	for i := range 1000 {
		w := map[string]int64{"A": int64(9 + i%2), "B": 1}
		at := now.Add(time.Duration(i) * time.Minute)
		if pick(&raw, pool(w), "", true) == "B" {
			x++
		}
		v := e.Update(at, w, completed, true)
		if e.since == at {
			completed = 0
		}
		if pick(&stable, pool(v), "", true) == "B" {
			y++
		}
		completed++
	}
	t.Logf("B out of 1000: per-change %d, guarded %d", x, y)
	if y < 85 || y > 110 {
		t.Fatal(y)
	}
}
func TestReservations(t *testing.T) {
	var s, ref auth.WeightedRoundRobinSelector
	base, samples := fixture()
	for id := range samples {
		samples[id] = samples["A"]
	}
	w, ok := Propose(now, "test", base, samples)
	if !ok || !maps.Equal(w, base) {
		t.Fatal(w)
	}
	a := pool(w)
	var e Epoch
	e.Update(now, w, 0, true)
	_, cancel := s.ReserveCandidates("codex:test", a, "")
	if !maps.Equal(e.Update(now.Add(time.Minute), map[string]int64{"A": 4, "B": 1, "C": 1}, 100, false), w) {
		t.Fatal("changed while pending")
	}
	cancel(false)
	for range 300 {
		if pick(&s, a, "", true) != pick(&ref, pool(base), "", true) {
			t.Fatal("sequence changed")
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 200 {
				pick(&s, a, "", i%3 != 0)
			}
		})
	}
	wg.Wait()
}
func TestLargePool(t *testing.T) {
	w := map[string]int64{}
	for i := range 1025 {
		w[strconv.Itoa(i)] = 1
	}
	a := pool(w)
	var s auth.WeightedRoundRobinSelector
	seen := map[string]bool{}
	for range 1025 {
		seen[pick(&s, a, "", true)] = true
	}
	if len(seen) != 1025 {
		t.Fatal(len(seen))
	}
}
func BenchmarkProposal(b *testing.B) {
	base, samples := fixture()
	for b.Loop() {
		Propose(now, "test", base, samples)
	}
}
func BenchmarkNative(b *testing.B) {
	base, samples := fixture()
	w, _ := Propose(now, "test", base, samples)
	for name, v := range map[string]map[string]int64{"static": base, "dynamic": w} {
		b.Run(name, func(b *testing.B) {
			a := pool(v)
			var s auth.WeightedRoundRobinSelector
			for b.Loop() {
				pick(&s, a, "", true)
			}
		})
	}
}

func TestRefreshExpiry(t *testing.T) {
	base, samples := fixture()
	var e Epoch
	w := e.Refresh(now, "test", base, samples, 0, true)
	if maps.Equal(w, base) {
		t.Fatal("missing dynamic proposal")
	}
	if got := e.Refresh(now.Add(16*time.Minute), "test", base, samples, 0, false); !maps.Equal(got, w) {
		t.Fatal("pending batch disturbed")
	}
	if got := e.Refresh(now.Add(16*time.Minute), "test", base, samples, 0, true); !maps.Equal(got, base) {
		t.Fatal("stale factors retained")
	}
	if got := e.Refresh(now, "test", base, samples, 0, true); !maps.Equal(got, w) {
		t.Fatal("fresh snapshot ignored")
	}
	delete(samples, "B")
	if got := e.Refresh(now.Add(time.Second), "test", base, samples, 0, true); maps.Equal(got, base) {
		t.Fatal("identity mismatch retained")
	}
}
