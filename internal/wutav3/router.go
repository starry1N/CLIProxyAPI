// Package wutav3 supplies fixed-threshold weights for eligible Codex tiers.
package wutav3

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

const Seed = "/data/runtime/gateway/wuta-v3.seed"
const threshold = 5
const maxWeight = 1000000

type event struct {
	at    int64
	units float64
}
type Snapshot struct {
	At            int64
	Short, Week   float64
	Reset, Weekly int64
}
type account struct {
	Snapshot
	history                            []event
	active                             int
	joined, previous, start, recovered int64
	disabled                           bool
}
type Router struct {
	mu       sync.Mutex
	accounts map[string]*account
	lastLog  int64
	saved    int64
}

func New() *Router { return &Router{accounts: map[string]*account{}} }
func (r *Router) get(id string) *account {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
	if r.accounts[key] == nil {
		r.accounts[key] = &account{}
	}
	return r.accounts[key]
}
func (a *account) observe(q Snapshot) {
	if q.At < a.At || q.Reset <= q.At || q.Weekly <= q.At || !(q.Short >= 0 && q.Short <= 100 && q.Week >= 0 && q.Week <= 100) {
		return
	}
	if a.Reset > 0 && q.At >= a.Reset {
		a.previous, a.start = a.start, a.Reset
	} else if a.start == 0 {
		a.start = q.Reset - 18000000
	}
	a.Snapshot = q
}
func Load(path string) (*Router, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := New()
	scan := bufio.NewScanner(f)
	now := time.Now().UnixMilli()
	for scan.Scan() {
		var key string
		var e event
		var q Snapshot
		if _, err := fmt.Sscan(scan.Text(), &key, &e.at, &e.units, &q.Short, &q.Reset, &q.Week, &q.Weekly); err != nil || len(key) != 64 || !(e.units >= 0 && e.units < 1e15) {
			return nil, fmt.Errorf("invalid V3 seed")
		}
		if e.at < now-604800000 || e.at > now {
			continue
		}
		a := r.accounts[key]
		if a == nil {
			a = &account{joined: e.at}
			r.accounts[key] = a
		}
		if e.units > 0 {
			a.history = append(a.history, e)
		}
		q.At = e.at
		a.observe(q)
	}
	return r, scan.Err()
}
func (r *Router) State(id string, disabled bool, now int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.get(id)
	if a.joined == 0 {
		a.joined = now
	}
	if a.disabled && !disabled {
		a.recovered = now
	}
	a.disabled = disabled
}
func (r *Router) Begin(id string) func() {
	r.mu.Lock()
	a := r.get(id)
	a.active++
	r.mu.Unlock()
	return sync.OnceFunc(func() { r.mu.Lock(); a.active--; r.mu.Unlock() })
}
func (r *Router) Record(id string, at int64, units float64, q Snapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.get(id)
	a.observe(q)
	if units <= 0 {
		return
	}
	a.history = append(a.history, event{at, units})
	i := sort.Search(len(a.history), func(i int) bool { return a.history[i].at >= at-604800000 })
	a.history = a.history[i:]
}
func (a *account) sum(from, to int64) float64 {
	i := sort.Search(len(a.history), func(i int) bool { return a.history[i].at >= from })
	total := 0.
	for _, e := range a.history[i:] {
		if e.at >= to {
			break
		}
		total += e.units
	}
	return total
}

type Candidate struct {
	ID    string
	Base  int64
	Quota Snapshot
}
type metric struct {
	a                 *account
	rate, trust       [3]float64
	day, score, quota float64
}

