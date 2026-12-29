package helps

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type codexRetryDoer func(*http.Request) (*http.Response, error)

func (f codexRetryDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }
func TestCodexTransportRetries(t *testing.T) {
	for _, count := range []int{1, 2, 3, 4} {
		t.Run(string(rune('0'+count)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				req, _ := http.NewRequest("POST", "https://example.invalid", strings.NewReader("payload"))
				req.Header.Set("Authorization", "synthetic")
				n := 0
				start := time.Now()
				r, e := DoCodexTransportRetry(codexRetryDoer(func(r *http.Request) (*http.Response, error) {
					n++
					expected := []time.Duration{0, time.Second, 4 * time.Second}[n-1]
					if time.Since(start) != expected {
						t.Fatalf("attempt %d at %v, want %v", n, time.Since(start), expected)
					}
					b, _ := io.ReadAll(r.Body)
					if string(b) != "payload" || r.Header.Get("Authorization") != "synthetic" {
						t.Fatal("replay changed")
					}
					if n < count {
						return nil, io.ErrUnexpectedEOF
					}
					return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
				}), req)
				if n != min(3, count) || time.Since(start) != []time.Duration{0, time.Second, 4 * time.Second}[n-1] {
					t.Fatal(n, time.Since(start))
				}
				if count > 3 {
					if !errors.Is(e, io.ErrUnexpectedEOF) {
						t.Fatal(e)
					}
				} else if e != nil || r.StatusCode != 200 {
					t.Fatal(e)
				}
			})
		})
	}
}
func TestCodexTransportNoResponseRetry(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500, 503} {
		n := 0
		req, _ := http.NewRequest("POST", "https://example.invalid", nil)
		r, e := DoCodexTransportRetry(codexRetryDoer(func(*http.Request) (*http.Response, error) {
			n++
			return &http.Response{StatusCode: status, Body: http.NoBody}, nil
		}), req)
		if e != nil || r.StatusCode != status || n != 1 {
			t.Fatal(n, e)
		}
	}
}
func TestCodexTransportCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://example.invalid", nil)
		n := 0
		done := make(chan error, 1)
		go func() {
			_, e := DoCodexTransportRetry(codexRetryDoer(func(*http.Request) (*http.Response, error) { n++; return nil, io.EOF }), req)
			done <- e
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !errors.Is(<-done, context.Canceled) || n != 1 {
			t.Fatal(n)
		}
	})
}

// This transport models net/http closing a failed upload before returning.
type codexRetryRoundTripper struct {
	calls int
	t     *testing.T
}

func (tr *codexRetryRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.calls++
	body, err := io.ReadAll(req.Body)
	if err != nil {
		tr.t.Fatal(err)
	}
	if string(body) != "payload" || req.Header.Get("X-Test") != "preserved" {
		tr.t.Fatal("replay changed request")
	}
	if err := req.Body.Close(); err != nil {
		tr.t.Fatal(err)
	}
	if tr.calls < 3 {
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
}
func TestCodexTransportRetryWithStreamClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		req, _ := http.NewRequest("POST", "https://example.invalid", strings.NewReader("payload"))
		req.Header.Set("X-Test", "preserved")
		tr := &codexRetryRoundTripper{t: t}
		start := time.Now()
		resp, err := DoCodexTransportRetry(StreamRequestClient{Client: &http.Client{Transport: tr}}, req)
		if err != nil {
			t.Fatalf("retry failed after %d attempts: %v", tr.calls, err)
		}
		if resp.StatusCode != 200 || tr.calls != 3 || time.Since(start) != 4*time.Second {
			t.Fatalf("status=%d attempts=%d delay=%v", resp.StatusCode, tr.calls, time.Since(start))
		}
		replay, err := req.GetBody()
		if err != nil {
			t.Fatal("original replay factory invalidated:", err)
		}
		defer func() { _ = replay.Close() }()
		body, err := io.ReadAll(replay)
		if err != nil || string(body) != "payload" {
			t.Fatal("original factory changed")
		}
	})
}

type codexRetryTransportFunc func(*http.Request) (*http.Response, error)

func (f codexRetryTransportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestCodexStreamRetryStopsOnResponseOrCancellation(t *testing.T) {
	for _, status := range []int{0, 401, 403, 429, 500, 503} {
		synctest.Test(t, func(t *testing.T) {
			req, _ := http.NewRequest("POST", "https://example.invalid", strings.NewReader("payload"))
			calls := 0
			transport := codexRetryTransportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				_ = r.Body.Close()
				if status == 0 {
					return nil, context.Canceled
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: http.NoBody, Request: r}, nil
			})
			resp, err := DoCodexTransportRetry(StreamRequestClient{Client: &http.Client{Transport: transport}}, req)
			if calls != 1 {
				t.Fatalf("unexpected retry: %d", calls)
			}
			if status == 0 {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			} else if err != nil || resp.StatusCode != status {
				t.Fatal(resp, err)
			}
		})
	}
}
