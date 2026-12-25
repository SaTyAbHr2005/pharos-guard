# Approvals in Slack and Microsoft Teams

Pharos can tell a group in Slack or Teams that somebody waits for an approval. This page shows how to set it up. The rules are in [contracts.md](contracts.md) section 14, and what the two services can do is in [connectors.md](connectors.md#13-chat-services).

**Not tested with the real services.** It was built from their official pages and tested with a simulator. Names in their menus can be different.

## What leaves the company

| `details` | The message holds |
|---|---|
| `false` | Who asks, which agent, the kind of the action, and a link |
| `true` | Also the summary, which can name a file or an address, and the reason. In Slack, people can then decide with a button |

Switch the details on only when your company allows that such names are stored at Slack or Microsoft.

## Slack

1. Create an app for your workspace on [api.slack.com/apps](https://api.slack.com/apps).
2. Give its bot the scope `chat:write`. It needs no other one.
3. Install the app in the workspace. Copy the token of the bot, which goes to `bot_token`.
4. Copy the "Signing Secret" of the app. It goes to `signing_secret`.
5. Invite the app to each channel that gets messages.
6. Only for deciding in Slack: open "Interactivity & Shortcuts", switch it on, and set the Request URL to `https://<your Pharos API>/api/v1/slack/actions`. Slack has to reach this address from the internet. Let your proxy pass only this one path, and do not let it change the body, because the signature covers every byte.

`team_id` is the ID of the workspace and starts with `T`. A channel is named by its ID too, which starts with `C` or `G`, not by its name.

An app for a whole organisation (Enterprise Grid) and Slack for the government of the USA are not supported.

## Microsoft Teams

1. Open the channel, then "More options" and "Workflows".
2. Choose the template "Send webhook alerts to a channel" and save it.
3. The workflow must accept requests from "Anyone", because Pharos sends no token. So the address is a password. Who has it can write into the channel.
4. Copy the address. It goes to `channels`.

A workflow belongs to the person who made it. Add a second owner, otherwise it stops when this person leaves.

Nobody can decide in Teams. The message has a link to the page. It does not change after a decision.

## The file

Copy `deploy/chat.example.json` to a place outside of the repository and fill it in. The first name is the ID of the company. Leave `slack` or `teams` out when you do not use it.

- `channels` maps a group from your policies to a channel. A group without a channel gets no message.
- Only the person who runs Pharos should be able to read the file.
- Two companies cannot use the same Slack workspace.
- Pharos reads the file when it starts. Start the API and the worker again after a change.

A mistake in the file stops both programs. The error names the place and never the value.

## Running it

Set `PHAROS_CHAT_FILE` to the file and `PHAROS_DASHBOARD_URL` to the address of the dashboard, for the API and for the worker. The worker is `python -m pharos_server.workers.chat`. On a computer for development, `scripts/dev.py serve` and `images` start it when `PHAROS_CHAT_FILE` is set.

The dashboard needs its own secret at the login service, in `PHAROS_DASHBOARD_CLIENT_SECRET`, and the API needs its name there, in `PHAROS_DECISION_CLIENTS` (`pharos-dashboard` when left out). Otherwise nobody can decide, on the page or in Slack.

## Connecting an account

A person who wants to decide in Slack presses a button there. A dialog asks for a code. The code is on the page "chat" of the dashboard, works once and for 10 minutes. After five wrong codes in an hour, this Slack account has to wait. One person has one Slack account.

- The groups of a person come from the last sign-in, at most 7 days ago. After that, Pharos asks for a new one. So somebody who loses a group or leaves can decide in Slack for up to 7 days, when nobody removes the connection.
- **Who takes over a connected Slack account can decide for that person.** Ask for a second factor in Slack.

## When something does not arrive

The log of the worker names the company, the service, the group and the reason, never a password or an address.

| The log says | Look at |
|---|---|
| `Slack said invalid_auth`, `account_inactive` or `token_revoked` | `bot_token` |
| `Slack said channel_not_found` or `not_in_channel` | The ID of the channel, and whether the app was invited |
| `too many messages` | Nothing. The worker waits as long as the service wants |
| `status 401`, `status 404` for Teams | The address, and whether the workflow is on |

The worker tries again with growing pauses of up to 15 minutes, until the request is over. The page of the dashboard always works, also when the chat does not.
