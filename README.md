# Deep State

Deep State is a Go Discord bot for the Kenyan War Era community. It welcomes new members with personalized artwork, posts departure notices, assigns starter roles, and provides War Era battle reports.

**v1.1 went live on Northflank on 15 November 2026.** [PR #2](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/pull/2) merged `dev/v1.1` into `main` at [`a3a77c5`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/a3a77c51f83a0edb0a2f2f7e51f7d8844c03fe21). The animated departure GIF was confirmed on the live Discord server. Text editing and the Get Verified welcome post passed test-server checks. Production ticket opening and template persistence across redeploys still need verification.

**v1.4 battle reports, documentation updated 21 November 2026.** [`dev/v1.4` at `06c89a2`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/06c89a2af51bc6fe48db503c0f6c6271fca5448b) adds public battle reports, role-based report access, recent damage trends, and conditional round finish scenarios. GitHub `main` contains the [v1.3 merge at `3e81b3d`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/3e81b3dae8806d5372905f8b96960b91f1c08eef). Discord tests confirmed report display and trends. The v1.4 merge, deployed SHA, and production smoke tests still need verification.

## Features

| Feature | Behavior |
| --- | --- |
| Lobby welcome | Welcomes a non-bot member who joins the configured server. The default message mentions the member and includes their ordinal count when available. |
| Welcome artwork | Rotates PNGs and GIFs from the private Appwrite bucket and falls back to bundled `welcome.png`. |
| Artwork administration | Administrators can list, upload, and remove welcome artwork from Discord. |
| Departure notice | Posts in the configured departure channel when a non-bot member leaves. The default notice names the member without pinging them and includes the remaining member count when available. |
| Departure artwork | Attaches an animated GIF. If the file is unavailable, the notice goes out as text. |
| Message templates | Server managers can edit welcome and departure text and count lines from Discord. |
| Get Verified | The welcome post can send new members to the Ticket Tool panel in Reception. |
| Join roles | Assigns configured starter roles to new human members. |
| Command help | Opens a private, permission-aware guide with clickable commands. |
| Battle reports | Publishes battle and active-round snapshots, with optional trends and finish scenarios, for requests from administrators or the selected battle role. |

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
| `WARERA_API_KEY` | For battle reports | War Era API key. Blank or unset disables report lookups while the bot continues running. Read at startup. |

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

The bot applies edits immediately and saves each server’s templates in `messages-{guildID}.json` in its working directory. A missing file uses the built-in defaults. Edits survive a restart that reuses the same file. See the Appwrite section for welcome artwork settings.

## Appwrite welcome artwork

Use the checkout you intend to deploy. Keep the `welcome-artwork` bucket private and use a server key in the same project with `files.read`, `files.write`, `rows.read`, and `rows.write`. Seed the bucket with eligible PNG or GIF files up to 5 MiB in Appwrite Console.

| Variable | Value |
| --- | --- |
| `APPWRITE_ENDPOINT` | Regional HTTPS API endpoint ending in `/v1`. |
| `APPWRITE_PROJECT_ID` | ID of the Appwrite project. |
| `APPWRITE_BUCKET_ID` | ID of the private welcome-artwork bucket. |
| `APPWRITE_API_KEY` | Server key with `files.read`, `files.write`, `rows.read`, and `rows.write`. Store it as a secret. |

Set all four variables together. The bot uses bundled `welcome.png` when Appwrite is disabled, invalid, empty, or unavailable, or when the selected download fails. If bundled `welcome.png` is unreadable, the welcome can be text only. The image copies root `welcome.png` and `departure.gif` to `/app` and uses Appwrite for the rotation.

### Quota storage

In the same Appwrite project, create a TablesDB database with ID `deep-state` and a table with ID `media-write-slots`. Add a required Text column named `action` with a maximum length of 16. Keep table permissions empty for server-key access.

### Local test on Ubuntu or Windows

Set the Appwrite variables in the same terminal before running the Discord launch block above. When testing ends, clear the Appwrite key with `unset APPWRITE_API_KEY` in Bash or `Remove-Item Env:APPWRITE_API_KEY` in PowerShell.

**Ubuntu Bash**

```bash
export APPWRITE_ENDPOINT='https://<region>.cloud.appwrite.io/v1'
export APPWRITE_PROJECT_ID='<project-id>'
export APPWRITE_BUCKET_ID='<bucket-id>'
read -rsp 'Appwrite API key: ' APPWRITE_API_KEY
printf '\n'
export APPWRITE_API_KEY
```

**Windows PowerShell**

```powershell
$env:APPWRITE_ENDPOINT = 'https://<region>.cloud.appwrite.io/v1'
$env:APPWRITE_PROJECT_ID = '<project-id>'
$env:APPWRITE_BUCKET_ID = '<bucket-id>'
$key = Read-Host 'Appwrite API key' -AsSecureString
$env:APPWRITE_API_KEY = [Net.NetworkCredential]::new('', $key).Password
Remove-Variable key
```

## Manage artwork in Discord

Media commands require **Administrator**. Replies are private.

| Command | How to use it |
| --- | --- |
| `/deepstate media list` | No option. Shows filenames and Appwrite file IDs privately. Uses no write quota or cooldown. |
| `/deepstate media add` | Required file attachment. Upload a PNG or GIF up to 5 MiB with the matching extension. |
| `/deepstate media remove` | Required file_id string. Copy the Appwrite file ID from the list. |

Use #server-administration for staff commands. The bot checks Administrator for media commands and does not enforce a channel ID. If Discord Integrations restricts /deepstate by channel, allow the staff channel there and test access with an administrator and a non-admin account.

Add and remove share a 10-second per-user cooldown on attempts, held in memory. The daily allowance is six changes per server across both commands and resets at midnight Kenya time (UTC+3). Appwrite stores the date-specific reservations, so restarting one bot process does not reset the daily allowance. Confirmed rejected writes generally release their reservation. A write Appwrite could not confirm can retain its slot.

Successful uploads and removals trigger an immediate rotation refresh. Edits in Appwrite Console appear at the next five-minute refresh. If an upload or removal result is uncertain, check the list before retrying.

## Command navigation

Run `/deepstate help` to open a private menu with clickable commands. Administrators see Message text, Welcome artwork, Join roles, and Battle statistics. Manage Server grants Message text. The selected battle role grants Battle statistics with the report command. Members with both permissions see both categories. Only administrators see battle access configuration.

## Automatic join roles

In the existing Appwrite TablesDB database `deep-state`, create a private table with ID `join-role-settings`. Add an optional Varchar column `role_ids` with size 20, Array enabled, and no default. The row ID is the Discord server ID from `DISCORD_SERVER_ID`. The first successful add creates the row. A missing row starts with an empty list. Configure Republic of Kenya with its own role IDs through Discord. ORDO VACUI settings stay in that test server’s row.

Grant Deep State Manage Roles and place its highest role above the starter roles. Add accepts regular server roles and excludes `@everyone`, integration-managed roles, and roles with Administrator or Manage Roles.

| Administrator command | What it does |
| --- | --- |
| `/deepstate roles list` | Privately shows the roles configured for new members. |
| `/deepstate roles add` | Use the `role` picker to add a starter role. |
| `/deepstate roles remove` | Use the `role` picker to stop assigning that role to future joins. |

Saved changes apply to future joins by human members. Removing a role from the list leaves existing members’ roles in place. Appwrite supplies the saved list after a restart.

## War Era battle reports

### Commands and visibility

| Command | Who can use it | Result |
| --- | --- | --- |
| `/deepstate battle report battle:<battle-link-or-id>` | Administrator or the configured battle role | Public report in the current channel. |
| `/deepstate battle access` | Administrator | Privately shows the selected role. Omitting `role` does not clear it. |
| `/deepstate battle access role:@YourRole` | Administrator | Privately saves or replaces the one role allowed to request reports. |
| `/deepstate help` | Administrator, Manage Server, or the configured battle role | Private navigation showing permitted categories. |

Authorized, valid report requests post publicly in the channel where the command is used. Anyone who can read that channel can read the report. Permission denials, invalid input, missing API-key replies, access settings, and help are private. A lookup failure after public acknowledgement also appears publicly.

Paste a link such as `https://app.warera.io/battle/<24-character-hex-id>` into the `battle` option, or use the raw 24-character hexadecimal ID. The bot validates the input before contacting War Era. It accepts HTTPS links on `app.warera.io` with the `/battle/<id>` path.

### Configure the API and access role

1. Add `WARERA_API_KEY` as a secret in the local shell or Northflank runtime variables, then restart the bot. The client uses `https://api2.warera.io/trpc/` with the `X-API-Key` header. No API base URL variable is provided.
2. In the existing Appwrite TablesDB database `deep-state`, create a private table with ID `battle-settings`. Add a single Varchar column `access_role_id` with size 20, Array disabled, and no default. It can be optional to support an empty setting. Keep public table permissions empty and use the existing server key with rows.read and rows.write.
3. In the configured server, run `/deepstate battle access role:@YourRole`. Choose a regular member role. `@everyone` and integration-managed roles are rejected. This setting authorizes existing role holders and does not assign the role to anyone.
4. The registered `/deepstate` command still defaults to Manage Server. In Server Settings > Integrations > Deep State, allow the selected battle role to use `/deepstate` and allow the intended report channel. Members also need channel access and Use Application Commands. Test with a role holder who has no Manage Server permission. The bot continues to enforce each subcommand’s own permissions.

Each server uses its Discord server ID as the row ID. The first successful access command creates or updates the row. The bot applies the selected role only after Appwrite confirms the save and reloads it at startup. A missing row or failed load leaves reports available to administrators only. Direct Console edits require a bot restart.

For local testing, set the key in the same terminal before running the Discord launch block. Keep the existing Appwrite variables set to save and reload the access role.

**Ubuntu Bash**

```bash
read -rsp 'War Era API key: ' WARERA_API_KEY
printf '\n'
export WARERA_API_KEY
```

**Windows PowerShell**

```powershell
$warKey = Read-Host 'War Era API key' -AsSecureString
$env:WARERA_API_KEY = [Net.NetworkCredential]::new('', $warKey).Password
Remove-Variable warKey
```

After testing, clear the key with `unset WARERA_API_KEY` in Bash or `Remove-Item Env:WARERA_API_KEY` in PowerShell.

### Read a report

| Report section | What it means |
| --- | --- |
| Battle summary | Attacker, defender, active or ended status, rounds won, and the number needed to win. The title links to the battle. |
| Current round | Damage, damage share, and score for each side. Ended battles show the summary only. |
| Damage control | The lead and additional damage needed to move ahead, assuming the leader adds none. This is the gap plus one. |
| Scoring tick | Next tick time and countdown in the viewer’s Discord time zone, plus its point value when available. |
| Recent damage trend | Observed damage rates and changes in the lead from two usable readings. |
| Round finish scenarios | Conditional terrain-point finish times for each side taking every remaining tick. |

The first active-round report saves a baseline. Request the same battle again after at least one minute to compare damage per minute, changes in the gap, and an overtake estimate when the trailing side is gaining faster. Reports requested by different members share the same baseline in one bot process.

A successful comparison becomes the next baseline. A new round starts a separate baseline. If the previous reading is over 15 minutes old, the bot saves a fresh baseline. Restarting clears trend history. Lower same-round damage totals and older requests completing out of order are excluded from comparisons.

Round finish scenarios show when each side could reach the terrain-point target if it wins every remaining scoring tick. The bot reads the target and point tiers from game configuration and assumes a two-minute tick interval. Scenarios appear only with a future next-tick time and a matching live tick value. They are conditional estimates. Damage-rate overtake estimates also assume both observed rates continue, and the round may end first.

Each report is a snapshot. Re-run the command for fresh statistics. If the battle ends while loading, request a new report to refresh the final round wins.

### API use and failure handling

Battle requests run on demand and add no battle polling loop. A complete active report can make up to four War Era API calls for the battle, country names, live round, and scoring configuration. Ended reports use the first two. The bot still uses Northflank CPU, memory, and network for each request. Free-tier capacity depends on usage. This version has no battle-specific cooldown or daily quota. The artwork write limits apply only to artwork changes.

Each report has a shared 25-second deadline. HTTP requests have a 15-second timeout, and the scoring-configuration lookup has up to three seconds within that deadline. There are no automatic retries. Battle or country lookup failure produces a short retry message. A live-round failure retains the battle summary with an availability notice. Missing or inconsistent scoring data omits finish scenarios.

Known wording issue at 06c89a2. The successful battle access save reply says reports remain private. That sentence is stale. The report handler publishes authorized reports, as confirmed in the Discord test. Correct the confirmation text in a code follow-up.

Feature source at the documented revision includes [commands](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/06c89a2af51bc6fe48db503c0f6c6271fca5448b/battle_commands.go), [access settings](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/06c89a2af51bc6fe48db503c0f6c6271fca5448b/battle_access.go), [trend history](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/06c89a2af51bc6fe48db503c0f6c6271fca5448b/battle_history.go), [round statistics](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/06c89a2af51bc6fe48db503c0f6c6271fca5448b/battle_round_report.go), [finish scenarios](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/06c89a2af51bc6fe48db503c0f6c6271fca5448b/battle_round_projection.go), and the [API client](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/06c89a2af51bc6fe48db503c0f6c6271fca5448b/warera_api.go).

## Docker and deployment

Northflank’s `deep-state` combined service tracks `main` with CI and CD enabled. The [Dockerfile](Dockerfile) builds with Go 1.27.3 and runs as `65532:65532` in `/app` on Debian Bookworm slim. The image bundles `welcome.png` and `departure.gif`. `/app` is writable for template saves.

Run the image checks from the repository root in Bash or PowerShell with Linux containers.

```sh
docker build -t deep-state:v1.4 .
docker run --rm --entrypoint test deep-state:v1.4 -r /app/welcome.png
docker run --rm --entrypoint test deep-state:v1.4 -r /app/departure.gif
docker run --rm --entrypoint test deep-state:v1.4 -w /app
```

1. Back up custom message templates. Keep the existing Discord and Appwrite runtime variables. Create the private battle-settings table and access_role_id column in the production Appwrite project. Confirm rows.read and rows.write, then add WARERA_API_KEY as a runtime secret.
2. From the v1.4 checkout, run go test ./... and the image checks. Merge dev/v1.4 into main when ready, then match the running Northflank build to the resulting main commit. Use one running replica. Check Connected as Deep State and Loaded battle access settings from Appwrite in startup logs.
3. As an administrator in Republic of Kenya, run /deepstate battle access role:@YourRole. Check the saved setting with /deepstate battle access. Allow that role and the intended report channel in Discord Integrations, then test help and a report using a non-admin role holder. Verify an unapproved member is denied.
4. Confirm another channel reader can see the report. Request the same active battle again after at least one minute to check the trend. Restart once and confirm the role setting survives while the trend begins with a fresh baseline. Smoke-test welcomes, departures, Get Verified, join roles, text edits, and artwork.

If a role holder cannot see the command, check Discord Integrations as well as the saved battle role. If settings fail to load or save, check `deep-state/battle-settings`, the `access_role_id` column, and the Appwrite key scopes. If reports are unavailable, confirm `WARERA_API_KEY` is present in the running process and inspect the War Era HTTP status in logs. The code does not retry HTTP 429 responses automatically.

To roll back, redeploy the last known working Northflank image and restore its runtime settings. The current GitHub v1.3 merge is `3e81b3d`. Use the actual previously verified deployment as the rollback target. Retain Appwrite rows and backed-up templates. Restarting clears battle trend baselines.

## References

- [Discord Gateway and privileged intents](https://docs.discord.com/developers/events/gateway#privileged-intents)
- [Discord permissions](https://docs.discord.com/developers/topics/permissions)
- [Discord API error codes](https://docs.discord.com/developers/topics/opcodes-and-status-codes)
- [Northflank CI and CD](https://northflank.com/docs/v1/application/release/manage-ci-cd)
- [Northflank runtime variables](https://northflank.com/docs/v1/application/run/inject-runtime-variables)
- [Northflank container logs](https://northflank.com/docs/v1/application/observe/view-logs)
- [Appwrite API key scopes](https://appwrite.io/docs/partners/project/api-keys#scopes)
- [Appwrite Storage API](https://appwrite.io/docs/references/cloud/server-rest/storage)
- [Appwrite TablesDB API](https://appwrite.io/docs/references/cloud/server-rest/tablesDB)
