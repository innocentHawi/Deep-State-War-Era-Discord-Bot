# Deep State

Deep State is a Go Discord bot for the Kenyan War Era community. It welcomes members with artwork, posts departure notices, assigns starter roles, provides battle reports, publishes an automatic country-event feed, and provides private military-unit readiness reports.

**Version 1.6 documentation · 12 December 2026.** Covers [`dev/v1.6` at `a9cd375`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/a9cd375ebcb5a11f12bdc598021d8e330fe44af3). This update adds a per-server military-unit registry, private officer readiness reports, current HP, and an optional validated skill-point split.

## What changed in v1.6

- Administrators register, list, and remove MUs with `/deepstate unit` commands; the staff help menu adds **Military units**.
- Officers use `/unit readiness` in one configured channel, with MU autocomplete and eight-member roster pages.
- The default view shows pill status, active-phase expiry, and current HP. `build:True` shows Combat, Economy, and Other skill-point totals instead of HP.
- Readiness uses a shared two-minute cache per MU and page-local skills readings. Reports stay private.
- Add `DISCORD_UNIT_OFFICER_ROLE_ID` and `DISCORD_UNIT_CHANNEL_ID`; the registry uses the existing Appwrite `feed-state` table without a new schema change.
- The equipment/gear view has been removed. Existing country-feed and battle-report features remain available.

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
| Command help | Opens a private staff menu with clickable commands. Citizens use `/battle report` directly. |
| Battle reports | Publishes battle and active-round snapshots, with optional trends and finish scenarios, for requests from administrators or the selected battle role. |
| Military units | Administrators save an MU registry; configured officers request private pill-status, HP, or skill-point snapshots. |
| War Era feed | Checks tracked countries every 20 minutes and posts new events with readable titles. Administrators manage the country list in Discord; expired delivery records are cleaned up in bounded batches. |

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
| `WARERA_API_KEY` | For War Era features | War Era API key. Read at startup; used by battle reports, unit registration/readiness, and the country feed. |
| `DISCORD_FEED_CHANNEL_ID` | For the feed | Channel for automatic country-event posts. Unset or empty disables the feed. War Era and Appwrite must also be configured. Read at startup. |
| `DISCORD_UNIT_OFFICER_ROLE_ID` | For readiness | Exact officer role ID required by `/unit readiness`, including administrator requests. Read at startup. |
| `DISCORD_UNIT_CHANNEL_ID` | For readiness | Exact channel ID allowed for `/unit readiness`. Read at startup. |

Set the Appwrite and War Era variables from the sections below before launching to use their features. Enter the optional feed channel ID to enable feed polling. The examples below send departures to the test lobby. Use a different channel ID in the departure assignment to test a separate destination. Paste the test Ticket Tool panel message link at the optional prompt to enable Get Verified.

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
  read -rp "Feed channel ID (optional): " DISCORD_FEED_CHANNEL_ID
  export DISCORD_FEED_CHANNEL_ID
  go run .
)
```

### Windows PowerShell

```powershell
$env:DISCORD_SERVER_ID = Read-Host "Discord server ID"
$env:DISCORD_LOBBY_CHANNEL_ID = Read-Host "Discord lobby channel ID"
$env:DISCORD_DEPARTURE_CHANNEL_ID = $env:DISCORD_LOBBY_CHANNEL_ID
$env:DISCORD_VERIFICATION_PANEL_URL = Read-Host "Ticket panel link (optional)"
$env:DISCORD_FEED_CHANNEL_ID = Read-Host "Feed channel ID (optional)"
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

Use the intended source checkout. Keep the `welcome-artwork` bucket private and use a server key in the same project with `files.read`, `files.write`, `rows.read`, and `rows.write`. Seed the bucket with eligible PNG or GIF files up to 5 MiB in Appwrite Console.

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

Use #server-administration for staff commands. The bot checks Administrator for media commands and does not enforce a channel ID. Keep `/deepstate` restricted to staff in Discord Integrations. Give Citizen access only to `/battle` in the intended report channel.

Add and remove share a 10-second per-user cooldown on attempts, held in memory. The daily allowance is six changes per server across both commands and resets at midnight Kenya time (UTC+3). Appwrite stores the date-specific reservations, so restarting one bot process does not reset the daily allowance. Confirmed rejected writes generally release their reservation. A write Appwrite could not confirm can retain its slot.

