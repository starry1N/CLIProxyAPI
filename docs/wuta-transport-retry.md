# Wuta pre-response Codex HTTP retries

The common Codex HTTP sender retries a replayable transport failure twice,
waiting one second before the first retry and three seconds before the second
retry on the original credential and client.
The retry applies before an HTTP response exists. EOF, unexpected EOF,
connection reset/refusal, broken pipe and transport timeouts qualify.
Cancellation, request deadline expiry, non-replayable bodies, HTTP responses
(including 401/403/429/500) and failures after response headers are excluded.
Existing routing and credential switching run after transport retries fail.
The existing zstd format fallback retains its separate behavior.

No payload rules or credential selection are rerun. Queue admission remains
held during transport retry. Each send has at most two transport retries.
A failed POST may already have reached the upstream. Retrying image generation
can cause duplicate work or charges when the upstream cannot deduplicate it.
WebSocket and mid-stream failures are outside this change.

Validation uses synthetic requests and Go synctest, including body/header
replay, exhaustion, HTTP error pass-through and cancellation. The existing
compression retry regression, race tests, vet and server build passed.
