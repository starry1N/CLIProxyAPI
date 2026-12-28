package routinglab

import (
	"maps"
	"net/http"
	"testing"
	"time"
)

func TestRuntimeIndependentFallback(t *testing.T) {
	base, samples := fixture()
	a := acct{}
	a.meters[0] = meter{80, 1800000, 0}
	a.meters[1] = meter{60, dayMS, 0}
	q := runtimeObservation(a)
	s := RuntimeSample(q, "test", 0, 2)
	if len(s.Windows) != 2 || s.Windows[0].Remaining != 80 {
		t.Fatal(s)
	}
	before := q.ObservedAt
	if q.ObserveResponseHeadersForProvider("codex", http.Header{}, now.Add(time.Minute)) || q.ObservedAt != before {
		t.Fatal("empty headers refreshed observation")
	}
	samples["A"] = s
	delete(samples, "B")
	got, ok := Propose(now, "test", base, samples)
	if !ok || got["A"] <= got["C"] || got["off"] != 0 {
		t.Fatal(got)
	}
	missing := got
	samples["B"] = Sample{Windows: []Window{{Status: "active", Remaining: 99, Observed: now.Add(-16 * time.Minute)}}}
	aged, valid := Propose(now, "test", base, samples)
	if !valid || !maps.Equal(missing, aged) {
		t.Fatal("stale peer disturbed fresh accounts")
	}
	samples["A"] = Sample{}
	samples["C"] = Sample{}
	if got, ok := Propose(now, "test", base, samples); ok || !maps.Equal(got, base) {
		t.Fatal(got)
	}
}
