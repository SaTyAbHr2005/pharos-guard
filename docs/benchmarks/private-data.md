# Secrets and personal data

**Measurement**, 25 December 2026, commit `5bcf7da`. Presidio 2.2.366, spaCy 3.8.21, `en_core_web_sm` 3.8.0.

**This is the first and only run on a new held-out part.** The detectors were committed before its texts were written (`c969d17`), and nothing was changed after the result. We have not read its errors.

**The texts were written by us, the same people who wrote the detectors. They are easier than real ones.** There are 1,800 texts with private data, made from 25 templates, and 1,800 without, from 18 templates. The interval counts each value as independent. Values from one template are not, so the real uncertainty is larger than the interval says. The numbers and passwords are made in the same way as in the older parts.

Command: `py -3.11 server/evals/run.py --count 1800`

| Type | Values | Found (95% interval) | Right, of all findings (95% interval) | Wrong findings | Simple patterns: found | Simple: wrong |
|---|---|---|---|---|---|---|
| Name of a person | 1368 | **49.0%** (46.3 to 51.6) | 87.3% (84.7 to 89.4) | 98 | 83.8% | 2834 |
| Email address | 648 | 100.0% (99.4 to 100.0) | 100.0% (99.4 to 100.0) | 0 | 100.0% | 100 |
| Phone number | 720 | 81.7% (78.7 to 84.3) | 100.0% (99.4 to 100.0) | 0 | 100.0% | 3328 |
| Aadhaar | 288 | 91.7% (87.9 to 94.3) | 100.0% (98.6 to 100.0) | 0 | 100.0% | 666 |
| PAN | 216 | 100.0% (98.3 to 100.0) | 100.0% (98.3 to 100.0) | 0 | 100.0% | 0 |
| GSTIN | 144 | 100.0% (97.4 to 100.0) | 100.0% (97.4 to 100.0) | 0 | 100.0% | 0 |
| IFSC | 144 | 100.0% (97.4 to 100.0) | 100.0% (97.4 to 100.0) | 0 | 100.0% | 0 |
| Bank account | 144 | 100.0% (97.4 to 100.0) | 100.0% (97.4 to 100.0) | 0 | 100.0% | 2195 |
| UPI ID | 216 | 93.1% (88.9 to 95.7) | 100.0% (98.1 to 100.0) | 0 | 100.0% | 0 |
| Voter ID | 144 | 100.0% (97.4 to 100.0) | 100.0% (97.4 to 100.0) | 0 | 100.0% | 0 |
| Driving licence | 288 | 100.0% (98.7 to 100.0) | 100.0% (98.7 to 100.0) | 0 | 100.0% | 0 |
| Payment card | 288 | 100.0% (98.7 to 100.0) | 100.0% (98.7 to 100.0) | 0 | 100.0% | 298 |
| IBAN | 72 | 100.0% (94.9 to 100.0) | 100.0% (94.9 to 100.0) | 0 | 34.7% | 1 |
| Key or token | 360 | 100.0% (98.9 to 100.0) | 100.0% (99.4 to 100.0), with passwords | 0, with passwords | 83.9% | 300, with passwords |
| Password | 432 | **66.7%** (62.1 to 70.9) | see above | see above | 33.3% | see above |

**What this says:**

- **About half of the names are missed**, and one of eight names that were reported is wrong. A name that stands alone is left out on purpose (D-051). We did not check how many of the missed ones are of that kind.
- **One of three passwords is missed.** All keys with a known form were found.
- The simple patterns find more names, phone numbers, Aadhaar numbers and UPI IDs than we do. For names, phone numbers and Aadhaar numbers they pay for it with thousands of wrong findings. For UPI IDs they do not: there the simple pattern was better.
- For PAN, GSTIN, IFSC, voter ID and driving licence the simple pattern is as good as ours on these texts. So they do not show that the extra work helps there.
- None of the 1,800 texts without private data got a wrong finding. In the older part below it was 257 of 1,900, so this depends much on the texts.

### Earlier numbers

Every new part gave a lower number for names on its first run than the one before. So a result on one part says little about other texts, and 88.8% was not a number to rely on.

| Found | First part, first run | Second part, first run | Second part, second run | **New part, only run** |
|---|---|---|---|---|
| Names | 91.4% | 84.9% | 88.8% | **49.0%** |
| Phone numbers | 92.0% | 85.1% | 91.4% | **81.7%** |
| Voter IDs | 100.0% | 33.3% | 100.0% | **100.0%** |
| UPI IDs | 93.0% | 100.0% | 100.0% | **93.1%** |
| Aadhaar | 100.0% | 100.0% | 100.0% | **91.7%** |
| IFSC | 75.0% | 100.0% | 100.0% | **100.0%** |
| Payment cards | 85.0% | 100.0% | 100.0% | **100.0%** |
| Passwords | 99.6% | 100.0% | 100.0% | **66.7%** |
| Markings | 66.7% | 85.7% | 85.7% | **66.5%** |
| Right, of the names reported | 85.3% | 100.0% | 100.0% | **87.3%** |
| Right, of the account numbers reported | 80.5% | 76.0% | 76.0% | **100.0%** |
| Right, of the secrets reported | 100.0% | 87.6% | 87.6% | **100.0%** |

- After the first part we read its errors and changed the detectors.
- After the first run on the second part we changed two things without reading its errors. The table on this page showed the second run until now.
- The detectors of today were also run on the second part (`--part second --count 1900`). Its table of values, its markings and its copies are the same as before. So the lower numbers come from the new texts, and not from the last changes.

