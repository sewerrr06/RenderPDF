# Local performance measurements

Measurements taken on 18 December 2026 with Docker Desktop on Apple Silicon, 8 virtual CPUs and 7.65 GiB available to Docker. Other local services were running. The API had a 1536 MiB memory limit, six renderer slots and Typst 0.14.2. Requests used localhost HTTP, distinct JSON values, a one-page bilingual table, fresh Typst processes, authentication, quota accounting, job persistence and binary responses. The benchmark validates PDF headers and end markers. It runs one preliminary request per series before measuring the group.

| Concurrent clients | Measured requests | Valid PDFs | p50 | p95 | p99 | PDFs/s | Peak sampled Go RSS |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 50 | 50 | 25.7 ms | 63.8 ms | 83.3 ms | 28.66 | 69.51 MiB |
| 6 | 50 | 50 | 33.2 ms | 86.8 ms | 111.9 ms | 147.78 | 69.51 MiB |
| 200 | 200 | 200 | 691.1 ms | 831.7 ms | 849.4 ms | 234.12 | 71.18 MiB |
| 200 | 200 | 200 | 541.1 ms | 627.1 ms | 654.8 ms | 288.00 | 74.33 MiB |

The 200-client p95 target of 100 ms failed in both runs. The low-concurrency median was below 50 ms. This does not guarantee all documents finish within 50 ms. The two bursts lasted under a second each. The API cgroup high-water mark reached about 89.3 MiB and reported zero OOM kills. The RSS samples exclude child processes. A long soak test is still required to establish memory stability. No price or speed comparison against hosted alternatives has been performed.

Run `python3 scripts/benchmark.py -n 200 -c 200` with the local stack running. This creates a temporary API key, consumes 201 quota units and revokes the key even when the latency threshold fails. Allow the sliding window to clear between large groups.

For the next experiment compare a pool of long-lived isolated Typst workers against the CLI on identical documents. Measure queue wait, SQL admission, compilation and PDF transfer separately. Verify memory reclamation and per-job isolation before changing the default. Test multiple replicas with the same total CPU budget, then vary the budget. Avoid caching responses with customer data to inflate throughput.
