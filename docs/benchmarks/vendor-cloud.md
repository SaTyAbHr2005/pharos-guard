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

## Copilot Studio

Microsoft waits less than a second and then goes on. The goal of M24 is 99% of the answers in less than 700 ms, at 260 requests a second.

Measured in five runs on 29 December 2026 on the same machine, with `-run TestStudioLoad` and the code of the commit that adds this part: 260 requests a second for 15 seconds, about 6 KB each, in 2,000 conversations. Each request brings a new message, a new answer of a tool and a call. The detectors are pretend and answer after 60 ms. So is Microsoft Entra, but each token is really checked.

| In milliseconds | Best run | Worst run |
|---|---:|---:|
| Half are faster than | 67.6 | 95.4 |
| 95% are faster than | 69.0 | 162.8 |
| **99% are faster than** | **70.2** | **362.6** |
| Slowest answer | 85.5 | 416.7 |

Four of the five runs were close to the best one, and one was much slower. None of the 19,500 answers came after one second, and none was a block by mistake. Real requests can be larger, the network is not in the times, and real detectors can need longer. Then Pharos blocks after 800 ms at the latest.

## Very large requests

Twelve requests at once with 64 MiB of tiny blocks each, the slowest form that we found. All were refused with 503 after 2 to 7 seconds. 1,139 small requests at the same time took at most 4.5 ms. Memory grew by up to 1.8 GB, with a limit of 512 MB for the bodies.
