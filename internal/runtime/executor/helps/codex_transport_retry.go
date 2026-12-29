package helps

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/httpfetch"
)

// DoCodexTransportRetry retries only replayable pre-response transport failures.
// It retains the prepared headers, body, client and credential for two retries, delayed by one and three seconds.
func DoCodexTransportRetry(client httpfetch.Doer, req *http.Request) (*http.Response, error) {
	current := req.Clone(req.Context())
	for attempt := 0; ; attempt++ {
		resp, err := client.Do(current)
		if err == nil || resp != nil || attempt >= 2 || req.Context().Err() != nil || !codexTransientTransport(err) || (req.Body != nil && req.Body != http.NoBody && req.GetBody == nil) {
			return resp, err
		}
		timer := time.NewTimer(time.Duration(1+2*attempt) * time.Second)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		case <-timer.C:
		}
		current = req.Clone(req.Context())
		if req.GetBody != nil {
			body, errBody := req.GetBody()
			if errBody != nil {
				return nil, errBody
			}
			current.Body = body
		}
	}
}
func codexTransientTransport(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
