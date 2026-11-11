# Deep State

Deep State is a Go Discord bot for the Kenyan War Era community. It welcomes new members in the Discord lobby with personalized artwork. The first v1.0 deployment ran from `main` on Northflank on 10 November 2026.

> The behavior below comes from local `main` at `6352fb1fd4f51219e3b137ee80983bdbc2bb2fba`. Verify the deployed commit and runtime settings in Northflank when checking production behavior.

## Features

| Feature | Behavior |
| --- | --- |
| Lobby welcome | Mentions each non-bot member who joins the configured server. Includes their ordinal member count when counting succeeds. The count includes bot accounts. |
| Welcome artwork | Scans `welcome-media/` at startup and uses each PNG or GIF once per shuffled round. GIFs stay animated and PNGs become personalized cards. If rotation artwork is unavailable, the bot tries `welcome.png` and can fall back to a text-only welcome. |
| `/enlist` | Sends the Kenya–WarEra welcome text in a reply visible to the caller. |
| `/briefing` | Reads `briefing.txt` on each invocation and replies privately. It reports an unreadable file as unavailable and an empty file as having no briefing. |

Setting `DISCORD_WELCOME_ONLY=1` keeps join welcomes active and disables command registration and handling. Previously registered commands may still appear in Discord without responding.

## Run locally

1. Install Git and a Go toolchain compatible with the Go 1.27.2 version declared in [go.mod](go.mod). Clone the repository and open its root directory.

   ```sh
   git clone https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot.git
   cd Deep-State-War-Era-Discord-Bot
   ```

2. Create or open a bot application in the Discord Developer Portal. Enable **Server Members Intent**, install the bot in a test server, and check its effective **View Channel**, **Send Messages**, **Attach Files**, and **Embed Links** permissions in the lobby.
3. Set these environment variables in the shell that will run the bot. Use the Discord bot token as a secret.

   | Variable | Required | Purpose |
   | --- | --- | --- |
   | `DISCORD_BOT_TOKEN` | Yes | Token for the installed bot. |
   | `DISCORD_SERVER_ID` | Yes | Server for welcomes and command registration. |
   | `DISCORD_LOBBY_CHANNEL_ID` | Yes | Channel that receives join welcomes. |
   | `DISCORD_WELCOME_ONLY` | Optional | Exact value `1` enables welcome-only mode. Unset or any other value enables the command path. |

   All three required variables also apply in welcome-only mode.

4. From the repository root, run `go run .` or build and run the binary.

   ```sh
   go build -o deep-state .
   ./deep-state
   ```

   On Windows, build with `go build -o deep-state.exe .` and run `.\deep-state.exe`. Keep the working directory at the repository root so relative asset paths resolve.

5. Check the startup log, then join the test server with a non-bot account. Verify that one welcome with artwork appears in the configured lobby. If slash commands are enabled, try `/enlist` and `/briefing`.

## Docker and deployment

The [Dockerfile](Dockerfile) builds with Go 1.27.3 and runs `/app/deep-state` from `/app` in a Debian Bookworm slim image. It packages `welcome.png` and `welcome-media/`. To serve a briefing from the container, supply a readable `/app/briefing.txt` at deployment time.

Before deploying from `main`, record the Northflank build commit, check the runtime variables and command mode, and verify the replica count. Use one running instance for the welcome flow because each process handles join events independently. Keep v1.1 changes on `dev/v1.1` until they are ready to merge and deploy.

An HTTP `403` with Discord error `50013` points to missing permissions. Check the bot’s effective permissions in the lobby, including channel overrides, then test a fresh join.

## References

- [Discord Gateway and privileged intents](https://docs.discord.com/developers/events/gateway#privileged-intents)
- [Discord permissions](https://docs.discord.com/developers/topics/permissions)
- [Discord API error codes](https://docs.discord.com/developers/topics/opcodes-and-status-codes)
- [Northflank runtime variables](https://northflank.com/docs/v1/application/run/inject-runtime-variables)
- [Northflank container logs](https://northflank.com/docs/v1/application/observe/view-logs)
