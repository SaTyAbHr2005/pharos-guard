# Speed of the policy engine

How long the policies take to answer. Everything else that a decision needs is not included, such as reading the action, resolving paths, looking for secrets and writing the event. The edge measures that in M4.

**All numbers are measurements** from one run on 23 December 2026.

| | |
|---|---|
| Commit | `3f47cbc` |
| Machine | Laptop with an AMD Ryzen 7 6800H and 15 GB of usable memory, Windows 11 (build 26300) |
| Versions | Go 1.27.5, cedar-go 1.9.5 |
| Command | `go test -run=NONE -bench=Benchmark -benchtime=1000x ./internal/decision` in `guard/` |
| Method | 1,000 answers for each row, after 200 answers to warm up. Loading: 1,000 times after 5. One at a time |
| Policies | The six built-in ones, filled up with made-up company rules about sites, folders, MCP servers and groups |

## Answering

One action with one effect, and one with ten effects, in milliseconds.

| Policies | Effects | Half are faster than | 95% are faster than | 99% are faster than |
|---:|---:|---:|---:|---:|
| 10 | 1 | 0.005 | 0.012 | 0.056 |
| 10 | 10 | 0.036 | 0.080 | 0.361 |
| 100 | 1 | 0.013 | 0.022 | 0.040 |
| 100 | 10 | 0.108 | 0.177 | 0.499 |
| 1,000 | 1 | 0.116 | 0.146 | 0.222 |
| 1,000 | 10 | 1.033 | 1.362 | 1.729 |

The target for a whole decision is 50 ms for 95% of actions ([architecture section 4](../architecture.md#time-budget)). In the largest case, the policies use about 3% of it.

## Silent policies

With 1,000 policies and ten effects, in milliseconds.

| Silent policies that match | Half are faster than | 95% are faster than | 99% are faster than |
|---:|---:|---:|---:|
| 1 | 2.046 | 2.596 | 2.933 |
| 10 | 11.53 | 12.43 | 13.40 |

**Each silent policy that matches costs about one more answer.** By this estimate, around 45 of them matching the same action would use the whole 50 ms. Silent policies that do not match were not measured.

## Loading

The edge will do this when it starts and when its policies change. In milliseconds.

| Policies | Half are faster than | 95% are faster than | 99% are faster than |
|---:|---:|---:|---:|
| 10 | 0.139 | 0.492 | 0.705 |
| 100 | 1.710 | 7.708 | 14.72 |
| 1,000 | 19.95 | 35.03 | 40.13 |

## What this does not show

- Runs differ. A shorter run on the same day gave 2.4 ms instead of 1.4 ms for 95% of the largest case.
- Linux, macOS, slower machines and several actions at the same time were not measured.
- The first answer after a program starts is measured with the edge in M4.
- The policies are made up. Real rules can be longer.