## Program code of other people

156 Python files with 2,151,161 characters (click 8.3.1, PyYAML 6.0.3, Jinja2 3.1.6, requests 2.32.5, websockets 16.0, httpcore 1.0.9): 43 findings of secrets and 4 of email addresses. We did not check each one. Some addresses are real ones of authors.

## Confidential documents

| Check | Marked texts found (600) | Wrong, of 600 texts without a marking |
|---|---|---|
| Marking | 66.5% (62.6 to 70.2) | 0.0% (0.0 to 0.6) |
| Simple: the word "confidential" | 66.7% (62.8 to 70.3) | 0.0% (0.0 to 0.6) |

On these texts our check is no better than a search for the word "confidential". On the part before it was: 85.7% against 65.2%, with 0.0% wrong against 6.7%.

| Copy of a registered file (400 each) | Recognised |
|---|---|
| The whole text with other spaces and upper case | 100.0% (99.0 to 100.0) |
| 19 words of it | 100.0% (99.0 to 100.0) |
| 12 words of it | 2.0% (1.0 to 3.9) |
| Every 20th or every 10th word changed | 100.0% (99.0 to 100.0) |
| Every 5th word changed | 0.0% (0.0 to 1.0) |

A text that shares whole sentences with a registered file is also called a copy: 169 of 400 other texts, because they use the same few sentences. In a company, this means that a usual paragraph in a registered file, such as a legal notice, makes other files match.

## Confidence

`py -3.11 server/evals/calibrate.py --check --count 1800`. "Before" is the score that Presidio gives, or 0.5 for types that it does not have. The Brier score is the mean squared distance to the truth, so lower is better.

| Type | Findings | Right | Before | After | Brier before | Brier after |
|---|---|---|---|---|---|---|
| Aadhaar | 264 | 100.0% | 1.00 | 0.90 | 0.0000 | 0.0455 |
| Bank account | 144 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0001 |
| Payment card | 288 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| Email | 648 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| GSTIN | 144 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| IBAN | 72 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| IFSC | 144 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0001 |
| Driving licence | 288 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0001 |
| Name | 770 | 87.3% | 0.85 | 0.65 | 0.1116 | 0.1782 |
| PAN | 216 | 100.0% | 0.50 | 0.83 | 0.2500 | 0.0834 |
| Phone | 588 | 100.0% | 0.40 | 0.74 | 0.3600 | 0.1276 |
| Secret, set by hand | 648 | 100.0% | 0.90 | 0.90 | 0.0186 | 0.0186 |
| UPI ID | 201 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0002 |
| Voter ID | 144 | 100.0% | 0.40 | 0.99 | 0.3600 | 0.0001 |
| All | 4559 | 97.9% | 0.76 | 0.87 | 0.1337 | 0.0558 |

It got better for most types that Presidio does not have, and worse for names and Aadhaar. For names it is too low here: 0.65, and 87.3% were right. For bank accounts it was far too high on the part before: 0.99, and 76% were right. The numbers come from the seen texts. They depend on how much private data is in the texts, so read them as an order and not as a promise.

## Speed

`py -3.11 server/evals/speed.py`, 60 different texts for each row, milliseconds, for the check alone, on a machine with other work. For secrets, markings and fingerprints the slower of the two kinds of text is shown. The clock of Go on Windows moves in steps of about 0.5 ms.

| Check | 1 KB p50 / p95 | 10 KB p50 / p95 | 100 KB p50 / p95 |
|---|---|---|---|
| Secrets, edge | 0.0 / 0.5 | 0.0 / 0.5 | 2.0 / 10.4 |
| Secrets, server | 0.3 / 0.5 | 2.1 / 2.2 | 21.4 / 24.4 |
| Personal data, text without any | 0.9 / 1.0 | 8.2 / 9.3 | 83.3 / 96.9 |
| Personal data, some in every line | 32.4 / 45.8 | 135.6 / 157.3 | 150.0 / 161.2 |
| The same without names | 1.2 / 2.1 | 14.6 / 20.0 | 131.6 / 137.7 |
| Marking | 0.3 / 0.4 | 3.1 / 3.3 | 30.2 / 31.3 |
| Fingerprints of a text | 0.2 / 0.2 | 2.0 / 2.2 | 21.5 / 32.9 |

- The language model reads at most 3,000 characters of a text. In the texts with private data in every line, that was never enough for 10 KB or more: `complete` was false for 60 of 60. The other details in them were still found, up to 1,000 for each text.
- **The time grows with the length, and not with its square.** `server/tests/test_detect_growth.py` and `TestTimeGrowsWithTheLength` in `guard/internal/leaks` repeat every known prefix, name, separator and label in two lengths. Before 25 December 2026, `a://a://a://` and so on took 2.85 s for 80,000 characters. Now it takes 0.09 s, and 1.2 s for 1 MiB.
- Loading Presidio took 13 seconds on this machine, because it also loads torch and transformers when they are installed. The server does not have those. The time there was not measured.

## Languages

English is tested. **Hindi was only counted** (400 sentences from 4 templates): numbers and email addresses were found (100 of 100 for each type), no name was found (0 of 100) and no password after the Hindi word for it (0 of 100). It does not crash. **Not tested: every other language**, mixed Hindi and English in Latin letters, scanned pages, and texts of real companies.
