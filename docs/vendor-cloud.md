# Connect the cloud of a vendor

Two vendors can ask Pharos before their agents do something. This page is for the person who runs the Pharos server.

- [Claude apps for Enterprise](#claude-apps-for-enterprise)
- [Microsoft Copilot Studio](#microsoft-copilot-studio)

**No real account was used for either.** Both were built from the documents of the vendors and tested with pretend clouds.

# Claude apps for Enterprise

With this, the vendor asks Pharos before each message, each tool call and each upload in claude.ai, Cowork, Claude Code and the other apps of a Claude Enterprise company. The facts about the vendor are in [connectors.md](connectors.md#7-claude-apps-for-enterprise), the rules of Pharos in [contracts.md](contracts.md#claude-apps-for-enterprise).

Start in shadow mode, and compare what Pharos shows with what you did.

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
2. Copy `deploy/history.example.json` to a place outside of the repository, take out `chatgpt_logs` when you do not use it, fill in the rest, and name it in `PHAROS_HISTORY_FILE`. `days` says how far back the first run goes.
3. Start the worker: `py -3.11 -m pharos_server.workers.vendor_records`. With Compose it is the profile `history`.

**This key can read every conversation of the company.** Give it only to this worker, and never to the program on the internet. Talk to the people who look after privacy first: the history shows what was written before anybody knew about Pharos. Steps that were read afterwards are marked in the dashboard, because nobody could have stopped them.

## Who somebody is

The vendor names an account and an email address. When exactly one person of your company's login has this address, it is this person. **So the login service has to check addresses, or forbid that people change them.** Until somebody has signed in to Pharos once, the account is a person of its own, and what came before stays there. An export or a deletion for the person does not include it then.

Who was deleted in Pharos and still uses the vendor is somebody new. Nothing from before comes back.

# ChatGPT Enterprise

With this, what people do in ChatGPT Enterprise is in the history of Pharos. **Pharos can only watch it. It cannot stop anything there.** The facts are in [connectors.md](connectors.md#10-chatgpt-enterprise). Nobody has tried this with a real workspace yet.

1. Talk to the people who look after privacy first. The records hold what everybody in the workspace writes, also in chats that a person has locked.
2. In the OpenAI Admin Console, a workspace owner makes an Admin key for this workspace with **Custom** permissions. It needs to read conversation messages and app logs, and Codex logs when you want them. Nothing else.
3. Copy `deploy/history.example.json` to a place outside of the repository. Take out `claude_enterprise` when you do not use it. Fill in the key and the ID of the workspace, and name the file in `PHAROS_HISTORY_FILE`. Leave `codex` off when your people use Codex with Pharos, because then it would be there twice.
4. Start the worker: `py -3.11 -m pharos_server.workers.vendor_records`. With Compose it is the profile `history`. It also needs `pharos-decision` with the settings for vendors, and the detectors.
5. Look at "Agents" in the dashboard. It says when the records were read last, and what is missing.

**Do not leave it off for more than 30 days.** OpenAI deletes its files after that. A shorter stop loses nothing.

# Microsoft Copilot Studio

With this, an agent of Copilot Studio asks Pharos each time before it runs a tool. The facts are in [connectors.md](connectors.md#8-microsoft-copilot-studio), the rules in [contracts.md](contracts.md#copilot-studio). Microsoft calls this feature a preview, so it can change.

## What it cannot do

- **Microsoft waits less than one second.** After that, or after an error, the choice of your admin counts, and the first choice is "allow".
- It can only block. Then the agent stops, and the person has to begin again.
- Classic agents never ask. Neither does an environment that nobody has set up. There is no setting for the whole company, so **each new environment has to be set up by hand**.
- The messages have reached the model before Pharos sees them.

## 1. The address

The reverse proxy from above also passes on `POST /copilot-studio/...` to port 47607. `pharos-decision` has to reach `https://login.microsoftonline.com`, because the keys that sign the tokens are there. Put Pharos near the region of your environment: the network counts in the one second.

## 2. The app in Microsoft Entra

Follow [the page of Microsoft](https://learn.microsoft.com/en-us/microsoft-copilot-studio/external-security-provider). You need two registrations:

1. One for Pharos, which exposes a scope. The page asks for the base of the address, such as `https://pharos.example.com`.
2. One for the agents that ask. It has no secret. Its federated credential names the full address, `https://<your server>/copilot-studio/<company ID>`.

## 3. The vendor file

Add this next to `claude_enterprise`, or alone:

```json
{
  "ten_01MAH2YAY8G7WRS80YJJNESXWN": {
    "copilot_studio": {
      "tenant": "11111111-1111-1111-1111-111111111111",
      "audiences": ["https://pharos.example.com"],
      "apps": ["22222222-2222-2222-2222-222222222222"]
    }
  }
}
```

| Field | Meaning |
|---|---|
| `tenant` | The ID of your directory, in small letters |
| `audiences` | For whom the token is: the base of the address, or the client ID of the first registration. Add both when you do not know which one comes |
| `apps` | The client ID of the second registration. Nobody else may ask |

## 4. Describe the tools

Each tool has an unknown effect until somebody describes it, and then Pharos asks for approval. The page "Agents" lists the tools with a line for `mcp_tools`. A line counts for one tool of one agent in one environment.

## 5. Switch it on

In the Power Platform admin center, under "Security" and "Threat detection", enter the address and the client ID of the second registration. **Under "Set error behavior", choose "Block the query"**, unless your company decides that work matters more. Saving asks Pharos once. When it fails, the log of `pharos-decision` says what was wrong with the token.

Begin with an environment for tests.

## When answers are too late

Pharos counts them and opens the incident "Pharos answered a vendor too late". Then the server, the database or the detectors are too slow. Detectors get less than half a second here, whatever `detector_timeout_ms` says.

## Who somebody is

Microsoft names people only by an ID. When the tokens of your own login have `oid` and `tid`, Pharos joins the two. Microsoft lists both among the claims of its tokens. With another login service, pass them on, and do not let people change them. Without them, the person is shown by the ID.
