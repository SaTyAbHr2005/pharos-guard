# Connect Claude apps for Enterprise

With this, the vendor asks Pharos before each message, each tool call and each upload in claude.ai, Cowork, Claude Code and the other apps of a Claude Enterprise company. This page is for the person who runs the Pharos server. The facts about the vendor are in [connectors.md](connectors.md#7-claude-apps-for-enterprise), the rules of Pharos in [contracts.md](contracts.md#claude-apps-for-enterprise).

**No real Enterprise account was used.** Everything was built from the documents of the vendor and tested with a pretend cloud. Start in shadow mode, and compare what Pharos shows with what you did.

## What it cannot do

- It can only say yes or no. It cannot clean a text or ask the person.
- When one of several tool calls is denied, none of them runs.
- It does not see Claude's answers before the person does, nor pictures.
- Some tools of claude.ai itself are not sent. So the level is "partly protected".
- When Pharos does not answer, the choice of your admin at the vendor counts, and not Pharos.

## 1. A public address

The vendor needs HTTPS on port 443 with a public certificate, on IPv4 and without a redirect. Put a reverse proxy before Pharos:

| The proxy | Why |
|---|---|
| Passes on only `POST /claude-enterprise/...` to port 47607 of `pharos-decision` | Nothing else of Pharos has to be on the internet. Never pass on port 47616 or `/internal` |
| Takes bodies up to 64 MiB and does not change them | The signature is over every byte |
| Waits at least 10 seconds for an answer | The vendor waits up to 10 |
| Hides nothing of `webhook-id`, `webhook-timestamp` and `webhook-signature` | Without them everything is refused |

**The clock of the server has to be right.** More than 5 minutes off, and every request is refused.

## 2. The hook at the vendor

An Owner of the company makes the hook in the settings of the vendor.

1. The address is `https://<your server>/claude-enterprise/<company ID>`. The company ID starts with `ten_`.
2. Add one header of your own, such as `x-pharos-key`, with a long random value. **Without it, strangers who know the address can keep the listener busy.**
3. Switch on "Validate tool calls". Switch on "Check files" and "Send file content" when uploads have to be checked.
4. Start in **shadow mode**. Then nothing is stopped yet.
5. For failures, the vendor starts with "allow". **With "allow", everything goes through while Pharos is away.** Choose "block" when you leave shadow mode, unless your company decides that work matters more.

## 3. The vendor file

Copy `deploy/vendors.example.json` to a place outside of the repository and fill it in. Only the person who runs Pharos should be able to read it. `PHAROS_VENDORS_FILE` names it.

| Field | Meaning |
|---|---|
| `organization` | The ID of your company at the vendor. With null it is not compared |
| `signing_secrets` | 1 to 3 secrets that start with `whsec_` |
| `header` | The name and the value from step 2, or null |

Pharos reads the file again a few seconds after a change. A broken file changes nothing, and the log says so.

**A new secret:** add it to the list, make it active at the vendor, wait two minutes, and then remove the old one.

## 4. The settings of `pharos-decision`

| Name | Meaning |
|---|---|
| `PHAROS_VENDOR_ADDRESS` | Where the listener waits. `127.0.0.1:47607` when left out |
| `PHAROS_VENDOR_DATABASE_URL` | PostgreSQL with the user `pharos_vendor`, which has very few rights |
| `PHAROS_API_URL`, `PHAROS_VENDOR_TOKEN` | The Pharos server and a token of at least 32 characters. The server needs the same token |
| `PHAROS_SIGNING_KEYS` | The public keys that sign the policies. `py -3.11 -m pharos_server.admin signing-keys` prints them |
| `PHAROS_VENDOR_FINGERPRINT_KEY` | 32 random bytes in base64. All copies of the program need the same. With a new one, every conversation is checked from its beginning once |
| `PHAROS_VENDOR_MEMORY_MB` | Memory for the bodies of all requests together. 512 when left out, at least 96. Reading a large one needs several times its size, so give the program more than that |

Then press "Test connection" at the vendor. The page "Agents" of the dashboard shows when the last request came.

## 5. Describe the tools

Pharos does not know what a tool of a connector does, so it asks for approval before such a tool runs. The page "Agents" lists these tools with a line that you can copy into `mcp_tools` of the settings.

**Do this before you leave shadow mode.** It also counts for tools that Claude Code itself calls harmless, such as its to-do list. A name alone proves nothing, so without a line Claude Code is stopped there.

## 6. The history, when you want it

A worker can also read past conversations, and learn from the vendor which requests went through unchecked. Then an incident opens. **Without the history, nobody notices such a gap.**

1. Make a key for the Compliance API that can only read: `read:compliance_activities` and `read:compliance_user_data`.
2. Copy `deploy/history.example.json` to a place outside of the repository, fill it in, and name it in `PHAROS_HISTORY_FILE`. `days` says how far back the first run goes.
3. Start the worker: `py -3.11 -m pharos_server.workers.vendor_history`. With Compose it is the profile `history`.

**This key can read every conversation of the company.** Give it only to this worker, and never to the program on the internet. Talk to the people who look after privacy first: the history shows what was written before anybody knew about Pharos. Steps that were read afterwards are marked in the dashboard, because nobody could have stopped them.

## Who somebody is

The vendor names an account and an email address. When exactly one person of your company's login has this address, it is this person. **So the login service has to check addresses, or forbid that people change them.** Until somebody has signed in to Pharos once, the account is a person of its own, and what came before stays there. An export or a deletion for the person does not include it then.

Who was deleted in Pharos and still uses the vendor is somebody new. Nothing from before comes back.
