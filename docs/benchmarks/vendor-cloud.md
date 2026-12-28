# Speed of answers to a vendor cloud

How long a vendor waits for Pharos before a message or a tool call goes on. The goal is from D-009: 95% of the answers in less than 300 ms, at 260 requests a second.

**All numbers are measurements** from six runs, one after the other, on 28 December 2026.

| | |
|---|---|
| Commit | `083643c` |
| Machine | Laptop with an AMD Ryzen 7 6800H and 15 GB of usable memory, Windows 11 (build 26300) |
| Versions | Go 1.27.5, PostgreSQL 18.7 in Docker Desktop with 1 GB of memory |
| Command | `PHAROS_LOAD=1 go test -run TestLoad -v ./cmd/pharos-decision` in `guard/`, with `PHAROS_TEST_POSTGRES` naming an own database for tests |
| Method | 260 signed requests a second for 30 seconds over HTTP, about 90 KB each, in 2,000 conversations that grow. One in four is a tool call. The next request starts at its time, also when others are still open. A new conversation writes up to 50 events |
| Pretend | The detectors: they answer after 60 ms and find nothing. The vendor: its requests are made from its documents |

## Results

In milliseconds, over all six runs.

| | Best run | Worst run |
|---|---:|---:|
| Half are faster than | 67.5 | 76.1 |
| **95% are faster than** | **100.7** | **107.9** |
| 99% are faster than | 114.9 | 132.6 |
| Slowest answer | 151.2 | 252.8 |

All 46,800 requests got an answer, and none was denied by mistake. The 60 ms of the pretend detectors are in these times.

## What this does not say

- **On a busy machine the goal was missed.** In runs of earlier versions right after building programs, 95% took between 1 and 3 seconds, and up to 7% of harmless requests were denied: after two seconds without the database, the risk rule counts. An answer goes out only when its record is on the disk, so a slow disk makes slow answers. A real server needs a disk that confirms a write in a few milliseconds, also when others use it.
- The network between the vendor and Pharos is not in the times.
- Real detectors need longer for long texts. The limit for them is `detector_timeout_ms`.

## Very large requests

Twelve requests at once with 64 MiB of tiny blocks each, the slowest form that we found. All were refused with 503 after 2 to 7 seconds. 1,139 small requests at the same time took at most 4.5 ms. Memory grew by up to 1.8 GB, with a limit of 512 MB for the bodies.