Successful uploads and removals trigger an immediate rotation refresh. Edits in Appwrite Console appear at the next five-minute refresh. If an upload or removal result is uncertain, check the list before retrying.

## Command navigation

Staff start with `/deepstate help`. Its private menu shows Message text to members with Manage Server or Administrator. Administrators also see Welcome artwork, Join roles, Battle settings, War Era feed, and Military units. Citizens use `/battle report` directly. Officers use `/unit readiness` directly; the Military units help category contains administrator registry commands. The help menu has no Citizen report category or `/battle help` command.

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
| `/battle report battle:<battle-link-or-id>` | Administrator or the configured battle role | Public report in the current channel. |
| `/deepstate battle access` | Administrator | Privately shows the selected role. Omitting `role` does not clear it. |
| `/deepstate battle access role:@YourRole` | Administrator | Privately saves or replaces the one role allowed to request reports. |
| `/deepstate help` | Staff with Manage Server or Administrator, subject to Discord access | Private staff navigation. Administrator settings remain restricted. |

Authorized, valid report requests post publicly in the channel where the command is used. Anyone who can read that channel can read the report. Permission denials, invalid input, missing API-key replies, access settings, and help are private. A lookup failure after public acknowledgement also appears publicly.

Paste a link such as `https://app.warera.io/battle/<24-character-hex-id>` into the `battle` option, or use the raw 24-character hexadecimal ID. The bot validates the input before contacting War Era. It accepts HTTPS links on `app.warera.io` with the `/battle/<id>` path.

### Command permissions

Citizen reports use `/battle report`. Staff configuration uses `/deepstate`, with `/deepstate battle access` for the saved report role. Separate top-level commands let Discord permit Citizen reports without exposing staff configuration.

| Command | Discord default | Bot check |
| --- | --- | --- |
| `/deepstate` | Manage Server or Administrator | Text requires Manage Server or Administrator. Artwork, join roles, battle settings, feed administration, and unit registration require Administrator. |
| `/battle` | Administrator unless a command override allows a role (`default_member_permissions = "0"`) | Reports require the saved battle-access role or Administrator. |
| `/unit` | Administrator unless a command override allows a role (`default_member_permissions = "0"`) | Requires the configured officer role and exact officer channel. Administrator does not bypass these checks. |

Discord Integrations controls command availability. The saved battle-access role is a separate runtime check. Saving that role does not create an override, and an override does not update the saved role. Allow Citizen only on `/battle`, use the same role in `/deepstate battle access`, and keep `/deepstate` restricted to staff. Members also need channel access and Use Application Commands.

The help handler still has an entry path for battle-role-only members if `/deepstate` is mistakenly enabled for them. It can attempt to send an empty menu. Keep the Citizen override off `/deepstate`.

### Configure the API and access role

1. Add `WARERA_API_KEY` as a secret in the local shell or Northflank runtime variables, then restart the bot. The client uses `https://api2.warera.io/trpc/` with the `X-API-Key` header. No API base URL variable is provided.
2. In the existing Appwrite TablesDB database `deep-state`, create a private table with ID `battle-settings`. Add a single Varchar column `access_role_id` with size 20, Array disabled, and no default. It can be optional to support an empty setting. Keep public table permissions empty and use the existing server key with rows.read and rows.write.
3. In the configured server, run `/deepstate battle access role:@YourRole`. Choose a regular member role. `@everyone` and integration-managed roles are rejected. This setting authorizes existing role holders and does not assign the role to anyone.
4. Allow the selected role only on `/battle` in Discord Integrations and allow the report channel. Remove its `/deepstate` allow and any app-wide allow that exposes staff commands. Match the saved role and the Discord override. Test with a Citizen who has neither Manage Server nor Administrator.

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

Battle reports run on demand. The event feed polls separately in the background. A complete active report can make up to four War Era API calls for the battle, country names, live round, and scoring configuration. Ended reports use the first two. The bot still uses Northflank CPU, memory, and network for each request. Free-tier capacity depends on usage. This version has no battle-specific cooldown or daily quota. The artwork write limits apply only to artwork changes.

Each report has a shared 25-second deadline. HTTP requests have a 15-second timeout, and the scoring-configuration lookup has up to three seconds within that deadline. There are no automatic retries. Battle or country lookup failure produces a short retry message. A live-round failure retains the battle summary with an availability notice. Missing or inconsistent scoring data omits finish scenarios.

