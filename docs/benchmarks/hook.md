# Speed of the hook command

How long an agent waits because of Pharos. The first part is about Claude Code, the last about Codex.

Claude Code starts `pharos-edge hook claude_code` before each tool call and again after it. Each time, the command reads the message, checks that it talks to the real edge, asks for a decision and prints the answer.

**All numbers are measurements** from one run on 24 December 2026.

| | |
|---|---|
| Commit | `25b8654` |
| Machine | Laptop with an AMD Ryzen 7 6800H and 15 GB of usable memory, Windows 11 (build 26300) |
| Versions | Go 1.27.5 |
| Command | `go test -run=NONE -bench=Hook -benchtime=200x ./cmd/pharos-edge` in `guard/` |
| Method | 200 times for each row, after 10 to warm up. One at a time, with real messages of Claude Code 2.1.357. The program is the test binary, which is larger than the real one |
| Policies | The six built-in ones |

## Results

In milliseconds.

| | Half are faster than | 95% are faster than | 99% are faster than |
|---|---:|---:|---:|
| Before a tool call | 39.8 | 42.1 | 44.0 |
| After a tool call | 39.1 | 40.5 | 41.9 |
| **Both, for one tool call** | **77.9** | **81.4** | **85.7** |
| Before a tool call, with the edge stopped | 38.6 | 40.0 | 40.5 |

So Pharos adds about 0.08 seconds to each tool call on this machine. For comparison: a whole test session with one tool call took between 3 and 8 seconds.

Most of this time is Windows starting a program. The real program, without the test code, took 16.6 ms only to start and print its help, and 67.6 ms for both hooks of one call (half of 200 runs were faster, measured the same day with a script and the build before the check of the edge was added).

## Codex

Codex starts each hook through PowerShell, and that takes much longer than Pharos itself. Measured on the same machine on 24 December 2026 with a script, 60 times for each row, with a real message of Codex 0.180.0, PowerShell 7 and other programs running at the same time. In milliseconds.

| For one hook | Half are faster than | 95% are faster than |
|---|---:|---:|
| Pharos alone | 36.4 | 52.1 |
| PowerShell alone, with an empty command | 252.5 | 369.8 |
| **Pharos started through PowerShell, as Codex does it** | **302.3** | **426.1** |

A tool call has two hooks, so Codex waits about 0.6 seconds more for each one. Pharos cannot change that.

## Not measured

- Linux and macOS.
- Several tool calls at the same moment.
- A computer that is busy, or a virus scanner that checks each start more closely.
- Large messages, such as a file of 1 MB.
