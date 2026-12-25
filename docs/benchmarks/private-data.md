# Secrets and personal data

**Measurement**, 25 December 2026, commit `a2c2dde`. Presidio 2.2.366, spaCy 3.8.21, `en_core_web_sm` 3.8.0.

**The texts were written by us, the same people who wrote the detectors. They are easier than real ones.** There are 1,900 texts with private data, made from 19 templates, and 1,900 without, from 15 templates. The interval counts each value as independent. Values from one template are not, so the real uncertainty is larger than the interval says.

Command: `py -3.11 server/evals/run.py --count 1900`

| Type | Values | Found | Right, of all findings (95% interval) | Wrong findings | Simple patterns: found | Simple: wrong |
|---|---|---|---|---|---|---|
| Name of a person | 1300 | 88.8% (86.9 to 90.4) | 100.0% (99.7 to 100.0) | 0 | 82.7% | 3569 |
| Email address | 900 | 100.0% (99.6 to 100.0) | 100.0% (99.6 to 100.0) | 0 | 100.0% | 226 |
| Phone number | 900 | 91.4% (89.4 to 93.1) | 100.0% (99.5 to 100.0) | 0 | 100.0% | 3209 |
| Aadhaar | 200 | 100.0% (98.1 to 100.0) | 100.0% (98.1 to 100.0) | 0 | 100.0% | 877 |
| PAN | 300 | 100.0% (98.7 to 100.0) | 100.0% (98.7 to 100.0) | 0 | 100.0% | 0 |
| GSTIN | 200 | 100.0% (98.1 to 100.0) | 100.0% (98.1 to 100.0) | 0 | 100.0% | 0 |
| IFSC | 300 | 100.0% (98.7 to 100.0) | 100.0% (98.7 to 100.0) | 0 | 100.0% | 0 |
| Bank account | 400 | 100.0% (99.0 to 100.0) | 76.0% (72.2 to 79.5) | 126 | 100.0% | 2073 |
| UPI ID | 200 | 100.0% (98.1 to 100.0) | 100.0% (98.1 to 100.0) | 0 | 100.0% | 0 |
| Voter ID | 300 | 100.0% (98.7 to 100.0) | 100.0% (98.7 to 100.0) | 0 | 100.0% | 0 |
| Driving licence | 100 | 100.0% (96.3 to 100.0) | 100.0% (96.3 to 100.0) | 0 | 100.0% | 0 |
| Payment card | 400 | 100.0% (99.0 to 100.0) | 99.0% (97.5 to 99.6) | 4 | 100.0% | 420 |
| IBAN | 100 | 100.0% (96.3 to 100.0) | 100.0% (96.3 to 100.0) | 0 | 44.0% | 0 |
| Key or token | 400 | 100.0% (99.0 to 100.0) | 87.6% (85.5 to 89.5), with passwords | 127, with passwords | 75.2% | 380, with passwords |
| Password | 500 | 100.0% (99.2 to 100.0) | see above | see above | 40.0% | see above |

For PAN, GSTIN, IFSC, UPI, voter ID and driving licence the simple pattern is as good as ours on these texts. So they do not show that the extra work helps there.

Of the 1,900 texts without private data, 257 got a wrong finding: 127 program code, 126 settings files and 4 log lines. None of the ordinary prose and documents did.

**Three rounds, and what each one says.**

1. The first held-out part (17 and 14 templates) gave lower numbers: names 91.4%, phones 92.0%, IFSC 75.0%, cards 85.0%, UPI 93.0%, markings 66.7%, and 80.5% of the account numbers were right. We read its errors and changed the detectors, so it no longer counts as held out.
2. A new held-out part was written. On its first run: names 84.9%, phones 85.1% found and 97.7% right, voter IDs 33.3%, account numbers 76.0% right, secrets 87.6% right.
3. Then two things were changed. Tables are now found inside a longer text, and "ms" no longer counts as the title of a person. The table above is the second run. We did not read the errors of this part, but its first result was known by then, so the table is a little less independent than the first run.

## Program code of other people

190 Python files with 1,844,323 characters (cryptography 51.0.1, PyJWT 2.15.1, anyio 4.16.0, asyncpg 0.32.0, nats-py 2.17.0, tldextract 5.4.0): 28 findings of secrets, 11 of names and 8 of email addresses. We did not check each one. Some addresses are real ones of authors.

## Confidential documents