Known wording issue. The successful battle access save reply still says reports remain private. That sentence is stale. Authorized reports are public in the request channel. The settings reply itself is private. Correcting the confirmation text remains a code follow-up.

Fix implementation is in [registration](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/main.go), [help](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/command_help.go), and [commands](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/battle_commands.go), [access settings](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/battle_access.go), [trend history](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/battle_history.go), [round statistics](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/battle_round_report.go), [finish scenarios](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/battle_round_projection.go), and the [API client](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/warera_api.go).

## Military units and officer readiness

### Configure readiness access

Readiness uses WARERA_API_KEY and the shared Appwrite client. Set all four APPWRITE_* variables, including APPWRITE_BUCKET_ID. Keep the existing deep-state/feed-state table and required value column (Varchar 4096, Array off, no default), with the server key’s rows.read and rows.write scopes. An existing v1.5.1 setup needs no new table or column for unit registration. Automatic country-feed polling does not need to be enabled for readiness.

| New variable | Value |
| --- | --- |
| `DISCORD_UNIT_OFFICER_ROLE_ID` | The exact Discord officer role ID; required for readiness, including administrator requests. |
| `DISCORD_UNIT_CHANNEL_ID` | The exact channel ID where readiness requests are permitted. |

At startup, /unit is registered only when both new variables are non-empty and War Era and Appwrite clients are configured. Restart after changing these variables. The startup check does not validate that the supplied role/channel IDs exist, so verify them in the configured server. /deepstate unit settings commands are part of the staff command regardless of readiness configuration.

1. Give intended officers the role whose ID is in DISCORD_UNIT_OFFICER_ROLE_ID, and give them access to the configured channel and Use Application Commands.
2. In Server Settings > Integrations > Deep State, allow that role on /unit in the officer channel. Its default command permissions are zero, so officers need an override.
3. Keep /deepstate restricted to staff. Unit add/list/remove require Administrator; the officer role alone does not grant these commands or the staff help menu.
4. Check with an officer and an administrator. The bot requires the exact officer role and channel for both; Administrator does not bypass either check. The role grants access to every MU registered on this server.

Set the two IDs in the same terminal as the existing Discord, Appwrite, and War Era variables before starting the bot. In Northflank, use the same names as runtime variables.

**Ubuntu Bash**

```bash
read -rp 'Officer role ID: ' DISCORD_UNIT_OFFICER_ROLE_ID
read -rp 'Officer channel ID: ' DISCORD_UNIT_CHANNEL_ID
export DISCORD_UNIT_OFFICER_ROLE_ID DISCORD_UNIT_CHANNEL_ID
```

**Windows PowerShell**

```powershell
$env:DISCORD_UNIT_OFFICER_ROLE_ID = Read-Host 'Officer role ID'
$env:DISCORD_UNIT_CHANNEL_ID = Read-Host 'Officer channel ID'
```

Then use the normal local launch instructions above. These settings are separate from the saved battle-access role and automatic starter roles.

### Manage the MU registry

All three commands require **Administrator** and reply privately. Open `/deepstate help` and choose **Military units** to browse them. Square brackets below mark optional inputs; do not type the brackets.

| Command | Result |
| --- | --- |
| `/deepstate unit add mu_id:<24-character-mu-id>` | Verify a War Era MU and save its ID and current name. |
| `/deepstate unit list [page:<number>]` | Show ten saved units per page; page defaults to 1. |
| `/deepstate unit remove unit:<saved-name-or-id>` | Remove the saved registration by ID or unique full name. |

Add takes a raw 24-character hexadecimal MU ID, not a profile URL. The bot trims and lowercases the ID, calls mu.getById, and verifies the returned ID, name, and roster before saving. Duplicate IDs remain unchanged; different MUs can share a name. Remove matches an ID first, then a case-insensitive full saved name. If that name is ambiguous, use the ID from the list. List and remove use Appwrite only; add also requires War Era.

Each server stores its MU list as JSON objects with id and name in value, in the row calculated by feedRowID("settings", guildID, "units"). The row ID is a stable 32-character hash; it is not the plain server ID. A missing row means an empty registry, and the first successful add creates it. The serialized list must fit within 4096 bytes, so capacity depends on names and IDs. Keep expires_at empty on this settings row so delivery cleanup leaves it in place.

