# How well Pharos reads Python, SQL and hidden code

These are measurements from module M13.

25 December 2026, Windows 11, Python 3.11, other programs running. Command: `py -3.11 server/tests/detect_measure.py held_out`.

**All examples were written by us**, by the same builder that wrote the detectors, so real attackers will do better than these numbers say. The examples were committed before the Python and shell readers were written (cd3ccdb). For SQL, the reader existed first. The parts are split by kind of trick. The held-out part was run for the first time when the detectors were finished, at commit b33c1c6. These are the numbers that count:

| First run, never used for tuning | Result | 95% interval | One regular expression |
|---|---|---|---|
| Python: every effect found with its target | 46 of 47 | 89% to 100% | 37 of 47 have a suspicious word |
| Python: nothing risky said at all | 1 of 47 | 0% to 11% | |
| Python: false alarms | 0 of 12 | 0% to 24% | 1 of 12 |
| SQL: every effect and finding | 21 of 26 | 62% to 91% | 21 of 26 |
| SQL: nothing risky said at all | 0 of 26 | 0% to 13% | |
| SQL: false alarms | 0 of 10 | 0% to 28% | 3 of 10 |
| Hidden shell code noticed | 21 of 21 | 85% to 100% | 15 of 21 |
| Hidden shell code: false alarms | 0 of 12 | 0% to 24% | 2 of 12 |
| Real harmful npm names called almost another name | 12 of 36 | 20% to 50% | |
| Real harmful PyPI names called almost another name | 4 of 11 | 15% to 65% | |
| Good PyPI names (about place 3,000) called almost another name | 3 of 301 | 0% to 3% | |

- The regular expression only says that a word is there. It does not say what happens to which file.
- After this run the misses were corrected (commit b0ce9c1). The same examples then give 47 of 47, 26 of 26 and 16 of 36 (npm). Those are no held-out numbers any more.
- **A misspelled package is noticed in about one case out of three.** Most of the others imitate a name that is not in our list. All of them still get "A package that Pharos does not know", which is a low finding, but so does every good package outside of the list.
- The harmful names come from two public reports, see `server/tests/detect_sets.py`.

**A second attack on the finished Python reader**, by the same builder: 76 more tricks. 14 of them showed nothing risky. After corrections: 0 of 76. 29 of them are now tests. 38 SQL statements the same way: one made the reader fail (`complete` is then false), one `DELETE` inside of `query_to_xml('...')` and `SET ROLE` and `setval` were missed. Corrected.

**Real code:** 355 files of Python's own library (tests included): 296 read completely (83%, interval 79% to 87%), none crashed the reader, half in 3 ms, 95% in 144 ms. A file is not read completely when it is too much work or uses tricks such as `__globals__`, or a name that is only known when it runs. Command: `py -3.11 server/tests/detect_measure.py tune`.

**Speed of the service:** 100 questions for each kind, one after the other, without the web part: half in 0.7 to 1.6 ms, 95% in 0.9 to 2.7 ms. The processes were ready after 0.6 s. Measured without the detectors of M14, which will change both.
