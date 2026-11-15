# Deep State

Deep State is a Go Discord bot for the Kenyan War Era community. It welcomes new members with personalized artwork and can post a Book of Kenya message when a member leaves.

**v1.1 went live on Northflank on 15 November 2026.** [PR #2](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/pull/2) merged `dev/v1.1` into `main` at [`a3a77c5`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/a3a77c51f83a0edb0a2f2f7e51f7d8844c03fe21). The animated departure GIF was confirmed on the live Discord server. Text editing and the Get Verified welcome post passed test-server checks. Production ticket opening and template persistence across redeploys still need verification.

## Features

| Feature | Behavior |
| --- | --- |
| Lobby welcome | Welcomes a non-bot member who joins the configured server. The default message mentions the member and includes their ordinal count when available. |
| Welcome artwork | Scans `welcome-media/` at startup and uses each PNG or GIF once per shuffled round. It falls back to `welcome.png` or a text-only welcome when needed. |
| Departure notice | Posts in the configured departure channel when a non-bot member leaves. The default notice names the member without pinging them and includes the remaining member count when available. |
| Departure artwork | Attaches an animated GIF. If the file is unavailable, the notice goes out as text. |
| Message templates | Server managers can edit welcome and departure text and count lines from Discord. |
| Get Verified | The welcome post can send new members to the Ticket Tool panel in Reception. |

## Run locally

Use a Go toolchain compatible with Go 1.27.2, as declared in [go.mod](go.mod). Clone the repository or open your existing checkout. Run the commands from the repository root on the branch you want to test.

```sh
git clone https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot.git
cd Deep-State-War-Era-Discord-Bot
```

Enable **Server Members Intent** in the Discord Developer Portal and install the bot in a test server. Check effective **View Channel**, **Send Messages**, **Attach Files**, and **Embed Links** permissions in the lobby and the departure channel if they are separate.

| Variable | Required | Purpose |
| --- | --- | --- |
| `DISCORD_BOT_TOKEN` | Yes | Token for the installed Discord bot. |
| `DISCORD_SERVER_ID` | Yes | Server that the bot listens to. |
| `DISCORD_LOBBY_CHANNEL_ID` | Yes | Channel that receives welcome posts. |
| `DISCORD_DEPARTURE_CHANNEL_ID` | No | Channel that receives departure notices. An unset or empty value disables them. Use the lobby ID to post both there. |
| `DISCORD_DEPARTURE_GIF_PATH` | No | Overrides the departure artwork path. The default is `departure.gif` relative to the working directory. |
| `DISCORD_VERIFICATION_PANEL_URL` | No | Full link to the Ticket Tool panel message. A blank value hides the verification prompt and button. |
| `DISCORD_VERIFICATION_PROMPT` | No | Text above the verification button. A blank value uses the built-in Reception prompt. |

The examples below send departures to the test lobby. Use a different channel ID in the departure assignment to test a separate destination. Paste the test Ticket Tool panel message link at the optional prompt to enable Get Verified.

### Ubuntu Bash

```bash
(
  read -rsp "Discord bot token: " DISCORD_BOT_TOKEN
  printf '\n'
  read -rp "Discord server ID: " DISCORD_SERVER_ID
  read -rp "Discord lobby channel ID: " DISCORD_LOBBY_CHANNEL_ID
  export DISCORD_BOT_TOKEN DISCORD_SERVER_ID DISCORD_LOBBY_CHANNEL_ID
  export DISCORD_DEPARTURE_CHANNEL_ID="$DISCORD_LOBBY_CHANNEL_ID"
  read -rp "Ticket panel link (optional): " DISCORD_VERIFICATION_PANEL_URL
  export DISCORD_VERIFICATION_PANEL_URL
  go run .
)
```

### Windows PowerShell

```powershell
$env:DISCORD_SERVER_ID = Read-Host "Discord server ID"
$env:DISCORD_LOBBY_CHANNEL_ID = Read-Host "Discord lobby channel ID"
$env:DISCORD_DEPARTURE_CHANNEL_ID = $env:DISCORD_LOBBY_CHANNEL_ID
$env:DISCORD_VERIFICATION_PANEL_URL = Read-Host "Ticket panel link (optional)"
$token = Read-Host "Discord bot token" -AsSecureString
$env:DISCORD_BOT_TOKEN = [Net.NetworkCredential]::new('', $token).Password
Remove-Variable token
try {
    go run .
} finally {
    Remove-Item Env:DISCORD_BOT_TOKEN -ErrorAction SilentlyContinue
}
```

With a non-bot test account, join and leave the configured server. Check for one welcome in the lobby and one departure in the selected channel, with the GIF and remaining count.

## Set up Get Verified

1. In Reception, open the menu on the existing Ticket Tool panel message and choose **Copy Message Link**.
2. Set `DISCORD_VERIFICATION_PANEL_URL` to that full message link and restart the bot. Make sure members awaiting verification can see the destination channel and read the panel.
3. Join with an unverified test account. In the lobby, click **🎟️ Get Verified**, then use Ticket Tool’s existing button on the panel to open a verification ticket.

Deep State adds the prompt and link button to the same welcome post, including artwork and text-only welcomes. Ticket Tool opens the ticket for staff verification.

Set `DISCORD_VERIFICATION_PROMPT` to customize the line above the button. The default is:

> Your first stop is **Reception**. Open a verification ticket and our staff will help you get set up.

## Configure welcome and departure text

In the configured Discord server, use an account with **Manage Server** or **Administrator** permission.

1. Run `/deepstate text help` to open the private guide in Discord.
2. Run `/deepstate text edit`. In `message`, choose **Welcome** or **Departure**. Fill in `text` for the main message and `count` for the line shown when a member count is available.
3. Wait for the private save confirmation, then trigger a join or departure with a test account to see the result.

| Message | Option | Supported placeholder | Example value to enter |
| --- | --- | --- | --- |
| Welcome | `text` | `{mention}` inserts the Discord mention. | `Welcome {mention} to Kenya!` |
| Welcome | `count` | `{ordinal}` inserts an ordinal such as `4th`. | `You're our {ordinal} member!` |
| Departure | `text` | `{name}` inserts the member’s display name. | `{name} has left the server.` |
| Departure | `count` | `{count}` inserts the remaining total such as `3`. | `{count} members remain.` |

Both fields require text. Placeholders are optional. Keep the braces around any placeholder you use and use only the placeholder listed for that field.

The bot applies edits immediately and saves each server’s templates in `messages-{guildID}.json` in its working directory. A missing file uses the built-in defaults. Edits survive a restart that reuses the same file. Artwork still comes from `welcome-media/`, `welcome.png`, and the configured departure GIF path.

## Docker and deployment

Northflank’s `deep-state` combined service tracks `main` with CI and CD enabled. A merge to `main` starts a Docker build. Northflank deploys the image after the build succeeds.

The [Dockerfile](Dockerfile) builds with Go 1.27.3 and runs `/app/deep-state` from `/app` on Debian Bookworm slim as UID/GID `65532:65532`. It copies the welcome assets and `departure.gif` into the runtime image. It also assigns ownership of `/app` to the runtime user so the bot can save message templates.

### Deploy and check

1. Confirm the intended `main` commit in Northflank’s **Builds**, then confirm the corresponding image is running and logs show `Connected as Deep State`. Use one replica.
2. Check the server and destination channel IDs, the verification panel link, and any GIF path override in **Runtime variables**. The bot loads the GIF at startup, so restart or redeploy after changing the asset or its path.
3. Join with an unverified test account, open a ticket from the linked Ticket Tool panel, and confirm the departure GIF and count. Run `/deepstate text help` and test a template save. If the bot posts a text-only departure, check the startup logs for `Could not read departure GIF` and confirm the runtime path.

The bot saves edits to `/app/messages-{guildID}.json` during the container’s lifetime. The Dockerfile does not copy saved template JSON into the runtime image. Back up custom wording before replacing the container until durable storage is configured and verified.

v1.1 registers `/deepstate` and no longer reads `DISCORD_WELCOME_ONLY`. If `/enlist` or `/briefing` still appears, check for leftover guild command registrations. If a release breaks the bot, deploy the last known working build from Northflank’s **Builds**, restore its runtime settings, and repeat its smoke tests.

## References

- [Discord Gateway and privileged intents](https://docs.discord.com/developers/events/gateway#privileged-intents)
- [Discord permissions](https://docs.discord.com/developers/topics/permissions)
- [Discord API error codes](https://docs.discord.com/developers/topics/opcodes-and-status-codes)
- [Northflank CI and CD](https://northflank.com/docs/v1/application/release/manage-ci-cd)
- [Northflank runtime variables](https://northflank.com/docs/v1/application/run/inject-runtime-variables)
- [Northflank container logs](https://northflank.com/docs/v1/application/observe/view-logs)