Changes affect the bot’s registry only; they do not change War Era membership or delete an MU in the game. Saved names are captured at registration and are not refreshed by readiness reports. To update a renamed MU, remove and re-add its ID. Reports recheck registration even when a cached snapshot exists, so removing an MU prevents new reports for it; an already-running request can finish. Registry edits have a 30-second deadline and no artwork cooldown or six-change daily limit. The edit lock protects one bot process, not competing replicas.

### Request and read a report

```text
/unit readiness unit:<registered-MU>
/unit readiness unit:<registered-MU> page:2
/unit readiness unit:<registered-MU> page:1 build:True
```

Run /unit readiness in the configured officer channel. Choose a registered MU from the unit suggestions; page defaults to 1 and shows eight members. Autocomplete matches a name or ID substring without case sensitivity and returns up to 25 choices. Its lookup deadline is 1.2 seconds. Empty suggestions can mean no access, no matches, an empty registry, or a storage failure. A manually supplied value must still match a registered MU ID.

Reports and access errors are private to the requester. The header shows checked profiles over the full roster, when that roster was fetched, full-roster pill-status counts, and the selected page. The bot preserves the roster’s API order. A failed profile lookup leaves the member in the roster as Unknown, using their ID if no name was obtained. Names are escaped and replies suppress mentions.

| Pill status | Meaning |
| --- | --- |
| **Pill buff** | API reports the cocain buff with a future end time and no conflicting or incomplete opposite phase. |
| **Pill debuff** | API reports the cocain debuff with a future end time and no conflicting or incomplete opposite phase. |
| **No effect reported** | The profile omits buffs or returns null. This does not confirm that the player is pill-free. |
| **Unknown** | Profile unavailable, malformed or expired effect data, both phases active, or insufficient phase timestamps. An empty buffs object also stays Unknown. |

Active pill phases include a relative expiry time in Discord. Classification uses the rendering time even for cached profiles, so an effect that has expired is no longer labeled active. It can become Unknown until the next fresh lookup; the bot does not predict the next phase. Pill counts and HP are observations, not an online-player count or a guarantee of combat readiness.

The regular view, with build omitted or false, shows pill status and current HP from skills.health.currentBarValue. Valid zero is displayed as 0 HP. Values are rounded to one decimal, with .0 omitted; missing, malformed, or negative health appears as HP unknown. HP is a fetched reading; the bot does not estimate regeneration or a maximum.

### Interpret the build view

Set build:True to replace the HP column with Combat, Economy, and Other skill-point totals while keeping pill status and expiry. This is a point-allocation summary, not a weapon, equipment, damage, or recommended-build report. The gear option and equipment view are absent in v1.6.

| Group | Skill names |
| --- | --- |
| Combat | health, hunger, attack, precision, criticalChance, criticalDamages, armor, dodge |
| Economy | energy, companies, production, management, leadership, entrepreneurship |
| Other | All remaining skills with a decodable level. |

For each decodable skill level L, points are reconstructed as L × (L + 1) / 2. The bot displays the split only when at least one level was reported, all decoded levels are non-negative, and the combined total exactly matches leveling.spentSkillPoints. Missing totals, inconsistent data, or an unavailable skills sheet show Skill split unavailable. Unrecognized skills with levels contribute to Other.

### Caching and API use

Roster and lightweight profile snapshots are cached in memory per MU for two minutes, shared by officers and pages in that process. Same-MU requests share one fetch; other MUs have separate entries. HP/build skill sheets are fetched only for the selected page, then shared by HP and build views until the parent snapshot is refreshed. Pages fetched at different times can contain different observation times; the header timestamp identifies the roster fetch, not each HP reading.

A fresh snapshot attempts one mu.getById request and one user.getUserLite request per roster member. A first skills lookup for a page attempts user.getUserSkills for up to eight members. Each stage uses at most four workers. Cached partial profile results and unavailable skill readings can remain until snapshot refresh; re-running immediately does not force a refresh. A restart clears readiness caches but preserves the Appwrite registry. Cache entries have no explicit eviction on MU removal.

