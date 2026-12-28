# Offline weight experiment

Run from the CPA checkout with Go 1.26.10 or newer.

    go test -race -v ./internal/routinglab
    go test -bench=. -benchmem ./internal/routinglab
    go vet ./internal/routinglab

The experiment uses synthetic snapshots and the native WeightedRoundRobinSelector.ReserveCandidates API. Production code does not import this package. No credentials or online requests are needed.

Use one Epoch per fixed eligible model and priority pool. Refresh takes normalized, model-scoped quota windows and sampled execution counts. The simulation driver supplies settled status and the number of free selections committed since adoption. An invalid sample falls back to static weights at the next settled boundary. A fresh proposal can replace old weights after 30 seconds, a 5% change and at least ceil(total/minimum positive weight) free commits. A 15-minute age limit permits a new proposal even at low traffic. These are experimental values. The age limit may still cause starvation at very low rates. There is no guarantee of progress if a pool never settles.

In the fixed synthetic distribution test, A, B and C received 4991, 2292 and 2717 of 10000 picks. With alternating 9-to-1 and 10-to-1 vectors, B received 0 of 1000 picks with immediate updates and 91 with guarded updates. This stress case exercises Update directly. TestRefreshExpiry covers the Refresh wrapper separately.

The bound-ID check exercises selector accounting only. Full session binding, queue admission, snapshot transport, identity resolution, sustained traffic and production latency remain untested.

## Reset-aware replay

Run with WUTA_TRACE set to the absolute path of a private trace and use
`go test -count=1 -v -run TestReplay ./internal/routinglab`. Without the trace the test skips.
The first eight rows are pairs of five-hour and weekly meters for four accounts.
Each meter contains remaining percent, observation offset and reset offset in ms.
Subsequent rows contain start offset in ms, latency in ms, opaque session and
parent numbers, uncached input, cache reads, output and opaque model number.
The trace stays outside Git.

The replay repeats one day seven times at six four-hour offsets. Load scales
cost only. Estimated units equal uncached input plus 0.1 times cache reads
plus 5 times output. The baseline day consumes 50 aggregate weekly percentage
points, with six times the percentage charged to five-hour windows. These
are scenario assumptions, not a provider billing formula. All models share
the same quota scope. A completion past a boundary opens a fresh simulated
window. An expired meter remains unknown to the scorer until observed again.
The 5m scenarios simulate fresher observations within valid windows only.

The native selector handles free and bound picks. Sliding one-hour affinity,
parent preference, two slots and one short wait reservation per account are
approximations. Busy counts measure lack of immediately simulated capacity,
not predicted HTTP errors. No full queue, transport retries, actual failed
requests, external consumption or changed cache costs are replayed.
The phases reuse one sample and are not independent trials. Compare the sum
of unused weekly percentages across four accounts at their first resets.
The maximum single value is the worst individual remainder across phases.

## CPA runtime observations and independent fallback

The runtime replay passes synthetic response headers through the existing CPA
QuotaState.ObserveResponseHeadersForProvider and reads Signals and ObservedAt
with RuntimeSample. It performs no HTTP query. A missing-header response preserves
the prior observation. The replay still assumes every successful completion
contains both windows. Real transport gaps and incomplete headers need integration
validation. Scope is supplied explicitly from the existing normalized mapping.
Malformed or incomplete windows degrade the account.

Propose now gives each unknown account a neutral 50% quota estimate, a neutral
reset factor and its known capacity factor. This is an experimental estimate,
not a declaration of its real balance. All-unknown pools use static weights.
The existing epoch guard remains unchanged, so proposals need not apply
immediately. The native selector owns all allocation credits and reservations.

The baseline replay modes explicitly retain pool-wide fallback for comparison.
Only runtime uses independent fallback and the native header collector.
Across six phase offsets the normal-cost scenario reduced all-pool fallback
from 77.0% to 11.6%, while mean served requests fell from 9919.2 to 9903.5 of
9940. Total unused weekly percentage points increased from 21.07 to 21.40.
All four accounts received traffic in every scenario. These results do not
establish higher utilization or better throughput. Runtime freshness alone
does not fix affinity constraints, epoch resets or the scoring formula.
