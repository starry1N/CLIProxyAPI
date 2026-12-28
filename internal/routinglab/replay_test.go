package routinglab

import (
	"fmt"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type event struct{ at, ms, sid, parent, u, h, y, model int64 }
type meter struct {
	rem      float64
	end, obs int64
}
type job struct {
	end  int64
	cost float64
}
type acct struct {
	meters [2]meter
	jobs   []job
	served int
	cost   float64
}
type link struct {
	idx int
	at  int64
}
type stats struct {
	hits                                   [4]int
	used                                   [4]float64
	lost                                   [4]float64
	quota, capacity, free, fallback, moved int
}

const dayMS int64 = 86400000

var period = [2]int64{18000000, 7 * dayMS}
var names = [4]string{"A", "B", "C", "D"}

func (e event) units() float64 { return float64(e.u) + .1*float64(e.h) + 5*float64(e.y) }

// runtimeObservation exercises CPA's native passive header collector.
func runtimeObservation(b acct) auth.QuotaState {
	h := http.Header{}
	obs := b.meters[0].obs
	for k, m := range b.meters {
		part := []string{"Primary", "Secondary"}[k]
		prefix := "X-Codex-" + part + "-"
		h.Set(prefix+"Used-Percent", fmt.Sprint(100-m.rem))
		h.Set(prefix+"Window-Minutes", fmt.Sprint(period[k]/60000))
		h.Set(prefix+"Reset-At", fmt.Sprint(now.Add(time.Duration(m.end)*time.Millisecond).Unix()))
	}
	var q auth.QuotaState
	q.ObserveResponseHeadersForProvider("codex", h, now.Add(time.Duration(obs)*time.Millisecond))
	return q
}

func replay(start [4]acct, trace []event, mode string, load float64, days int, refresh bool) (out stats) {
	a := start
	var sel auth.WeightedRoundRobinSelector
	var epochs = map[int64]*Epoch{}
	commits := map[int64]int64{}
	links := map[int64]link{}
	total := 0.
	for _, r := range trace {
		total += r.units()
	}
	// Scale one day to 50 percentage points of aggregate weekly allowance.
	for day := range days {
		for _, r := range trace {
			at := int64(day)*dayMS + r.at
			clock := now.Add(time.Duration(at) * time.Millisecond)
			base := map[string]int64{}
			samples := map[string]Sample{}
			mask := int64(0)
			eligible := 0
			for i := range a {
				b := &a[i]
				slices.SortFunc(b.jobs, func(x, y job) int { return int(x.end - y.end) })
				for len(b.jobs) > 0 && b.jobs[0].end <= at {
					j := b.jobs[0]
					b.jobs = b.jobs[1:]
					for k := range b.meters {
						m := &b.meters[k]
						if j.end >= m.end {
							if k == 1 {
								out.lost[i] += m.rem
							}
							m.end = j.end + period[k]
							m.rem = 100
						}
						m.rem = max(0, m.rem-j.cost*[]float64{6, 1}[k])
						m.obs = j.end
					}
				}
				s := Sample{Active: len(b.jobs), Limit: 2}
				usable := true
				for k, m := range b.meters {
					if m.rem <= 0 && at < m.end {
						usable = false
					}
					if refresh && at-m.obs >= 300000 && at < m.end {
						m.obs = at - (at-m.obs)%300000
					}
					w := Window{Status: "active", Remaining: m.rem, Observed: now.Add(time.Duration(m.obs) * time.Millisecond), Duration: time.Duration(period[k]) * time.Millisecond, Reset: now.Add(time.Duration(m.end) * time.Millisecond)}
					if (mode == "balance" || mode == "balance5m") && at < m.end {
						w.Reset = time.Time{}
					}
					s.Windows = append(s.Windows, w)
				}
				if !usable {
					continue
				}
				eligible++
				if len(b.jobs) >= 2 {
					continue
				}
				mask |= 1 << i
				base[names[i]] = 1
				if strings.HasPrefix(mode, "runtime") {
					s = RuntimeSample(runtimeObservation(*b), "codex_main", len(b.jobs), 2)
				}
				samples[names[i]] = s
			}
			// Simulate one hour of sliding affinity and parent preference.
			old, ok := links[r.sid]
			if !ok || at-old.at >= 3600000 {
				old, ok = links[r.parent]
				ok = ok && r.parent != 0 && at-old.at < 3600000
			}
			bound := ""
			if ok && mask&(1<<old.idx) != 0 {
				bound = names[old.idx]
			}
			if ok && bound == "" && r.parent == 0 {
				b := &a[old.idx]
				if len(b.jobs) == 2 && b.jobs[0].end-at <= 5000 && b.meters[0].rem > 0 && b.meters[1].rem > 0 {
					// Reserve the next slot without advancing the global clock.
					atEnd := b.jobs[0].end + r.ms
					cost := load * 50 * r.units() / total
					b.jobs = append(b.jobs, job{atEnd, cost})
					b.served++
					b.cost += cost
					links[r.sid] = link{old.idx, at}
					continue
				}
			}
			if mask == 0 {
				if eligible == 0 {
					out.quota++
				} else {
					out.capacity++
				}
				continue
			}
			key := r.model*16 + mask
			w := base
			if bound == "" {
				out.free++
			}
			if mode != "static" {
				ep := epochs[key]
				if ep == nil {
					ep = &Epoch{}
					epochs[key] = ep
				}
				before := ep.since
				if !strings.HasPrefix(mode, "runtime") {
					for id := range base {
						if _, ok := factor(clock, "codex_main", samples[id]); !ok {
							samples = map[string]Sample{}
							break
						}
					}
				}
				w = ep.Refresh(clock, "codex_main", base, samples, commits[key], true)
				if ep.since != before {
					commits[key] = 0
				}
				if ep.weights == nil && bound == "" {
					out.fallback++
				}
			}
			id, end := sel.ReserveCandidates(fmt.Sprint("codex:", r.model), pool(w), bound)
			if id == "" || bound != "" && id != bound {
				panic("invalid selection")
			}
			end(true)
			if bound == "" {
				commits[key]++
			}
			i := slices.Index(names[:], id)
			if ok && old.idx != i {
				out.moved++
			}
			links[r.sid] = link{i, at}
			b := &a[i]
			cost := load * 50 * r.units() / total
			b.jobs = append(b.jobs, job{at + r.ms, cost})
			b.served++
			b.cost += cost
		}
	}
	for i, b := range a {
		if b.meters[1].end <= int64(days)*dayMS {
			out.lost[i] += b.meters[1].rem
		}
		out.hits[i] = b.served
		out.used[i] = math.Round(b.cost*10) / 10
		out.lost[i] = math.Round(out.lost[i]*10) / 10
	}
	return
}

func TestReplay(t *testing.T) {
	path := os.Getenv("WUTA_TRACE")
	if path == "" {
		t.Skip("local anonymized input absent")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var a [4]acct
	for i := range a {
		for k := range a[i].meters {
			m := &a[i].meters[k]
			if _, err := fmt.Fscan(f, &m.rem, &m.obs, &m.end); err != nil {
				t.Fatal(err)
			}
		}
	}
	var trace []event
	for {
		var r event
		_, err := fmt.Fscan(f, &r.at, &r.ms, &r.sid, &r.parent, &r.u, &r.h, &r.y, &r.model)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		trace = append(trace, r)
	}
	if len(trace) == 0 {
		t.Fatal("empty trace")
	}
	for _, load := range []float64{0.75, 1, 1.5} {
		for _, mode := range []string{"static", "balance", "pace", "balance5m", "pace5m", "runtime"} {
			var served, unused, peak, fall, free, quota, busy float64
			for phase := range 6 {
				rotated := slices.Clone(trace)
				for i := range rotated {
					rotated[i].at = (rotated[i].at + int64(phase)*dayMS/6) % dayMS
				}
				slices.SortStableFunc(rotated, func(x, y event) int { return int(x.at - y.at) })
				out := replay(a, rotated, mode, load, 7, mode == "pace5m" || mode == "balance5m")
				for i, n := range out.hits {
					served += float64(n)
					unused += out.lost[i]
					peak = max(peak, out.lost[i])
				}
				fall += float64(out.fallback)
				free += float64(out.free)
				quota += float64(out.quota)
				busy += float64(out.capacity)
				n := out.capacity + out.quota
				for _, count := range out.hits {
					if count == 0 {
						t.Error("unused account")
					}
					n += count
				}
				if n != 7*len(trace) {
					t.Fatal(n)
				}
				if phase == 0 {
					t.Logf("%.2fx %s hits=%v weeklyCost=%v unusedAtReset=%v quota=%d busy=%d free=%d fallback=%d moves=%d", load, mode, out.hits, out.used, out.lost, out.quota, out.capacity, out.free, out.fallback, out.moved)
				}
			}
			t.Logf("mean %.2fx %s served=%.1f unused=%.2f maxSingle=%.1f fallback=%.1f%% quota=%.1f busy=%.1f", load, mode, served/6, unused/6, peak, 100*fall/free, quota/6, busy/6)
		}
	}
}