The complete readiness operation has a 45-second context deadline. Skills requests for one page share up to ten seconds within that deadline; shared War Era HTTP requests have a 15-second timeout. Lookups run on demand, with no dedicated readiness cooldown, daily quota, or background readiness polling. Large rosters, partial API failures, and concurrent requests for different MUs still consume API capacity. A failed MU-roster lookup fails the report; individual profile/skills failures retain unavailable entries.

### Unit troubleshooting

| Symptom | Check |
| --- | --- |
| /unit is missing | Confirm both unit variables, WARERA_API_KEY, and all APPWRITE_* values at startup. Check the guild ID and Could not register /unit in logs; registration errors do not stop the bot. Restart after correcting runtime configuration. Removing configuration does not delete an older Discord command; a stale visible command can still fail access checks. |
| No access or empty suggestions | Confirm the requester actually holds the configured role, uses the exact configured channel, and has Discord permission to use /unit. Administrator alone is insufficient. Check /deepstate unit list as an administrator and look for Could not load unit suggestions in logs. |
| Registration or report fails | For Unit settings command failed, check feed-state/value, JSON content, row scopes, and the 4096-byte list limit. Add also needs a valid MU ID and War Era access. For Unit readiness failed, check the MU roster and API response. Invalid roster pages return the valid page range. |
| HP or skill split is unavailable | Look for Unit readiness skills lookup failed on page N. Confirm user.getUserSkills access, response fields, and deadlines. Profile success does not guarantee a skills reading. Unknown pill effects can be valid incomplete/expired snapshots; they do not prove that a player is inactive. |

### Verify v1.6 behavior

1. As an administrator, add a known MU, list it, try its duplicate ID, and check that registration persists after restarting. Use a second test MU to check remove-by-ID and name ambiguity where applicable.
2. As an officer, select that MU and request page 1, another valid page, an invalid page, and build:True. Compare pill expiry, HP, and the skill split with API data; accept Unknown or unavailable values when source data cannot support a result.
3. Check denial in another channel, for a member without the officer role, and for an administrator lacking that role. Confirm reports remain private and ordinary officers cannot manage the registry.
4. Repeat within two minutes to check snapshot reuse, then after refresh or restart. Confirm the unit settings row has no expires_at. Verify welcomes, departures, artwork, starter roles, battle reports, and the country feed still work.

Run `go test ./...` with `WARERA_API_KEY` unset for the repository checks that skip the optional live event test. The manual checks above cover unit permissions, roster data, and cache behavior; the existing `TestKenyaEventsLive` does not test MU readiness.

Source: [MU registry](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/unit_registry.go), [readiness and cache](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/unit_readiness.go), [War Era MU/profile/skills decoding](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/warera_unit.go), and [startup registration](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/main.go).

## War Era country-event feed

### Enable the feed

Set DISCORD_FEED_CHANNEL_ID to a text channel in the configured server. The feed starts only when that value is non-empty and both WARERA_API_KEY and the shared Appwrite client are configured. Keep all four APPWRITE_* variables set, including the bucket ID. Leave the feed channel unset or empty to disable automatic feed polling. Feed administration commands still require War Era and Appwrite, even for list.

In Appwrite TablesDB database `deep-state`, create a private table with ID `feed-state`. Keep the required string column `value` (Varchar, size 4096), with Array disabled and no default. Add `expires_at` as an **optional Datetime** column, with Array disabled and no default. It must be optional so settings, checkpoints, and legacy deliveries can omit it. A key index on `expires_at` is recommended for the cleanup filter. Keep public table permissions empty. The server key needs rows.read and rows.write in addition to the existing artwork scopes. The bot creates its rows automatically.

One settings row stores the tracked-country ID list as JSON text. A separate permanent settings row stores registered MU objects with id and name. Country checkpoint rows store the last handled event ID. Delivery rows store Discord message IDs for recorded posts. Row IDs are stable 32-character hashes derived from the record kind, Discord server ID, and country or event ID. Keep this table when restarting or replacing a container. See the retention section before migrating or deleting old rows.

Give the bot **View Channel** and **Send Messages** in the feed channel. Feed posts are text messages. PNG/GIF welcome permissions continue to apply to the welcome channel. Members can read the feed without permission to run staff commands.

### Manage tracked countries

These commands require **Administrator** and reply privately. `/deepstate help` includes a **War Era feed** category for administrators.

