package auth

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/wutav3"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

func TestWutaV3Pinned(t *testing.T) {
	liveV3 = wutav3.New()
	defer func() { liveV3 = nil }()
	var pool []*Auth
	for i, id := range []string{"a", "b"} {
		a := &Auth{ID: id, Provider: "codex"}
		h := make(http.Header)
		for k, v := range map[string]string{"Primary-Used-Percent": "10", "Primary-Window-Minutes": "300", "Primary-Reset-After-Seconds": strconv.Itoa(100 + i), "Secondary-Used-Percent": "15", "Secondary-Window-Minutes": "10080", "Secondary-Reset-After-Seconds": "200000"} {
			h.Set("X-Codex-"+k, v)
		}
		a.Quota.ObserveResponseHeadersForProvider("codex", h, time.Now())
		if q := v3Snapshot(a.Quota); q.Short != 90 || q.Week != 85 || q.Reset <= q.At {
			t.Fatal(q)
		}
		pool = append(pool, a)
	}
	s := &WeightedRoundRobinSelector{}
	for _, pin := range []string{"", "b", ""} {
		id, finish := s.ReserveCandidates("codex:test", pool, pin)
		if pin != "" && id != pin || pin == "" && id != "a" {
			t.Fatal(pin, id)
		}
		finish(true)
	}
}

func TestWutaV3FreshWeightsKeepInFlightAccounting(t *testing.T) {
	liveV3 = wutav3.New()
	defer func() { liveV3 = nil }()
	a := &Auth{ID: "a", Provider: "codex"}
	b := &Auth{ID: "b", Provider: "codex"}
	pool := []*Auth{a, b}
	const route = "mixed:gpt-6.3-astra"

	for _, dynamic := range []bool{false, true} {
		s := &WeightedRoundRobinSelector{}
		if dynamic {
			key := dynamicWeightedPoolKey(route, 0, "")
			s.largeStates = map[string]*weightedPoolState{key: {route: route, dynamic: true}}
		}
		first, pending := s.reserve(route, pool, "")
		if first != a || pending == nil {
			t.Fatalf("first reservation should select a, dynamic=%t", dynamic)
		}

		// Keep the first reservation open while a's upstream request starts.
		release := v3Begin(a)
		second, next := s.reserve(route, pool, "")
		if second != b || next == nil || next.state != pending.state {
			t.Fatalf("second reservation should select b in the same pool, dynamic=%t", dynamic)
		}
		if next.weights[0] != 250000 || next.weights[1] != 1000000 {
			t.Fatalf("pick did not apply current concurrency: %v", next.weights)
		}
		_, pinned := s.reserve(route, pool, "a")
		if pinned == nil || pinned.weights[0] != next.weights[0] {
			t.Fatal("affinity accounting overwrote the live weight")
		}
		pinned.finish(false)
		next.finish(false)
		pending.finish(true)
		release()
		state := pending.state
		if state.generation != pending.generation || state.inFlight != 0 {
			t.Fatal("a concurrent weight change invalidated the first reservation")
		}
		if state.members[0].current != -1000000 || state.members[1].current != 1000000 {
			t.Fatalf("first reservation did not settle at its original weights: %+v", state.members)
		}
		for _, member := range state.members {
			if member.pending != 0 || member.inFlight != 0 {
				t.Fatalf("pending credit leaked: %+v", member)
			}
		}
	}
}

func TestWutaV3PublishedUsageVisibleToNextPick(t *testing.T) {
	r := wutav3.New()
	liveV3 = r
	defer func() { liveV3 = nil }()
	m := usage.NewManager(0)
	defer m.Stop()
	m.SetLocalAccounting(v3Usage{r})
	a := &Auth{ID: "a", Provider: "codex"}
	b := &Auth{ID: "b", Provider: "codex"}
	pool := []*Auth{a, b}
	s := &WeightedRoundRobinSelector{}
	_, first := s.reserve("test", pool, "")
	first.finish(false)
	m.Publish(context.Background(), usage.Record{
		Provider: "codex",
		AuthID:   "a",
		Detail:   usage.Detail{InputTokens: 100000},
	})
	w := r.Weights(time.Now().UnixMilli(), []wutav3.Candidate{
		{ID: "a", Base: 1}, {ID: "b", Base: 1},
	})
	if w[0] >= w[1] {
		t.Fatalf("published usage missing from next weight: %v", w)
	}
}
