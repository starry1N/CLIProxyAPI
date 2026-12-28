# Offline weight experiment

Run from the CPA checkout with Go 1.26.10 or newer.

    go test -race -v ./internal/routinglab
    go test -bench=. -benchmem ./internal/routinglab
    go vet ./internal/routinglab

The experiment uses synthetic snapshots and the native WeightedRoundRobinSelector.ReserveCandidates API. Production code does not import this package. No credentials or online requests are needed.

Use one Epoch per fixed eligible model and priority pool. Refresh takes normalized, model-scoped quota windows and sampled execution counts. The simulation driver supplies settled status and the number of free selections committed since adoption. An invalid sample falls back to static weights at the next settled boundary. A fresh proposal can replace old weights after 30 seconds, a 5% change and at least ceil(total/minimum positive weight) free commits. A 15-minute age limit permits a new proposal even at low traffic. These are experimental values. The age limit may still cause starvation at very low rates. There is no guarantee of progress if a pool never settles.

In the fixed synthetic distribution test, A, B and C received 4991, 2292 and 2717 of 10000 picks. With alternating 9-to-1 and 10-to-1 vectors, B received 0 of 1000 picks with immediate updates and 91 with guarded updates. This stress case exercises Update directly. TestRefreshExpiry covers the Refresh wrapper separately.

The bound-ID check exercises selector accounting only. Full session binding, queue admission, snapshot transport, identity resolution, sustained traffic and production latency remain untested.