| Command | Purpose |
| --- | --- |
| `/deepstate feed list` | Show tracked country names, falling back to IDs if names are unavailable. |
| `/deepstate feed add country:Kenya` | Track a country using its full name, code, or War Era ID. |
| `/deepstate feed remove country:Kenya` | Stop checking that country. Its saved checkpoint remains. |

A server with no saved country-list row tracks Kenya by default. A saved empty list stays empty, so removing every country pauses country polling rather than restoring Kenya. Add and remove accept a full country name or code without case sensitivity, or an exact War Era ID. There is no partial-name search. The bot can remove a saved ID even if it has disappeared from the country directory, provided the directory request succeeds.

Settings are read from Appwrite at the start of every cycle. Successful edits need no restart and take effect when the next cycle reads them. A cycle already in progress can finish using its previous country list. Duplicate adds and removal of an untracked country leave the saved list unchanged. The JSON list must fit within 4096 bytes. The normal artwork cooldown and six-change limit do not apply to feed settings.

The feed calls War Era’s country-filtered event endpoint for every tracked country. It includes events associated with that country on either side, as supplied by the API. It does not fetch an unfiltered worldwide stream. A shared event returned for several tracked countries normally produces one post per Discord server.

### Polling and checkpoints

The bot checks immediately at startup, then uses warEraFeedInterval = 20 * time.Minute. This is a code constant, with no poll-interval environment variable. The temporary 30-second test interval is not the normal setting. Countries are processed sequentially with a three-minute deadline per country. Loading the tracked-country list has a 15-second deadline. Long or failed requests can delay when a post appears.

On the first successful check for a country without a checkpoint, the newest available event becomes its baseline and older events are not posted. If the API returns no events, the bot has no baseline to save yet. A country added for the first time starts this way on its next check. An event that already existed when the baseline was captured will not be replayed.

A restart resumes from saved checkpoints instead of starting over. Events newer than a saved checkpoint can be delivered after a restart. Removing a country retains its checkpoint. Adding it again resumes from that checkpoint and can include events from the time it was untracked, within the pagination limit.

For each country, the bot reads newest events back to its checkpoint in pages of up to 50, with at most 10 pages. It then posts the new events oldest first for that country. Events across different countries are not globally sorted by time. If the checkpoint cannot be found, or a cursor repeats, the bot logs an error, retains the old checkpoint, and posts no partial batch for that country.

After Discord accepts each event post, the bot saves its message ID against the server and event ID. It advances the country checkpoint only after every event in that batch has a delivery record. This prevents normal retries and overlapping country feeds from reposting recorded events. A stop or save failure after Discord accepts a post but before its delivery record is saved can still cause a duplicate. Run one feed-enabled process per server.

### Readable event messages

Each post contains a readable title, the event’s creation time in the reader’s Discord time zone, and a Tracked line. When a detailed title cannot be built, the bot uses a generic event label and lists known involved countries. Discord mentions are suppressed.

| Event type | Title example or behavior |
| --- | --- |
| `countryMoneyTransfer` | Denmark transferred 2,000 to Nigeria |
| `allianceMemberJoined` | Country joined Alliance |
| `allianceMemberLeft` | Country left Alliance; partial details use Country left an alliance or A member left Alliance |
| `defensivePactFormed` | Country A and Country B formed a defensive pact |
| `defensivePactBroken` | Defensive pact between Country A and Country B ended |
| `peaceMade` | Country A and Country B made peace |
| `regionLiberated` | Region liberated in a conflict involving Country A and Country B |
| `warDeclared` | Country A declared war on Country B |
| `battleOpened / battleEnded` | Battle started or ended with the two countries |
| `regionTransfer` | Country A transferred territory to Country B |
| `Unknown or unresolved payload` | Generic event label, known involved countries, and tracked countries |

Money transfers prefer `amount`, accept `money` as a fallback, preserve fractions and zero, and use comma-separated thousands without inventing a currency unit. When both endpoints are known but the amount is absent, the title says “Country A transferred money to Country B.” If endpoint details are missing, exactly two distinct, known associated countries can produce “Treasury transfer between Country A and Country B,” without assuming direction or amount.

Pact, peace, liberation, and pair-based transfer messages require exactly two distinct country IDs whose names both resolve. Otherwise the generic fallback remains. Pair order does not identify an initiator. Liberation messages do not infer the region or liberating side, and battle-ended messages do not infer a winner.

