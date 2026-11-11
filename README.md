# Deep State

Deep State is a Go Discord bot for the Kenyan War Era community. It welcomes new members with personalized artwork and can post a Book of Kenya message when a member leaves.

**v1.1 Departure** passed local testing. The departure update was pushed to `dev/v1.1`. The first v1.0 deployment ran from `main` on Northflank. Verify the running commit in Northflank before assuming production has the departure feature.

## Features

| Feature | Behavior |
| --- | --- |
| Lobby welcome | Mentions a non-bot member who joins the configured server and includes their ordinal member count when available. |
| Welcome artwork | Scans `welcome-media/` at startup and uses each PNG or GIF once per shuffled round. It falls back to `welcome.png` or a text-only welcome when needed. |
| Departure notice | Posts in the configured departure channel when a non-bot member leaves. It names the member without pinging them and includes the remaining member count when available. |
| Departure artwork | Attaches an animated GIF. If the file is unavailable, the notice goes out as text. |

## Run locally

Use a Go toolchain compatible with Go 1.27.2, as declared in [go.mod](go.mod). Clone the repository or open your existing checkout. Run the commands from the repository root on the branch you want to test.

```sh
git clone https://github.com/innocentHawi/Deep-State---War-Era-Discord-Bot.git
cd Deep-State---War-Era-Discord-Bot
```

Enable **Server Members Intent** in the Discord Developer Portal and install the bot in a test server. Check effective **View Channel**, **Send Messages**, **Attach Files**, and **Embed Links** permissions in the lobby and the departure channel if they are separate.

| Variable | Required | Purpose |
| --- | --- | --- |
| `DISCORD_BOT_TOKEN` | Yes | Token for the installed Discord bot. |
| `DISCORD_SERVER_ID` | Yes | Server that the bot listens to. |
| `DISCORD_LOBBY_CHANNEL_ID` | Yes | Channel that receives welcome posts. |
| `DISCORD_DEPARTURE_CHANNEL_ID` | No | Channel that receives departure notices. An unset or empty value disables them. Use the lobby ID to post both there. |
| `DISCORD_DEPARTURE_GIF_PATH` | No | Overrides the departure artwork path. The default is `departure.gif` relative to the working directory. |

The examples below send departures to the test lobby. Use a different channel ID in the departure assignment to test a separate destination.

### Ubuntu Bash

```bash
(
  read -rsp "Discord bot token: " DISCORD_BOT_TOKEN
  printf '\n'
  read -rp "Discord server ID: " DISCORD_SERVER_ID
  read -rp "Discord lobby channel ID: " DISCORD_LOBBY_CHANNEL_ID
  export DISCORD_BOT_TOKEN DISCORD_SERVER_ID DISCORD_LOBBY_CHANNEL_ID
  export DISCORD_DEPARTURE_CHANNEL_ID="$DISCORD_LOBBY_CHANNEL_ID"
  go run .
)
```

### Windows PowerShell

```powershell
$env:DISCORD_SERVER_ID = Read-Host "Discord server ID"
$env:DISCORD_LOBBY_CHANNEL_ID = Read-Host "Discord lobby channel ID"
$env:DISCORD_DEPARTURE_CHANNEL_ID = $env:DISCORD_LOBBY_CHANNEL_ID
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

## Docker and deployment

The existing [Dockerfile](Dockerfile) builds with Go 1.27.3 and runs `/app/deep-state` from `/app` in a Debian Bookworm slim image. Before deploying Departure, verify that the release image includes a readable `/app/departure.gif` or that the configured path points to a readable mounted GIF.

In Northflank, verify the build commit, destination IDs, and replica count. Use one bot instance per server to avoid duplicate event handling. An HTTP `403` with Discord error `50013` points to missing permissions. Check channel overrides in the destination that failed, then repeat the corresponding join or leave test.

The v1.1 cleanup calls for retiring `/enlist`, `/briefing`, and `DISCORD_WELCOME_ONLY`. Confirm the cleanup is in the release commit. If old commands remain visible after rollout, check their guild registrations in Discord.

## References

- [Discord Gateway and privileged intents](https://docs.discord.com/developers/events/gateway#privileged-intents)
- [Discord permissions](https://docs.discord.com/developers/topics/permissions)
- [Discord API error codes](https://docs.discord.com/developers/topics/opcodes-and-status-codes)
- [Northflank runtime variables](https://northflank.com/docs/v1/application/run/inject-runtime-variables)
- [Northflank container logs](https://northflank.com/docs/v1/application/observe/view-logs)
