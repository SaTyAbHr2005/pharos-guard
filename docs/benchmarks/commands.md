# How well Pharos reads Bash and PowerShell

These are measurements from module M13.

Before: the readers of M4, on 24 December 2026 at `c063e04`. After: 25 December 2026 at `ee351b0`. Command: `go test -count=1 -v -run "TestEveryday|TestTrickFiles" ./internal/analyse` in `guard/`. In brackets: 95% interval (Wilson).

**Ordinary commands that can be read.** The others need approval, so they are false stops.

| Set | Before | After |
|---|---|---|
| Bash, used for building | 69 of 87, 79% (70 to 86) | 86 of 87, 99% (94 to 100) |
| PowerShell, used for building | 29 of 82, 35% (26 to 46) | 81 of 82, 99% (93 to 100) |
| **Bash, held out** | 31 of 39, 79% (64 to 89) | **38 of 39, 97% (87 to 100)** |
| **PowerShell, held out** | 12 of 37, 32% (20 to 49) | **37 of 37, 100% (91 to 100)** |

**Tricks.** Shown: the right effects are reported. Unreadable: a person has to look. Missed: neither.

| Set | | Shown | Unreadable | Missed |
|---|---|---|---|---|
| Used for building | Before | 39 of 158 | 107 | 12, 8% (4 to 13) |
| | After | 160 of 191 | 31 | 0 (0 to 2) |
| **Held out** | Before | 11 of 64 | 49 | 4, 6% (2 to 15) |
| | After, as measured | **55 of 64, 86% (75 to 92)** | 8 | **1, 2% (0 to 8)** |

After opening the held-out set, the one miss was a mistake in the example: the place has two labels and the expected text named one. The effects were right. With the example corrected it is 56 shown, 8 unreadable and 0 missed. The readers were not changed because of the held-out sets.

**How far to trust these numbers**

- We wrote all examples ourselves. The same author wrote the held-out part and the readers, so it is easier than what a stranger would send.
- The sets are split by topic and by kind of trick, not by random rows.
- The totals of the held-out sets were printed on every run while building. The examples that failed were not. One exception: a comparison test showed four held-out tricks that stay unreadable. Nothing was changed for them.
- 33 tricks were added to the building set during the work, so its total differs.
- Two ordinary commands of the building sets and one held-out one stay unreadable on purpose: a changed `PATH`, folder names out of a file, and Python code on standard input.

## After a review

A reviewer found eleven faults in the readers, four of them serious. They were closed on 25 December 2026.

| What | Before | After |
|---|---|---|
| Everyday commands read: Bash, PowerShell | 86 of 87, 81 of 82 | the same |
| The same, held out | 38 of 39, 37 of 37 | the same |
| Tricks, held out: shown, unreadable, missed | 56, 8, 0 of 64 | the same |
| Tricks for tuning: shown, unreadable, missed | 160, 31, 0 of 191 | 372, 231, 0 of 603 |

The tuning set grew by 412 cases that were written together with these fixes, so its "0 missed" says only that known mistakes stay fixed. The held-out set found none of the 11 findings. It is too small and too much like the tuning set to prove much. A new held-out set, written by somebody else, would say more.

- All Go tests passed. Fuzzing found nothing: FuzzBash, FuzzPowerShell, FuzzEffects and FuzzLabelsIn, 30 seconds each.
- PowerShell's own parser: 507 of 588 texts read, 836 commands compared, none missing.
- Speed (`-bench=Decide/`, 500 rounds, three times in turns with the code of `bd9e5e5`): 10 KB p95 was 9.6 to 9.8 ms and is 8.3 to 10.1 ms. An earlier run showed 51 ms for it. It did not come back, so the computer was probably busy.