Country names are fetched when the first event needs them and cached for the lifetime of that feed process. Restart to refresh that cache after country-name changes. Unsupported payloads do not infer amounts, winners, alliance details, or region names. New delivery rows use the retention policy below; existing rows without an expiry remain until deliberately migrated.

### Seven-day delivery retention

New delivery records receive expires_at seven days after the bot records the Discord post, using a UTC RFC3339 timestamp. The expiry is based on delivery time, not the event’s creation time. Country settings, the MU registry, and checkpoints are saved without an expiry. Cleanup deletes Appwrite delivery rows only; messages already sent to Discord stay in their channels.

Cleanup becomes eligible after the first startup polling cycle. After a successful cleanup, the same process waits at least 24 hours before trying again. Each run has a one-minute deadline and requests at most 100 expired rows, then deletes them sequentially. A successful run stops after that one batch, even when more expired rows remain. A restart makes cleanup eligible again. This is a bot task, not an Appwrite automatic TTL policy or a midnight schedule.

A failed run logs the number already deleted and can retry on the next polling cycle. A successful zero-row run also starts the 24-hour wait and produces no success log. The query uses expires_at <= the cleanup time; the code also skips returned rows with no ID, no expiry, or a future expiry. Cleanup is attempted while the feed loop runs, even if a country poll fails or the tracked list is empty. Disabling the feed stops its cleanup task.

Seven days is the eligibility age, not a strict maximum storage age. Daily scheduling, downtime, failures, and the 100-row batch limit can leave expired rows longer; sustained expiry above 100 rows per day can grow a backlog. This reduces retained Appwrite database rows, not Discord history or a measured amount of Go process memory.

Keeping checkpoints prevents ordinary restart replay of older events after their delivery rows expire. Once a delivery row is deleted, however, it no longer protects that event if a lagging or re-added country encounters it again. Retain checkpoints and one feed-enabled process per server. A failed delivery save after Discord accepts a post can still cause a duplicate.

### Update an existing feed-state table

1. Keep the `value` column and existing state rows. Add optional Datetime `expires_at`, Array off, no default; wait for the column to become available. Add a key index on it for efficient expiry filtering.
2. Keep the server key’s `rows.read` and `rows.write` scopes, plus existing artwork scopes. The bot uses the same key to list and delete expired rows. Do not add public table permissions.
3. Confirm new delivery rows contain a UTC `expires_at` about seven days after recording, while country settings and checkpoints leave it empty.
4. Check cleanup logs and verify that Discord messages and current settings/checkpoints remain. No slash command, extra environment variable, or external scheduler is needed.

Existing delivery rows without expires_at are not backfilled by this update and are not selected for automatic cleanup. Do not clear feed-state or delete rows just because their IDs are hashes. Identify record types using the source’s feedRowID(kind, guildID, id) calculation and cross-check value: settings hold a JSON country-ID list or registered MU objects, checkpoints hold War Era event IDs, and deliveries hold Discord message IDs. Before any manual migration, back up the table. For confirmed legacy deliveries, assigning expires_at as the row’s original delivery time plus seven days lets normal cleanup handle them. Leave expires_at empty on settings and checkpoints; do not remove unclassified rows.

