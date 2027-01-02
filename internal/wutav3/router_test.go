package wutav3

import (
	"fmt"
	"testing"
	"time"
)

func TestFixedThreshold(t *testing.T) {
	now := int64(1800000000000)
	r := New()
	var c []Candidate
	for i := 0; i < 6; i++ {
		c = append(c, Candidate{fmt.Sprint(i), 1, Snapshot{now, 100, 100, now + int64(i+1)*1000000, now + 600000000}})
	}
	w := r.Weights(now, c[:5])
	if w[0] != 1 || w[1] != 0 {
		t.Fatal(w)
	}
	w = r.Weights(now, c)
	for _, v := range w {
		if v != maxWeight {
			t.Fatal(w)
		}
	}
	done := r.Begin("0")
	defer done()
	done2 := r.Begin("0")
	w = r.Weights(now, c[:5])
	if w[0] != 0 || w[1] != 1 {
		t.Fatal(w)
	}
	done2()
	done2()
	if r.get("0").active != 1 {
		t.Fatal("release")
	}
	c[0].Quota = Snapshot{now + 1, 0, 100, now + 1000, now + 600000000}
	w = r.Weights(now+1, c)
	if w[1] != 1 || w[0] != 0 {
		t.Fatal(w)
	}
}
func TestHistoryAndRecovery(t *testing.T) {
	now := int64(1800000000000)
	r := New()
	var c []Candidate
	for i := 0; i < 6; i++ {
		c = append(c, Candidate{fmt.Sprint(i), 1, Snapshot{now, 100, 100, now + 1000000, now + 600000000}})
	}
	r.Record("1", now-300000, 10000, Snapshot{})
	r.State("2", true, now-4000000)
	r.State("2", false, now)
	r.State("3", false, now)
	w := r.Weights(now, c)
	if !(w[1] < w[0] && w[2] < w[0] && w[3] > w[0]) {
		t.Fatal(w)
	}
}
func TestCheckpoint(t *testing.T) {
	path := t.TempDir() + "/seed"
	r := New()
	now := time.Now().UnixMilli()
	r.Record("x", now, 123, Snapshot{now, 20, 40, now + 20000, now + 80000})
	if err := r.Checkpoint(path, now); err != nil {
		t.Fatal(err)
	}
	b, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if a := b.get("x"); a.Short != 20 || a.sum(now-1, now+1) != 123 {
		t.Fatal(a)
	}
}