func (r *Router) Weights(now int64, c []Candidate) []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := make([]metric, len(c))
	var sums, trust [3]float64
	dayStart := (now+28800000)/86400000*86400000 - 28800000
	mean, capacity := 0., 0.
	var earliest int64
	free := 0
	for i, v := range c {
		a := r.get(v.ID)
		a.observe(v.Quota)
		x := &m[i]
		x.a = a
		x.quota = 1
		if a.active < 2 {
			free++
		}
		if a.Reset > now && a.Weekly > now {
			capacity += min(1., a.Short/50, a.Week/10)
			if a.active < 2 && a.Short > 0 && a.Week > 0 && (earliest == 0 || a.Reset < earliest) {
				earliest = a.Reset
			}
			if now-a.At < 900000 {
				x.quota = min(1., max(.02, (a.Short-3)/(97*max(.05, float64(a.Reset-now)/18000000))), max(.02, (a.Week-5)/(95*max(.05, float64(a.Weekly-now)/604800000))))
			}
		} else {
			capacity += .5
		}
		if len(a.history) == 0 {
			continue
		}
		for j, from := range []int64{now - 1800000, a.previous, now - 604800000} {
			to := now + 1
			if j == 1 {
				if from == 0 {
					continue
				}
				to = a.start
			}
			first := max(from, a.history[0].at)
			if first >= to {
				continue
			}
			x.rate[j] = a.sum(first, to) / float64(to-first)
			x.trust[j] = float64(to-first) / float64(to-from)
			sums[j] += x.rate[j] * x.trust[j]
			trust[j] += x.trust[j]
		}
		x.day = a.sum(dayStart, now+1) + a.sum(now-1800000, now+1)
		mean += x.day / float64(len(c))
	}
	if free == 0 {
		return nil
	}
	critical := capacity <= threshold && earliest > 0
	if now-r.lastLog >= 60000 {
		log.Infof("wuta-v3 threshold=5 candidates=%d free=%d capacity=%.2f earliest=%t", len(c), free, capacity, critical)
		r.lastLog = now
	}
	peak := 0.
	for i, x := range m {
		a := x.a
		if a.active >= 2 {
			continue
		}
		load := 0.
		for j, share := range []float64{.5, .3, .2} {
			ratio := 1.
			if sums[j] > 0 {
				ratio += x.trust[j] * (x.rate[j]*trust[j]/sums[j] - 1)
			}
			load += share * ratio
		}
		ratio := 1.
		if mean > 0 {
			ratio = x.day / mean
		}
		history := min(1.5, max(.5, 1/(.5+.5*load)))
		d := 1 / (.3 + .7*ratio)
		fair := min(1.5, max(.35, 1/(.55+.45*ratio))) * math.Sqrt(min(2., max(.25, d))*math.Sqrt(history)*d)
		m[i].score = float64(c[i].Base) * fair * x.quota * math.Pow(float64(2-a.active)/2, 2)
		peak = max(peak, m[i].score)
	}
	w := make([]int64, len(c))
	if critical {
		for i, x := range m {
			a := x.a
			if a.active < 2 && a.Reset == earliest && a.Short > 0 && a.Week > 0 && a.Weekly > now {
				w[i] = 1
			}
		}
		return w
	}
	if peak <= 0 {
		return nil
	}
	for i, x := range m {
		if x.score > 0 {
			w[i] = max(1, int64(math.Round(maxWeight*x.score/peak)))
		}
	}
	top := int64(16 * maxWeight)
	for i, x := range m {
		f := int64(16)
		if age := now - x.a.joined; age >= 0 && age < 3600000 {
			f += 4 * (4 - age/900000)
		}
		w[i] *= f
		top = max(top, w[i])
	}
	for i, x := range m {
		if w[i] == 0 {
			continue
		}
		w[i] = max(1, int64(math.Round(float64(w[i])*maxWeight/float64(top))))
		if age := now - x.a.recovered; age >= 0 && age < 900000 {
			w[i] = max(1, w[i]*(1+age/300000)/4)
		}
	}
	return w
}

// Checkpoint the last seven days without blocking selection on disk I/O.
func (r *Router) Checkpoint(path string, now int64) error {
	r.mu.Lock()
	if now-r.saved < 60000 {
		r.mu.Unlock()
		return nil
	}
	r.saved = now
	copyOf := map[string]account{}
	for key, a := range r.accounts {
		copyOf[key] = *a
	}
	r.mu.Unlock()
	f, err := os.CreateTemp(filepath.Dir(path), ".v3-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	w := bufio.NewWriter(f)
	for key, a := range copyOf {
		for _, e := range a.history {
			if e.at >= now-604800000 {
				fmt.Fprintln(w, key, e.at, e.units, 0, 0, 0, 0)
			}
		}
		if a.At >= now-604800000 {
			fmt.Fprintln(w, key, a.At, 0, a.Short, a.Reset, a.Week, a.Weekly)
		}
	}
	err = w.Flush()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