For schema and indexing guidance, see [Appwrite TablesDB columns and indexes](https://appwrite.io/docs/products/databases/tablesdb/tables).

### API use and recovery

The feed reads `event.getEventsPaginated` on the existing War Era API, using `countryId`, `limit: 50`, and an optional cursor. It resolves names through `country.getAllCountries`. Secrets and API endpoints are shared with the existing client.

Unlike on-demand battle reports, the event feed makes background API and Appwrite requests. A normal cycle reads settings and checks each tracked country, using extra API pages when catching up. It reads a delivery row for each candidate event and writes delivery and checkpoint rows as needed. More tracked countries and a shorter interval increase network, CPU, and storage use. Errors are logged and a later scheduled cycle tries again. There is no separate rapid-retry loop or feed-specific posting quota.

If sending a post or recording its delivery fails, the country checkpoint does not advance. A missing `feed-state` table is an error, rather than an empty country list. An unreadable settings row skips the cycle. Removing or clearing state rows can change replay behavior, so preserve settings and checkpoints and use the delivery-retention policy for cleanup.

If a checkpoint is no longer reachable within 10 pages, resolve the backlog or deliberately re-baseline that country with an understood loss of historical replay. The bot has no reset or backfill slash command. Long downtime can therefore require operator intervention. Delivery records are shared by server, not channel. Changing the destination does not by itself replay events already behind the saved checkpoints. Delivery records apply across channels while retained.

Source files include [feed commands](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/feed_commands.go), [polling and saved state](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/warera_feed.go), [event retrieval and formatting](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/warera_events.go), and [startup wiring](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/a9cd375ebcb5a11f12bdc598021d8e330fe44af3/main.go).

## Container configuration and checks

The [Dockerfile](Dockerfile) builds with Go 1.27.3 and runs as `65532:65532` in `/app` on Debian Bookworm slim. The image bundles `welcome.png` and `departure.gif`. `/app` is writable for local template saves. Appwrite holds the saved role settings and feed state. Use runtime secrets for both API keys and the bot token.

For readiness, also set both DISCORD_UNIT_* IDs, configure the officer override on /unit, and register the intended MUs.

Run the image checks from the repository root in Ubuntu Bash or Windows PowerShell with Linux containers.

```sh
docker build -t deep-state:v1.6 .
docker run --rm --entrypoint test deep-state:v1.6 -r /app/welcome.png
docker run --rm --entrypoint test deep-state:v1.6 -r /app/departure.gif
docker run --rm --entrypoint test deep-state:v1.6 -w /app
```

1. Keep the existing Discord, War Era, and Appwrite variables. Keep DISCORD_FEED_CHANNEL_ID and deep-state/feed-state. Confirm the required value column and add optional Datetime expires_at with no default; preserve existing settings and checkpoints. Confirm rows.read and rows.write, along with the existing artwork scopes. Back up custom message templates.
2. Build from the intended source revision and use one feed-enabled process for the server. Keep warEraFeedInterval at 20 minutes. The bot must have View Channel and Send Messages in the feed channel. Ensure members intended to read the feed can access it.
3. Use /deepstate feed list as an administrator, then add or remove countries as needed. Check for War Era feed baseline saved for a new country. Observe a later new event and compare its title, amount where present, creation time, and tracked-country labels with the game feed.
4. Check new delivery expiry values and cleanup logs. Restart the bot and confirm tracked countries persist and already recorded events are not normally reposted. Test access with a non-admin account. Verify /battle report, welcomes, departures, Get Verified, join roles, text editing, and artwork still work.

Run `go test ./...` with `WARERA_API_KEY` unset for checks that skip the live event test. With the key set, `TestKenyaEventsLive` makes real War Era requests. Use `go test -run TestKenyaEventsLive -v` for its event and baseline checks and formatted preview. It does not send Discord messages or write Appwrite feed state.

For a quick local feed test, `warEraFeedInterval` can temporarily use 30 seconds. Restore `20 * time.Minute` before building the normal image. Changing the interval requires a rebuild or a new `go run .`. It cannot be changed through environment variables or a slash command.

If `/battle` or the feed commands are missing, inspect `Could not register /battle`, `Could not register /deepstate`, and (when readiness is configured) `Could not register /unit` logs and the configured server ID. The process continues after registration errors. If the feed is silent, check `DISCORD_FEED_CHANNEL_ID`, both API configurations, `feed-state`, tracked countries, channel permissions, and baseline logs. A first baseline produces no historical posts. For errors, inspect `Could not load tracked countries` or `War Era feed poll failed`.

For cleanup failures, inspect `War Era feed cleanup failed after deleting N rows`. Confirm `expires_at` exists, is optional Datetime with no default, and the API key can list and delete rows. Successful non-empty cleanup logs `War Era feed cleanup deleted N expired delivery rows`. A silent success can mean no expired rows. A large table can include permanent settings/checkpoints, legacy rows without expiry, and expired rows awaiting later batches; do not bulk-delete it.

Keep custom `messages-{guildID}.json` files backed up or use durable storage for them. An image replacement does not preserve an unmounted container file. Retain the Appwrite tables, especially `feed-state`, when changing images. A restart clears battle trend baselines and the feed’s country-name cache, while recorded feed checkpoints and deliveries remain in Appwrite.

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

- [Discord application command permissions](https://docs.discord.com/developers/interactions/application-commands#permissions)
