# Speed of a whole decision

How long a caller waits for a verdict from the running edge. It includes the request over the local address, finding the effects, looking for secrets, reading the session labels, asking the policies, and storing the encrypted event on the disk.

**All numbers are measurements** from one run on 23 December 2026.

| | |
|---|---|
| Commit | `a997758` |
| Machine | Laptop with an AMD Ryzen 7 6800H and 15 GB of usable memory, Windows 11 (build 26300) |
| Versions | Go 1.27.5, cedar-go 1.9.5, modernc.org/sqlite 1.64.0 |
| Command | `go test -run=NONE -bench=Decide -benchtime=1000x ./internal/edge` in `guard/` |
| Method | 1,000 requests for each row, after 200 to warm up. One at a time, all in one session, from a program on the same machine |
| Policies | The six built-in ones |

## Results

In milliseconds.

| Action | First request | Half are faster than | 95% are faster than | 99% are faster than |
|---|---:|---:|---:|---:|
| `cat notes.txt` | 8.9 | 3.5 | 4.1 | 5.6 |
| The example in the [contracts](../contracts.md#3-action), a file sent to an outside site | 7.1 | 3.8 | 4.6 | 6.6 |
| 61 short commands in one line | 11.6 | 8.8 | 9.8 | 11.6 |
| A command with 10 KB of ordinary text | 10.3 | 4.9 | 5.7 | 7.8 |

The target is 50 ms for 95% of actions ([architecture section 4](../architecture.md#time-budget)). The slowest row uses about 20% of it.

Most of the time goes into storing the event. The edge waits until the disk has it, so that a crash cannot lose it. On this machine, storing alone took 2.8 ms for half of the events and 3.5 ms for 95% (`go test -run=NONE -bench=Record -benchtime=3000x ./internal/store`, measured the same day at an earlier commit).

## Not measured

- The time an agent needs to start the hook command. It has [its own page](hook.md).
- Many policies together with a whole decision. The [policies alone](policy-engine.md) were measured with up to 1,000.
- A slow disk, a network drive, Linux and macOS.
- The first request was sent by a test that had already used parts of the program, so the first one after a real start can be slower.
