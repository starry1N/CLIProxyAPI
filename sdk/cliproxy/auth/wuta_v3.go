package auth

import (
	"context"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/wutav3"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

var liveV3 *wutav3.Router
var startV3 sync.Once

// EnableWutaV3 attaches passive accounting only on a provisioned deployment.
func EnableWutaV3(m *usage.Manager) {
	startV3.Do(func() {
		r, err := wutav3.Load(wutav3.Seed)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Error("wuta-v3 invalid seed")
			}
			return
		}
		liveV3 = r
		m.SetLocalAccounting(v3Usage{r})
		m.RegisterNamed("wuta-v3", v3Checkpoint{r})
		log.Info("wuta-v3 enabled threshold=5 slots=2")
	})
}

type v3Usage struct{ r *wutav3.Router }

func (v v3Usage) HandleUsage(_ context.Context, u usage.Record) {
	if u.Provider != "codex" || u.AuthID == "" {
		return
	}
	at := time.Now()
	var q QuotaState
	q.ObserveResponseHeadersForProvider("codex", u.ResponseHeaders, at)
	units := 0.
	if !u.Failed {
		d := u.Detail
		cached := max(d.CachedTokens, d.CacheReadTokens)
		units = float64(max(0, d.InputTokens-cached)) + .1*float64(cached) + 5*float64(d.OutputTokens)
	}
	v.r.Record(u.AuthID, at.UnixMilli(), units, v3Snapshot(q))
}

type v3Checkpoint struct{ r *wutav3.Router }

func (v v3Checkpoint) HandleUsage(_ context.Context, u usage.Record) {
	if u.Provider != "codex" || u.AuthID == "" {
		return
	}
	if err := v.r.Checkpoint(wutav3.Seed, time.Now().UnixMilli()); err != nil {
		log.Warn("wuta-v3 checkpoint failed")
	}
}
func v3Snapshot(q QuotaState) wutav3.Snapshot {
	var s wutav3.Snapshot
	s.At = q.ObservedAt.UnixMilli()
	for _, prefix := range []string{"X-Codex-Primary-", "X-Codex-Secondary-"} {
		used, e := strconv.ParseFloat(q.Signals[prefix+"Used-Percent"], 64)
		if e != nil {
			continue
		}
		reset, _ := strconv.ParseInt(q.Signals[prefix+"Reset-At"], 10, 64)
		if reset == 0 {
			if sec, e := strconv.ParseInt(q.Signals[prefix+"Reset-After-Seconds"], 10, 64); e == nil {
				reset = q.ObservedAt.Unix() + sec
			}
		}
		switch q.Signals[prefix+"Window-Minutes"] {
		case "300":
			s.Short = 100 - used
			s.Reset = reset * 1000
		case "10080":
			s.Week = 100 - used
			s.Weekly = reset * 1000
		}
	}
	return s
}
func v3State(a *Auth) {
	if liveV3 != nil && a != nil && a.Provider == "codex" {
		liveV3.State(a.ID, a.Disabled, time.Now().UnixMilli())
	}
}
func v3Begin(a *Auth) func() {
	if liveV3 != nil && a != nil && a.Provider == "codex" {
		return liveV3.Begin(a.ID)
	}
	return func() {}
}
func useV3(available []*Auth) bool {
	if liveV3 == nil || len(available) == 0 {
		return false
	}
	for _, a := range available {
		if a == nil || a.Provider != "codex" {
			return false
		}
	}
	return true
}

func v3Weights(available []*Auth, weights []int64, ids []string) ([]int64, []string) {
	byID := make(map[string]*Auth, len(available))
	for _, a := range available {
		byID[a.ID] = a
	}
	c := make([]wutav3.Candidate, len(ids))
	for i, id := range ids {
		a := byID[id]
		if a == nil {
			return weights, ids
		}
		c[i] = wutav3.Candidate{ID: id, Base: weights[i], Quota: v3Snapshot(a.Quota)}
	}
	w := liveV3.Weights(time.Now().UnixMilli(), c)
	var ww []int64
	var ii []string
	for i, n := range w {
		if n > 0 {
			ww = append(ww, n)
			ii = append(ii, ids[i])
		}
	}
	if len(ii) == 0 {
		return weights, ids
	}
	return ww, ii
}
