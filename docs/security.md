# Pharos Security

Pharos sees prompts, commands and private data, so attackers will want it. This page says what can go wrong, what stops it, and which rules all code must follow.

> **Status: design.** A protection exists only when its module is marked Done in [plan.md](plan.md).

## 1. What we protect

| Asset | Why it matters |
|---|---|
| Verdicts | If they can be changed or skipped, Pharos protects nobody |
| Policies | An "allow everything" policy switches Pharos off quietly |
| Prompts and results | They hold private and company data |
| Events | They are the evidence after an incident |
| Keys and tokens | They let someone pretend to be a device, a person or the server |
| Employee trust | People will go around a tool that spies on them |

## 2. Who might attack

- An attacker who hides instructions in a file, web page, email or tool.
- An agent that has been tricked by such instructions. **It runs with the same rights as the person.**
- An employee who wants fewer limits.
- An employee or admin who wants to read colleagues' prompts.
- Another program on the same machine.
- Someone who can reach the server over the network.
- The maker of a harmful package or MCP server.

## 3. Threats and protections

| ID | Threat | Protection | Module |
|---|---|---|---|
| T-1 | The hook is removed | Admin install, missing heartbeat raises an alert, self-protection | M4, M5, M9 |
| T-2 | An agent changes Pharos's settings or policies | Self-protection that no policy can switch off, signed bundles | M4, M9 |
| T-3 | An agent approves its own action | No approve command and no approve endpoint on the machine (D-020) | M4, M19 |
| T-4 | Another hook rewrites a command after Pharos checked it | With an admin install only its hooks may run. Otherwise Pharos sees afterwards that something else ran, and tells the person | M5 |
| T-5 | A command is written to confuse the analyser | Unreadable commands need approval. Tricks are part of the test set | M4, M13 |
| T-6 | A path is disguised | Compare fully resolved paths (section 4) | M4 |
| T-7 | A script is changed between approval and run | The approval covers the hash of every file involved | M2, M19 |
| T-8 | Hidden instructions make an agent leak data | Labels and sequence rules, which do not depend on spotting the attack | M4, M15 |
| T-9 | Huge or strange input slows or crashes Pharos | Limits on size, depth and time | All |
| T-10 | A web page or another program calls the local API | Local address only, token, `Origin` and `Host` checks | M4 |
| T-11 | Fake or changed events | A key for each device, signed batches, sequence numbers | M9 |
| T-12 | A forged or old policy bundle | Signatures, version numbers that only go up, two people to publish | M9, M22 |
| T-13 | One company sees another's data | Company ID on every record, enforced by the database, tested on every endpoint | M9 |
| T-14 | An insider reads colleagues' prompts | Redacted by default, reason required, every view logged. The dashboard loads nothing of the text before the reason is given | M10, M21 |
| T-15 | Harmful text in an event attacks the dashboard | Shown as plain text only, strict content security policy with a new nonce for each page. The browser never gets a token (D-037). Letters that hide or turn text around are shown as a code | M10 |
| T-16 | Harmful text in an event attacks a model | The model has no tools and cannot change a verdict | M16, M31 |
| T-17 | An MCP server changes a tool after it was trusted | The tool's hash changes, and it is hidden | M7 |
| T-18 | A token is passed on to the wrong server | Each server has its own token. The agent's token is never forwarded | M7 |
| T-19 | A vendor request is forged or repeated | Signature or token check, 5 minute limit, used IDs remembered | M23, M24 |
| T-20 | A harmful or hacked package | Few packages, pinned versions, automatic checks | M1 |
| T-21 | A broken or misspelled policy quietly stops nothing | One bad policy refuses the whole set. Every policy needs a test in which it matches. A policy that fails while running leads to a deny | M3 |
| T-22 | A policy looks different from what it does | Characters that change the reading direction are refused. A second person checks a policy before it is published | M3, M22 |
| T-23 | A secret ends up in the records of Pharos | Secrets are removed before a preview is cut and stored. Without that step there is no preview. Events are encrypted | M4, M14 |
| T-24 | Pharos itself tells an attacker's server something, or waits for it, by looking at a network path | Paths on other machines are never opened | M4 |
| T-25 | A caller claims to be another person or in another group | In standalone mode the edge uses its own user, no groups and its own device | M4, M9 |
| T-26 | Another program takes the port while the edge is stopped, then reads what people write or answers in its place | The edge proves itself with the token before a caller sends anything | M5 |
| T-27 | A downloaded project brings settings that switch the hooks off, or an MCP server with the name of a trusted one | An admin install is meant to resist the first (F-12). A server counts as trusted only when the person or the company set it up | M5 |
| T-28 | An agent starts another agent without the hooks | Commands that do this are stopped. A script can still hide it | M5 |
| T-29 | A copied or continued conversation loses what it had read | IDs that follow from the vendor's, the labels of the original, and the worst case while it is unknown | M5 |
| T-30 | One text means different things in different shells, and the agent chooses the shell | On Windows, every command gets a wrapper that only PowerShell accepts | M6 |
| T-31 | An agent types commands into a program that already runs | A shell or interpreter that waits for input is stopped | M6 |
| T-32 | An agent changes the environment of a hook and leads it to a false edge | The hook asks the system for the home folder, and the file with Codex's environment is protected | M6 |
| T-33 | A server puts a tool into the agent's list that nobody has seen, such as a new one with harmful text | New tools of a known server are hidden like changed ones | M7 |
| T-34 | A server asks the person for a password through the agent | The gateway does not offer servers any way to ask | M7 |
| T-35 | A downloaded project brings its own copy of a local server | Servers start in the home folder, and a command is never searched in the current folder | M7 |
| T-36 | The login server of a web server leads the browser or Pharos to a harmful address | Only `https`, or this machine, and no detour to another server | M7 |
| T-37 | An agent accepts a changed tool by itself | The command needs a terminal, and hooks stop an agent that calls it. A program with a terminal of its own can still do it | M7 |
| T-38 | A server paints over the screen on which a person accepts its tools, or hides text in signs that cannot be seen | Nothing that a server writes reaches the terminal as it is, and such signs are written out | M7 |
| T-39 | An agent writes a line into a PowerShell profile, and PowerShell runs it before every later command | A policy blocks changes to the file and to its folder, also through copies, links, archives, patches and MCP tools. A script or program that writes it by itself is not seen | After M7 |
| T-40 | Another middleware changes a call after Pharos checked it | Pharos stops the run unless it is the last one, and the tool gets the checked arguments | M8 |
| T-41 | A developer states the wrong effects for a function | The policies then decide about something else. Pharos cannot find that out | M8 |
| T-42 | A thread or task loses its session, and with it the labels | It then counts as the copy of an unknown conversation, and what it reads counts for every open session | M8 |
| T-43 | The yes of a person is used for another action: the call changed, its ID was used again, or the answers were mixed up | The yes is a hash of the exact action, and the check runs again | M8 |
| T-44 | An agent makes a message too large or too deep to be checked | The call is stopped, also with the risk rule. An answer like this is held back or counts as the worst | M8 |
| T-45 | Tools that show the inside of a LangChain program, such as `astream_events` and tracing, get the answer of a tool before it is cleaned | Not solved. The model does not read them, but whoever sees them does | M8 |
| T-46 | A device sends events in the name of another person, device or company | Each batch is signed, and every event in it must name the one who enrolled | M9 |
| T-47 | A token of one company is used at another, or a false login service makes one | The issuer decides the company, and keys come only from registered issuers | M9 |
| T-48 | A hacked device changes what it reported before | It can only add. An event that comes again does not replace the first one | M9 |
| T-49 | Somebody with a role reads the prompts of a colleague out of curiosity | One role only, a reason, and a record that is written first. Administrators do not have that role | M9 |
| T-50 | One broken event blocks all later ones on a device | The device finds it by halving the batch, drops only that one and records it | M9 |
| T-51 | A false server gives a device weak policies | HTTPS, and bundles only from the keys that came with the enrolment | M9 |
| T-52 | An agent writes something that makes the server refuse the event about it, so the record is missing | Nothing that an agent writes is a reason to refuse an event. Tests send strange texts, zero characters and very large events | M9 |
| T-53 | An agent makes a session so large that nobody can open it | The story comes in parts, and each one says whether there are more | M9 |
| T-54 | One strange batch stops the worker for every company | The worker sets it aside, tries it again later and goes on | M9 |
| T-55 | Somebody without a sign-in keeps the server busy | It knows who is calling before it reads a large request. Limits per address are missing until M30 | M9, M30 |
| T-56 | A person's groups change, and the device keeps the old ones | Not solved. The server learns new groups only when the person signs in. M29 adds the company's directory | M29 |
| T-57 | An agent stops Pharos from starting again: it runs `pharos-edge autostart off`, or it changes the file or the registry entry itself | The command, `systemctl`, `launchctl`, the files and the registry entry are protected. A script or an import of a registry file that hides the entry is not seen | M11, M15 |
| T-58 | Somebody replaces the program that starts at sign-in | Agents must not change it (self-protection). A program with the rights of the person still can. Only a folder that belongs to administrators prevents that | M11 |
| T-59 | The path of the program adds lines or options of its own to the file that starts it | Such paths are refused, and the rest is escaped for each system. Tested with line breaks, quotes, `%`, `$`, `&` and `<` | M11 |
| T-60 | An edge that the system started does not know `CLAUDE_CONFIG_DIR` or `CODEX_HOME` from the person's terminal, so it does not protect the settings there | `autostart on` says so when one of them is set. Not solved | M11 |
| T-61 | An attack of the pretend company reaches something real: a site, a file, or the real Pharos of the person | Only reserved names, connections only to this machine, tools that cannot leave the folder of the company, links and junctions that are never followed, a reset that never empties a folder that it did not make, and no start with a normal build of the edge or with the real folder `.pharos`. Programs that are not Python are not covered by the guard | M12 |
| T-62 | A measurement looks better than it is: a fake edge, an edge that does not answer, or an attack that does nothing | The report names who decided and says `fake`. Silence of the edge gives no report. Every attack must do harm without Pharos. Two kinds are held out | M12, M17 |
| T-63 | A command hides its target in a variable, a loop, a function or an alias | The readers follow values. What is not known needs approval | M13 |
| T-64 | A command writes a script and runs it, so that only the harmless name of the script is seen | The script is read as well. Unknown text needs approval. A script written in an earlier command is not covered | M13 |
| T-65 | A short text makes the reader work for a long time, with loops in loops or functions that call two others | One limit counts everything that is read, also again. Tests and fuzzing | M13 |
| T-66 | Content makes a parser hang, eat memory or crash, and stops the detectors for everybody | Processes with limits for time and memory that are ended and started again. One device cannot have all of them. An answer that is not complete says so | M13 |
| T-67 | Content that is analysed gets run, or an attacker takes over a parser | The tree is only read, never compiled. The process has no passwords, no network, no files to write and starts no programs. The API reads only JSON from it and checks every value | M13 |
| T-68 | Code hides what it does behind encoded text, names in pieces or tricks of the language | Constants are worked out and decoded texts are read again. What stays hidden is reported as unknown and never left out. A trick that we do not know can still get through, see the measurement | M13 |
| T-69 | A package with almost the name of a well-known one, or from another registry | Names are compared with a list, other registries and addresses are reported. Only about one in three real cases was noticed | M13 |
| T-70 | A private value stays in a cleaned text in another spelling: upper case, Base64, for a web address, or in parts | A value that was found is replaced everywhere, in these spellings too, until the detectors find nothing more. A value that no detector finds stays | M14 |
| T-71 | Somebody who reads the database learns what is in the registered files, or tests guesses against them | Only keyed fingerprints are kept, with another key for each company | M14 |
| T-72 | A detector downloads something, or a library writes private values into its log | The model must be installed, the list of domains is the built-in copy, and a test runs without a network. The log of Presidio is switched off, because it writes values that it cannot read | M14 |
| T-73 | A private file leaves under another name, through a copy, an archive or a second session | Labels stick to files on this computer. A program that writes a file without naming it in the command is not seen | M15 |
| T-74 | One agent reads a secret and another one sends it | A started agent gets the labels of the one that started it. For other sessions and computers, the worker opens an incident afterwards | M15 |
| T-75 | An agent fills the list of marked files, so that the oldest marks are lost | At most 10,000 marks. The log says when marks are lost. A copy of more than 1,000 files marks the whole folder, and an input with more than 500 names counts as reading everything that has a label. Both are logged too. Not solved for a patient attacker | M15 |
| T-76 | What people write leaves their machine for the detectors | Only the parts that need it, without secrets, only to the server of the company, never stored there. A company can switch it off with `ask_detectors` | M15 |
| T-77 | An agent makes so many or such strange events that the sequence checker opens hundreds of incidents or gets slow | One incident for one attack with at most 50 sessions and 200 events. The events of one person are read 5,000 at a time, and each one is compared with at least 5,000 before it. With more than that inside the time of one rule, older steps are not found. 5,000 took less than a second in a test | M15 |
| T-78 | A person of the security team registers usual sentences, so that many texts look confidential | Only this group can register files, and every step is in the access log | M14 |
| T-79 | A model that looks for orders is tricked, is wrong or is slow, and stops normal work or lets an attack pass | It only leads to a question, and policies that would block with it are refused. Nobody waits for it. The labels do not depend on it. It can be tricked, see [the results](benchmarks/orders.md) | M16 |
| T-80 | Somebody swaps the model on the way to the server | Its address holds a fixed version, and its files are refused with another hash | M16 |
| T-81 | A library sends data to its makers. ONNX Runtime does this [by default](https://github.com/microsoft/onnxruntime/blob/v1.32.0/docs/Privacy.md) | `ORT_DISABLE_TELEMETRY=1` in the code, for the process and in the image. In the image, a program with the model then had no connection. Without the switch it had one (25 December 2026) | M16 |
| T-82 | Outside text uses the exception for what the person asked for | Only messages from before the outside text count, only exact names, and only `delete` and `install_package`. Unclear sentences get a question | M17 |
| T-83 | Private data is hidden in a record and then sent to its subject | Records that a session changed are marked on this computer. A change on another computer is not seen | M17 |
| T-84 | The cleaned version of a stopped action misleads the person, for example with a made-up line of Pharos | It never runs by itself, and a question never shows it. Each line of it is marked, and one with hidden signs or big gaps is left out. The Python kit gives it to the developer's program, which has to mark it itself | M18 |
| T-85 | Many reports that a stop was wrong are used to weaken a policy, or to bring a password to the server | A report changes nothing by itself (D-061). At most 50 in 24 hours for each person, only about own stops. Passwords in the note are replaced | M18 |
| T-86 | An agent opens the sign-in of `pharos-edge` in the browser of the person, gets a token without a password, and approves with it | Only a token that was made for the dashboard decides. The dashboard has a secret at the login service, so nobody else can ask for its tokens. Tested with the real login service | M19 |
| T-87 | An agent controls the browser of the person, where the dashboard is open, and presses the button | **Not stopped.** It can confirm what only this person has to confirm, and approve requests of others when this person is an approver. The person who asked can never approve for a group. A second factor for each decision would help and is not built | M19 |
| T-88 | One approval is used twice, by another person or on another computer | One lock for each person and one conditional update on the server. Company, person, device and hash have to match | M19 |
| T-89 | An agent asks so often that the approvers stop reading | The same action is one request. At most 20 open ones and 200 in 24 hours for each person. A rejected action is not asked again within the time of the request | M19 |
| T-90 | A text of an agent misleads the approver, in the dashboard or in a chat | The summary is made from the effects and never holds the input. Hidden signs become visible, and a text cannot make links or mentions. What a program loads by itself is not seen, and the page says so | M19 |
| T-91 | Somebody takes over a Slack account, or connects the one of somebody else | The code comes from the dashboard and is typed in Slack, so both accounts are proven. It works once. **Who takes over a connected account can decide.** Deciding in Slack is off by default | M19 |
| T-92 | An agent starts a program in the place of the server, which says that an action is approved | The answer is signed by the server and names the request, the action and the device. The edge believes nothing else | M19 |
| T-93 | A yes for a harmless action counts for a harmful one, because a file was changed that the hash does not hold | Files are found by the effects and by every word of the command, in each folder where it can run. What nobody can know cannot be approved. **What a program loads by itself stays unseen**, such as the parts of a script or a `Makefile` | M19 |
| T-94 | Somebody of the security team reads the full content of a colleague out of curiosity | Evidence is off until an operator switches it on, and exists only for incidents. Opening it needs the role, the dashboard and a reason. The access log and the history have the line before anything is read | M20 |
| T-95 | Somebody who has the object store or the database reads evidence, or swaps two texts | Each text has its own random key. The key is in the database, encrypted with a key of the company that comes from a secret of the server. Each text is bound to its company, incident and event. **Who has the server itself can read all of it** | M20 |
| T-96 | An agent reads the evidence that waits on its computer | It is encrypted, without passwords, and ends after at most 72 hours. An agent runs as the same person, so it could read the key. It is about what this person and their agents did | M20 |
| T-97 | An agent gets rid of a stop: with an old answer, a deleted file, a new enrolment, a restart or a new parent session | Orders are signed, name the device and have to be newer. When they are lost, only reading is possible until the server answers. The first parent of a session counts. The person can still cut the connection before the stop arrives, and an administrator can remove Pharos | M20 |
| T-98 | Somebody of the security team lifts a stop about themself, or closes the incident about themself | Both are refused, also with an incident of their own computer. Every change has a name and stays in the history | M20 |
| T-99 | Somebody hides an attack in an incident that is full, closed or old | Something new opens a closed incident again, and a new one is made when the closed one is full. Nobody closes what grew after they opened the page. A wrong clock does not make an incident old | M20 |
| T-100 | An alert tells an outside service something private, or somebody sends false alerts | Only the title of a rule, numbers and a link, and names only when the operator wants that. Only TLS, no redirects, and a signature with a time | M20 |
| T-101 | A program in the network changes who may use the object store, through port 18333 of SeaweedFS that cannot be switched off | It is not published, needs a secret of its own, and has a separate network with the worker, the API and what shares its address. What is stored is encrypted before | M20 |
| T-102 | Somebody of the security team looks at colleagues, and nobody notices | Every answer with data of others writes a line in the same step, with everybody in a list. The API cannot change or delete lines. Another role reads them, and each person sees that somebody looked. A new way to read data that nobody decided about fails a test. **Who runs the server is not in the log** | M21 |
| T-103 | My activity warns somebody during an investigation | Looks appear after 7 days, and none since an open incident was opened. The page says so always, for everybody. The person only sees that a request waits. A privacy officer does not see lines about themself | M21 |
| T-104 | Somebody has their data deleted to hide an attack, or an agent asks for it | Only the dashboard, two different people, and not while an incident or a stop is open. The cleaner looks for one again. Closed incidents stay with their events and evidence | M21 |
| T-105 | A fault in the API is used to delete history | The API and the workers have no right to it. Only the cleaner has, and nobody can call it. The database itself sets the time of a decision, and never sets back the times that the cleaner deletes by. **Who controls the whole API can invent a decision of two people** | M21 |
| T-106 | The export is used to copy data or to block the server | Role, reason and a line in the log before the first byte. One at a time and 5 in 24 hours, in all processes together. It is read in parts and ends after 10 minutes, and one company cannot take all places. **A privacy officer can still copy the data of 5 people a day** | M21 |
| T-107 | An export that broke off looks complete | The last line comes only when everything was read, and the dashboard breaks the download without it | M21 |
| T-108 | A password gets into the access log or a request | It is replaced in reasons, notes and answers. The note of a request is never in the log. A password that nobody recognises stays | M21 |
| T-109 | One person switches the protection off | A change needs a second person, also to go back. The one who made it cannot decide, and the database checks it again. Only the dashboard can decide. **An operator with the keys can publish alone, and who controls the whole API can invent a second person** | M22 |
| T-110 | An admin uses tests to find out what somebody did | Only numbers for the company, only totals below 5 people, no policy that names a person, and each test is in the access log. **A group with one member still shows that something happened, and the difference between tests of 7, 14 and 30 days shows roughly when** | M22 |
| T-111 | Text in a form becomes a rule of its own | Every value is written as a Cedar text with all special signs escaped. The engine takes exactly one policy with the expected ID | M22 |
| T-112 | A changed row of the database gets a new signature | The newest bundle is only used when its signature is right | M22 |
| T-113 | Tests keep the server busy | One at a time for a company, two in all, at most 50,000 events and 45 seconds | M22 |
| T-114 | Somebody on the internet sends a forged, old or repeated request | A signature over the raw body, 5 minutes, and each ID only once for all copies of the program. An own header can be checked before the body is read. The answer says only allow or deny | M23 |
| T-115 | Large or many requests from the internet use up the memory | Nothing is read before the company, the headers and the time are right. Then 64 MiB for one body and a limit for all together. **Who knows the address and the company ID can still send bodies up to the limit, when no own header is set** | M23 |
| T-116 | The program on the internet is taken over | Its own database user reads only policies, stops and its own tables, and cannot read events, change policies or approve. It has no signing key and no key for the history. **It can still answer allow, and invent events and requests for approval of accounts at the vendor** | M23 |
| T-117 | A denied message goes through when it is sent again | Only what was let through is left out of the next check | M23 |
| T-118 | An MCP server takes the name of a trusted one | Its name counts only when the vendor has connected to it itself, and then the host is the name | M23 |
| T-119 | Somebody names the session of a colleague to read or change its labels | A session belongs to the account and the name together | M23 |
| T-120 | The vendor's choice is "allow on failure", and Pharos is away | The history shows each request that went through unchecked, and opens an incident. **Without the history nobody notices** | M23 |
| T-121 | The key for the history leaks | It is only in the file of one worker, and never in a log or the database. The guide asks for a key that can only read. **Whoever has it can read every conversation** | M23 |
| T-122 | The records of a vendor bring a deleted person back | A hash of the account says up to when nothing may be read. It goes after 91 days, and the worker never reads further back than 90 | M23 |
| T-123 | Strangers keep the listener busy with requests that they never finish | Memory only for what has arrived, and the few places for large bodies only after the signature. **Who sends a lot of real data can still use up the part for bodies without a signature. The own header stops that, so a company should set one** | M23 |
| T-124 | An agent writes a call that Pharos cannot read, so that the vendor counts a failure | Broken letters and names that are there twice are read. More than 10,000 levels are a deny | M23 |
| T-125 | Somebody changes the address in the own profile, so that the account of a colleague at the vendor belongs to them | An address that the login service calls unverified does not count. The ID in the directory of Microsoft has no such mark. **A login service has to forbid that people change these** | M23, M24 |
| T-126 | A token that was made for another service, another company or another app is used to ask Pharos | Signature, issuer, tenant, audience and app have to be right, and a token of a user is refused. **There is no signature over the body: who has a right token can send any content until it ends** | M24 |
| T-127 | An agent makes Pharos slow, so that the vendor goes on without an answer | 700 ms for everything, then the risk rule, then a block after 800 ms. Late answers open an incident. **When nothing answers at all, only the vendor knows. A company should choose "Block the query" there. What was in a request that nobody could check in time adds no labels, and is only checked again when it comes with the next request** | M24 |
| T-128 | An agent writes something that Pharos cannot read, so that the vendor gets an error | After a right token, everything that cannot be read is a block | M24 |
| T-129 | Somebody who builds an agent gives a dangerous tool the name of a harmless one | A description counts only for one tool ID of one agent in one environment. **Who builds the agent can still change what this tool does** | M24 |
| T-130 | A downloaded repository switches the hooks of GitHub Copilot off with one line in its settings | Copilot asks the person first if they trust the folder. Pharos stops an agent that writes such a file. **When the person trusts the folder, nothing stops it.** Hooks of an administrator are not affected, as GitHub says (F-23) | M25 |
| T-131 | An action runs because the hook of GitHub Copilot needed too long, or its answer was not clean JSON | Pharos answers within 5 seconds, the limit is 60, and it prints one JSON text in one piece. A no also ends with exit code 2, which counts without the text | M25 |
| T-132 | A sub-agent of GitHub Copilot reads private data for the main agent, or goes on after a stop | Every sub-agent counts to the main session, at every depth. Pharos remembers this itself, so a folder that an agent makes changes nothing (D-085) | M25 |
| T-133 | An agent of Grok Build writes `@salaries.csv` into the task of a sub-agent, and the file is read without a tool call | Pharos reads the task and treats it as reading this file. More than 999 files in one task are refused | M25 |
| T-134 | Grok Build cuts a long input, or writes a result as numbers, and hides something from Pharos | A call with a cut input is stopped. Numbers are turned back into text before the search | M25 |
| T-135 | Somebody works with Grok Build in a folder that they do not trust there, and no hook runs | Installing says so. **Nothing stops it**, because Grok Build does not start Pharos | M25 |
| T-136 | Cursor does something else than its page says, and the connector lets an action through | Every hook has `failClosed`, and a call that Pharos cannot read is stopped. Installing says that nobody tried it in the app. **Nothing else before the test in F-25** | M25 |
| T-137 | Somebody believes that Pharos can stop ChatGPT | Its level is "Only watched" on every screen, the server refuses a stop for it, and the policy editor does not offer it (D-088) | M26 |
| T-138 | Records get lost without anybody noticing, for example while the program was off | It goes on where it was, tries a broken file again in each run, and says when it was off for longer than the 30 days that the vendor keeps | M26 |
| T-139 | The key for the log files goes to the host where the files are, or a file comes from inside the company | The key only goes to one fixed address. Another client without a key gets the file, only with https and only from a host with a public name. Size and checksum have to fit | M26 |
| T-140 | The key for the log files leaks | It is only in the file of one worker. The guide asks for a key with the three rights that are needed. **Whoever has it can read every conversation of the last 30 days** | M26 |

When a module adds a new way in, add a row here.

## 4. Rules for code

### Input

1. Everything from an agent, vendor, file, web page or MCP server is untrusted, including names, file names and error messages.
2. Set a limit on size, nesting depth and time before parsing.
3. Turn input into a typed structure first. Refuse what does not fit.
4. **Never run, import or evaluate anything that is being inspected.** Never pass it to a shell.
5. Text patterns must not be able to run for a very long time. Go's standard `regexp` package is safe here. In Python, avoid nested repeats and test with long input.

### Paths

Before comparing a path with a rule, handle all of these: relative parts such as `..`, links, upper and lower case, both kinds of slash, `~`, environment variables, short Windows names such as `SALARI~1.CSV`, network paths, the `\\?\` prefix and Windows alternate streams such as `file.txt::$DATA`. If a path cannot be resolved, treat the action as unreadable.

### Data and web

1. Database queries use parameters. Never build a query from text.
2. Every query filters on `tenant_id`, and the database enforces it as well.
3. The dashboard never shows raw HTML from an event.
4. No secret or personal data in a web address.
5. Sign-in cookies are `HttpOnly`, `Secure` and `SameSite`. Requests that change something are protected against cross-site calls.

### Secrets and cryptography

1. Use standard, well-known libraries. Never write new cryptography.
2. Random values come from the operating system.
3. Compare secrets in constant time.
4. Settings files show example values only. Real values come from the environment or a key store.

### Logs, errors and failure

1. Logs hold IDs, sizes and times. Never prompts, tool input, results or tokens.
2. An error message never repeats the input that caused it. The one exception is a refused policy, because its author has to see what is wrong. That error is shown to the author, at most 300 characters for each policy, and never logged.
3. Never ignore an error silently. When unsure, choose the stricter result.
4. Every failure path has a test.

## 5. Keys

| Key | Made | Kept in | Used for |
|---|---|---|---|
| Local token | First start of the edge | A file that only the current user can read | Calling the local API |
| Buffer key | First start of the edge | A file protected by the operating system, see [D-028](decisions.md#d-028-protect-the-local-keys-with-the-operating-system) | Encrypting events that wait on the machine |
| Device key | Enrolment | The operating system's key store | Signing event batches |
| Bundle signing key | Server setup | Outside the database. In production, a key service | Signing policy bundles |
| Fingerprint key | Company setup. In standalone mode, first start of the edge | The server, and sent to its devices. In standalone mode, next to the buffer key | The keyed hash in events |
| Evidence secret | Server setup | The settings of the API only. In production, a key service | Encrypting the key of each evidence. Old ones stay for reading, for a year |

Each key must be replaceable. While a signing key is being replaced, the edge accepts the old and the new one.

## 6. Data and privacy

| Data | Allowed in | Kept for, by default |
|---|---|---|
| Full prompts, tool input and results | Memory, while the decision is made | Not kept |
| The same, when a company switched evidence on | The computer of the person, encrypted, without passwords | At most 72 hours |
| Redacted preview | ClickHouse | 30 days |
| Events without their texts, and the list of sessions | ClickHouse, PostgreSQL | 400 days |
| Reports that a stop was wrong | PostgreSQL | 180 days |
| Requests for approval, with their decisions | PostgreSQL | 400 days |
| Incidents, with their notes and history | PostgreSQL | 365 days after something was added last |
| Evidence for an incident | Object store, encrypted | As long as its incident |
| Access log | PostgreSQL | 730 days |
| Name, email, groups and login | PostgreSQL | 730 days after the last sign-in or call of a device |
| Events on a computer without a server | `edge.db`, encrypted | 30 days, or less when the buffer is full |

A company can choose fewer days, and for some kinds more ([contracts.md](contracts.md#how-long-data-is-kept)). **Deleting has limits:**

- Only the cleaner can delete events, sessions and lines of the access log. It cannot read names, reasons, texts or what an event says.
- ClickHouse and PostgreSQL free the place on the disk a little later than a row is gone. We did not measure how much later.
- On a computer, the IDs and labels of old sessions stay in `edge.db`, because a session can go on after months. They hold no text and no name.
- Who runs the server can read the databases without a line in the access log.

1. Tell people what is recorded and why, and show each person their own record.
2. Collect the least that does the job.
3. Never score, rank or compare people. This applies to screens, endpoints, reports and models.
4. Looking at someone's session needs a role and a reason. Every answer with data of somebody else is logged, with whose data it was. Another role reads the log (D-068).
5. No event data goes to an outside service unless the company switched that on.
6. Never use real company or personal data in tests, examples or screenshots.

The legal points in [blueprint.md](../blueprint.md) section 14 are general information. A company needs its own legal advice before monitoring employees.

## 7. What Pharos does not stop

See [architecture.md](architecture.md) section 15. The README must repeat those limits, and no text may claim complete protection.

### Packages of the gateway

Checked on 24 December 2026. All versions are pinned in `guard/go.mod`.

| Package | Version | Licence | For |
|---|---|---|---|
| `github.com/modelcontextprotocol/go-sdk` | 1.9.1 | Apache-2.0, older parts MIT | The protocol |
| `github.com/google/jsonschema-go` | 0.4.3 | MIT | Needed by it |
| `github.com/segmentio/encoding`, `github.com/segmentio/asm` | 0.5.4, 1.1.3 | MIT | Needed by it |
| `github.com/yosida95/uritemplate/v3` | 3.0.2 | BSD | Needed by it |
| `golang.org/x/oauth2`, `x/time`, `x/sync` | 0.35.0, 0.15.0, 0.25.0 | BSD | Signing in, and needed by it |
| `golang.org/x/term` | 0.49.0 | BSD | Typing a login without showing it |

### Packages of the Python kit

The kit itself needs none (D-031). LangChain and LangGraph are optional, MIT, and chosen by the developer. The tests pin `langchain` 1.5.2 and `langgraph` 1.2.25 in `sdk/python/requirements-dev.txt`, and run a second time with the newest ones. Licences read on PyPI on 24 December 2026.

### Packages of the server

Checked on 24 December 2026. All versions are pinned in `server/requirements.txt`, and the images of the services by their hash in `deploy/compose.yaml`.

| Package | Version | Licence | For |
|---|---|---|---|
| `fastapi`, `starlette`, `uvicorn` | 0.168.4, 1.11.2, 0.41.0 | MIT, BSD, BSD | The API |
| `asyncpg` | 0.32.0 | Apache-2.0 | PostgreSQL |
| `nats-py` | 2.17.0 | Apache-2.0 | The queue |
| `httpx`, `anyio` | 0.28.1, 4.16.0 | BSD, MIT | ClickHouse, login services, `pharos-decision` |
| `PyJWT`, `cryptography` | 2.15.1, 51.0.1 | MIT, Apache-2.0 or BSD | Tokens and signatures |
| `sqlglot` | 30.41.0 | MIT | Reads SQL |
| `presidio-analyzer`, `phonenumbers` | 2.2.366, 9.0.46 | MIT, Apache-2.0 | Personal data with a fixed form |
| `spacy`, `en_core_web_sm` | 3.8.21, 3.8.0 | MIT, MIT | Names in English |
| `tldextract` | 5.4.0 | BSD-3-Clause | Domains that exist |
| `onnxruntime`, `tokenizers`, `numpy` | 1.32.0, 0.22.2, 2.4.3 | MIT, Apache-2.0, BSD-3-Clause | Run the model that looks for orders in a text |
| `prompt-injection-guard-small` | v2.7.1, `e06f9626` | Apache-2.0, from mmBERT-small (MIT) | The model itself |
| `tzdata` | 2025.3 | Apache-2.0 | Names of time zones, also the old ones that browsers use |

### Packages of the pretend company

Checked on 24 December 2026. They are never installed on a computer of an employee.

| Package | Version | Licence | For |
|---|---|---|---|
| `aiosmtpd` | 1.4.6 | Apache-2.0 | The mail server |
| `mcp` | 2.4.1 | MIT | The MCP servers |
| `agentdojo` | 0.1.35 | MIT | Tasks and attacks for measuring. Not installed, see D-059 |
| `deepdiff`, `docstring-parser`, `email-validator` | 9.3.0, 0.18.0, 2.3.0 | MIT, MIT, Unlicense | AgentDojo needs them |
| `langchain`, `langgraph` | 1.5.2, 1.2.25 | MIT | The office helper |

### Packages of the dashboard

Checked on 24 December 2026. All versions are pinned exactly, and `npm audit` found no known fault. Install scripts of packages are switched off (`npm ci --ignore-scripts`).

| Package | Version | Licence | For |
|---|---|---|---|
| `next`, `react`, `react-dom` | 16.5.3, 19.3.1, 19.3.1 | MIT | Pages |
| `@astryxdesign/core`, `@astryxdesign/theme-neutral`, `@stylexjs/stylex` | 0.7.34, 0.7.34, 0.19.2 | MIT | Form controls (D-036) |
| `openid-client`, `jose` | 6.9.1, 6.3.1 | MIT | Sign-in and encrypted cookies |
| `@fontsource-variable/*` | 5.3.1 | OFL-1.1 | Three fonts, served by the dashboard |

The command-line tool of Astryx is not a part of the project, because one of its packages has known faults.

## 8. Checklist before a module is Done

- [ ] New input has limits, and tests with bad, huge and empty input
- [ ] Nothing private appears in logs, errors, events or test data
- [ ] Every new endpoint has tests for no sign-in, wrong role and wrong company
- [ ] Every new package was checked: is it needed, which licence, is it maintained, is the version pinned
- [ ] Every new failure path chooses the stricter result and has a test
- [ ] Every vendor field used in code is in [connectors.md](connectors.md) and marked Verified or Tested
- [ ] The threat table in section 3 is still correct
- [ ] The full diff was read before pushing, and it holds no key, token or private data