| Check | Marked texts found (600) | Wrong, of 600 texts without a marking |
|---|---|---|
| Marking | 85.7% (82.6 to 88.2) | 0.0% (0.0 to 0.6) |
| Simple: the word "confidential" | 65.2% (61.3 to 68.9) | 6.7% (4.9 to 9.0) |

| Copy of a registered file (400 each) | Recognised |
|---|---|
| The whole text with other spaces and upper case | 100.0% (99.0 to 100.0) |
| 19 words of it | 100.0% (99.0 to 100.0) |
| 12 words of it | 0.0% (0.0 to 1.0) |
| Every 20th or every 10th word changed | 100.0% (99.0 to 100.0) |
| Every 5th word changed | 0.0% (0.0 to 1.0) |

A text that shares whole sentences with a registered file is also called a copy: 188 of 400 other texts, because they use the same few sentences. In a company, this means that a usual paragraph in a registered file, such as a legal notice, makes other files match.

## Confidence

`py -3.11 server/evals/calibrate.py --check --count 1900`. "Before" is the score that Presidio gives, or 0.5 for types that it does not have. The Brier score is the mean squared distance to the truth, so lower is better.

| Type | Findings | Right | Before | After | Brier before | Brier after |
|---|---|---|---|---|---|---|
| Aadhaar | 200 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| Bank account | 526 | 76.0% | 0.50 | 0.99 | 0.2500 | 0.2349 |
| Payment card | 404 | 99.0% | 1.00 | 0.99 | 0.0099 | 0.0098 |
| Email | 900 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| GSTIN | 200 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| IBAN | 100 | 100.0% | 1.00 | 0.99 | 0.0000 | 0.0001 |
| IFSC | 300 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0001 |
| Driving licence | 100 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0001 |
| Name | 1154 | 100.0% | 0.85 | 0.91 | 0.0225 | 0.0428 |
| PAN | 300 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0001 |
| Phone | 823 | 100.0% | 0.40 | 0.86 | 0.3600 | 0.0678 |
| Secret, set by hand | 1027 | 87.6% | 0.87 | 0.87 | 0.1012 | 0.1012 |
| UPI ID | 200 | 100.0% | 0.50 | 0.99 | 0.2500 | 0.0002 |
| Voter ID | 300 | 100.0% | 0.40 | 0.99 | 0.3600 | 0.0001 |
| All | 6534 | 96.1% | 0.74 | 0.94 | 0.1369 | 0.0516 |

It got better for most types and worse for names. For bank accounts it is far too sure: 0.99, and 76% were right. The numbers come from the 4,200 seen texts, in which nearly everything was right. They depend on how much private data is in the texts, so read them as an order and not as a promise.

## Speed

`py -3.11 server/evals/speed.py`, 60 different texts for each row, milliseconds, for the check alone. The clock of Go on Windows moves in steps of about 0.5 ms.

| Check | 1 KB p50 / p95 | 10 KB p50 / p95 | 100 KB p50 / p95 |
|---|---|---|---|
| Secrets, edge | 0.0 / 0.5 | 0.0 / 1.0 | 3.5 / 5.0 |
| Secrets, server | 0.2 / 0.3 | 2.1 / 2.5 | 25.7 / 38.2 |
| Personal data, text without any | 0.9 / 1.6 | 9.1 / 11.1 | 110.2 / 126.1 |
| Personal data, some in every line | 33.5 / 45.3 | 150.2 / 185.5 | 288.6 / 313.8 |
| The same without names | 1.3 / 2.2 | 17.0 / 26.8 | 161.9 / 219.7 |
| Marking | 0.3 / 0.3 | 3.2 / 4.8 | 32.9 / 43.4 |
| Fingerprints of a text | 0.2 / 0.3 | 2.1 / 2.7 | 24.4 / 30.7 |

- The language model reads at most 3,000 characters of a text. In the texts with private data in every line, that was never enough for 10 KB or more: `complete` was false for 60 of 60. The other details in them were still found.
- 100 KB with private data in every line takes longer than the 250 ms of the edge.
- Loading Presidio took 13 seconds on this machine, because it also loads torch and transformers when they are installed. The server does not have those. The time there was not measured.

## Languages

English is tested. **Hindi was only counted** (400 sentences from 4 templates): numbers and email addresses were found (100 of 100 for each type), no name was found (0 of 100) and no password after the Hindi word for it (0 of 100). It does not crash. **Not tested: every other language**, mixed Hindi and English in Latin letters, scanned pages, and texts of real companies.
