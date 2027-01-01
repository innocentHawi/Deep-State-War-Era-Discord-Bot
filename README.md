# Deep State

Deep State is a Go Discord bot for the Kenyan War Era community. It welcomes members with artwork, posts departure notices, assigns starter roles, provides battle reports, publishes an automatic country-event feed, provides private military-unit readiness reports, and manages reception verification and admission.

**Version 1.7.1 documentation · 1 January 2027.** Based on [`dev/v1.7.1` at `b72165b`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/b72165bba83ceef256418d2568311744c470acad). Adds optional in-game donation ownership verification and opening announcements for bot-created embassies. Existing reception, citizen, embassy, battle, feed and readiness documentation is retained.

## v1.7.1: donation verification and embassy announcements

This update adds an optional second ownership-verification method and an opening announcement for embassies created by Deep State. Existing staff commands, citizen approval rules and embassy reapplication checks remain in place. Verification proves account ownership; it does not replace citizenship or government eligibility checks.

### Choose an ownership-verification method

After submitting a profile or selecting a player, applicants see **Rename a company** and **Donate to my country** when donation verification is enabled. If it is disabled or its setting is absent, the existing company-selection and rename flow opens directly. Returning applicants with a saved verified link reuse it without either challenge.

For donation verification:

1. Select **Donate to my country**. Wait for Deep State to display the saved challenge before donating.
2. Donate the exact displayed amount, randomly chosen from **1.01 to 1.99 in-game money**, from the selected player to the named country's treasury using the game's country donation option. The destination is the player's current country when the challenge is issued; it is not always Kenya. This uses War Era currency, not a real-money payment.
3. Make the donation once, then click **Verify donation** before the displayed 30-minute deadline. A method-selection token also expires after 30 minutes.
4. If the transaction is not visible yet, retry **Verify donation** while the challenge remains valid. Do not donate again just because a check or save failed. If the challenge expired after donating, contact staff before starting another donation.

Only a transaction with the matching player (`buyerId`), country (`sellerCountryId`), exact amount and `donation` type qualifies. It must have a transaction ID, no individual seller or item code, and a creation time strictly after issuance and no later than expiry. The bot must find and confirm a new proof before the challenge expires. Older donations, rounded amounts and transfers to other recipients do not qualify. Citizenship must still match the challenge country when a new proof is checked.

The API lookup uses `transaction.getPaginatedTransactions`, filtered by player and donation type, with up to three pages of 100 entries. Missing transaction lists, repeated cursors, API failures or an exhausted page bound produce an error rather than assumed verification. Ask staff before another donation when the bot cannot finish checking.

Applicants without a company can use this method when enabled. If neither method can be completed, staff review is required; admission commands still require an independently saved verified account link.

### Saved donation challenges and retries

Before requesting a donation, Deep State checks for an established player link, resolves the country and saves the challenge. An active challenge for the same applicant/player/country is reused. Another applicant cannot take over an active challenge or successful proof. A country change can require a replacement challenge; if a donation has already been made, ask staff before paying another amount.

Successful verification claims the transaction before saving challenge progress and the account link. Identical retries may reuse that claim; a different challenge, applicant or server cannot reuse it within the same Appwrite database. Once successful proof is saved on the challenge, account linking can resume after a storage failure without a new donation, even after the original deadline. If the proof claim succeeded but the challenge-progress save failed, retry promptly; after expiry, staff review can be necessary. Do not assume a failed response means the donation or proof claim was undone.

The existing verified link is then reused on later visits. Citizen approval still fetches current Kenyan citizenship; automatic embassy admission and reapplication still require the appropriate fresh government check.

### Opening announcements for new embassies

Deep State reserves announcement state when creating a new embassy. After embassy access, Diplomat assignment, Unverified removal and admission completion have been saved, it posts an opening embed in that embassy with an `@everyone` mention. The bot needs effective Embed Links, Send Messages and Mention Everyone permissions for the intended result. The mention targets the embassy channel; it does not grant visibility to other server members. The admitted member is shown in the embed; only the `@everyone` mention type is enabled for parsing.

Existing manually registered embassies stay quiet. Reused channels without the bot-created flag do not gain a retroactive opening announcement. Register channels whose history should be retained before applicants verify, so admission uses the saved channel. Registration preserves any existing announcement state rather than resetting it.

The opening belongs to the embassy, not to each delegate. A confirmed `sent` announcement is not repeated on later admissions or restarts. The bot saves `sending` before contacting Discord and saves `sent` plus the message ID after a confirmed response. A stored `sending` or unexpected state requires staff review; it is not automatically resent. A timeout, crash or lost receipt can mean a post exists, or that nothing was delivered. Check the channel and any logged message ID before a manual resend.

An announcement failure does not reverse completed admission. The command may report admission success while the application log says the creation announcement needs attention. An error before send intent is saved can leave `pending` for a later admission retry; it is not a background retry task. Once send intent is saved, uncertain delivery is deliberately not retried automatically.

### Settings and Appwrite changes for v1.7.1

Add these fields inside the existing JSON `value` in **`settings-<guildID>`**, in `deep-state/reception-state`. They are configuration keys, not new table columns or environment variables.

| JSON field | Behavior |
| --- | --- |
| `donation_verification_enabled` | Boolean. Set `true` to offer **Donate to my country**. Missing or `false` keeps company verification. Turning it off also blocks completion of donation challenges, so review outstanding applicants before disabling it. |
| `embassy_announcement_text` | Optional string. Supports `{country}` and `{member}`. Blank uses the built-in opening text. The rendered description must be no more than 3,500 bytes. The `@everyone` message is added separately by the bot. |

Example additional keys to merge into the existing settings JSON:

```json
"donation_verification_enabled": true,
"embassy_announcement_text": "**{country} embassy is now open.**\nWelcome, {member}.\nThis channel connects Kenya’s representatives and the {country} delegation."
```

Preserve every existing required setting. Reception operations reload settings; no restart is needed for these JSON changes. No new table, column, environment variable or API-key scope is introduced. Keep the existing `rows.read`/`rows.write` scopes and both `account-links` unique indexes: `(guild_id, discord_id)` and `(guild_id, player_id)`. The new pre-donation lookup filters account links by guild and player; ensure the latter composite index is available.

New records use the existing `reception-state.value` JSON column: `feedRowID("donation-challenge", guildID, playerID)` for the latest challenge and `feedRowID("donation-proof", "global", transactionID)` for a claimed proof. The country embassy mapping also stores `created_by_bot`, `announcement_state` and `announcement_id`. These are JSON members, not additional columns. The existing 4096-byte writer limit still applies. Expiry is checked by application logic, not an automatic table TTL. Do not feed-cleanup these records or delete proof claims as a routine retry fix.

### Validation and acceptance checks

Reviewed source: `dev/v1.7.1` at `b72165bba83ceef256418d2568311744c470acad`, including the donation matcher, pagination and proof-claim tests, plus announcement save-before-send, restart and uncertain-delivery tests. These tests were reviewed but not executed during this documentation update. Their presence is not a recorded passing run or evidence of live Discord behavior. Earlier v1.7 validation notes remain scoped to those earlier features.

For a compatible Go checkout, run the automated checks with the live API key unset:

```bash
env -u WARERA_API_KEY go test -run '^(TestDonation|TestEmbassyAnnouncement)' -count=1 -v .
env -u WARERA_API_KEY go test ./...
env -u WARERA_API_KEY go vet ./...
```

Separately confirm the configured server's method picker, exact country donation, delayed transaction retry, expired-challenge help and reuse of an established link. Check that a new embassy announces only after admission, an existing registered embassy remains quiet, and ordinary retries do not repeat the opening. Record actual results without inferring deployment status.

Source: [v1.7.1 commit](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/b72165bba83ceef256418d2568311744c470acad).


## Previous update: v1.6

- Administrators register, list, and remove MUs with `/deepstate unit` commands; the staff help menu adds **Military units**.
- Officers use `/unit readiness` in one configured channel, with MU autocomplete and eight-member roster pages.
- The default view shows pill status, active-phase expiry, and current HP. `build:True` shows Combat, Economy, and Other skill-point totals instead of HP.
- Readiness uses a shared two-minute cache per MU and page-local skills readings. Reports stay private.
- Add `DISCORD_UNIT_OFFICER_ROLE_ID` and `DISCORD_UNIT_CHANNEL_ID`; the registry uses the existing Appwrite `feed-state` table without a new schema change.
- The equipment/gear view has been removed. Existing country-feed and battle-report features remain available.

## Reception, verification and admission (v1.7)

Deep State now manages its own Reception tickets and account verification. Ownership verification, government eligibility and Discord admission are separate steps. A verified account does not automatically mean that citizen roles or embassy access have been granted.

### Staff command reference

| Command | Access and purpose |
| --- | --- |
| `/deepstate reception panel` | Administrator. Publishes the **Open ticket** panel in the configured Reception channel. Repeating the command publishes another panel. |
| `/deepstate embassy register country:… channel:…` | Administrator. Registers an existing private embassy text channel. Country accepts a full name or code, case-insensitively, or its exact War Era ID. Registration saves the mapping without changing channel permissions. |
| `/deepstate embassy admit member:…` | Administrator or a configured reception staff role. Explicitly approves a verified foreign applicant for their current country's embassy; government office is not required for this manual approval. |
| `/deepstate embassy revoke member:…` | Administrator or reception staff. Requests confirmation before revoking the member's saved individual embassy access and saved Diplomat role. |
| `/deepstate citizen admit member:…` | Administrator or reception staff. Requires a saved ownership-verified account link and a fresh API check confirming current Kenyan citizenship. |

These commands reply privately. Command visibility in Discord is not authorization: runtime checks still apply. Give intended reception staff access to `/deepstate` in Discord Integrations; existing administrator-only media, role, feed and unit settings remain protected. `staff_role_ids` authorizes reception actions; `embassy_staff_role_ids` grants default embassy channel access and does not independently authorize staff commands.

### Private numbered tickets

Applicants click **Open ticket** in Reception. Deep State reserves a persistent per-server, per-applicant record before creating a private channel named `ticket-0001`, `ticket-0002`, and so on. The counter is server-specific and numbering can contain gaps after interrupted operations. The applicant, configured reception staff and the bot receive channel access; Discord administrators retain their normal access.

A repeated click returns the existing ticket. It does not reopen a closed ticket or override a pending staff action. Staff alone can use **Close**, **Reopen** and **Delete**. Close denies the applicant access while keeping the channel for staff. Reopen restores applicant access. Delete is available after closing and requires **Confirm deletion**; it permanently removes the channel and its messages. This feature does not create a transcript archive.

Ticket state, number, channel ID, control-message ID, actor and verification/admission summaries are saved in Appwrite. Close/reopen/delete intent is saved before Discord changes, so an interrupted operation can remain `closing`, `reopening` or `deleting`. Retry the matching staff action after fixing the error. Channel topic markers support recovery after a channel was created but its ID was not saved. An uncertain creation that cannot be recovered requires staff review rather than blindly creating another channel. Do not remove recovery markers during an unresolved operation.

Completed deletion permits a fresh numbered ticket. Verified account links and member admission records are stored separately and survive ticket deletion.

### Applicant verification

1. Open a ticket and click **Link War Era account** in your own current open ticket.
2. Enter your War Era username or `https://app.warera.io/user/<player-id>` profile link. A raw 24-character hexadecimal player ID is also accepted. When searching by username, choose the correct player; entries include player IDs to distinguish similar names.
3. When the method picker is shown, choose **Rename a company** to follow this company path, or **Donate to my country** as described in the v1.7.1 section. Choose a company you own. Use **Next company page** if needed. Deep State checks the company's current owner and issues a temporary `DS-…` name.
4. Rename the selected company to exactly that name, then press **Verify** before the displayed deadline. Selections and challenges expire after 30 minutes; expired or replaced controls require starting again from **Link War Era account**.
5. Deep State rechecks company ownership and the exact company name, refreshes the player profile, and saves the verified account link. After success, restore the company's original name.

If no owned company is found, start again from **Link War Era account** to choose donation verification when enabled, or ask staff for help. A submitted profile alone is not completed ownership verification. The staff admission commands do not bypass the requirement for a saved verified ownership link. Link conflicts are referred to staff instead of overwriting an existing account association. Account links are server-specific; the table's unique indexes enforce one Discord member and one War Era player per link within that server.

Returning applicants reuse the saved verified link instead of repeating the company challenge. Deep State loads their current player profile and checks current citizenship and government eligibility again. The link's saved username/country fields are historical snapshots; current admission uses the freshly fetched profile.

### Government eligibility and embassy admission

Automatic foreign embassy admission recognizes presidents, vice presidents, ministers, advisors and congress members. Custom office titles are shown alongside the recognized office. The API must return a matching country and complete appointed-official and congress rosters; missing or failed checks stay pending. No office found produces staff review rather than automatic admission. Kenyan players follow staff citizen approval and do not need foreign government office.

An eligible foreign applicant uses the registered embassy for their current country, or Deep State creates one automatically in `embassy_category_id`. New channels use a country flag and styled country name. They deny `@everyone` visibility and allow the bot plus configured `embassy_staff_role_ids`. The existing shared `diplomat_role_id` is assigned; the bot does not create a new shared Diplomat role or a country guest role.

Delegates receive individual **View Channel**, **Send Messages** and **Read Message History** access to their country's channel. Shared Diplomat and Unverified roles must not explicitly allow embassy visibility. Existing embassy-specific guest roles and unrelated overrides are permitted and are preserved. Registering a channel validates that it is a text channel in the configured server/category with an explicit `@everyone` visibility deny. Staff remain responsible for reviewing effective access, especially administrator permissions.

Admission saves its intended channel and role, grants individual channel access and saves progress, assigns Diplomat and saves progress, then removes Unverified. Only after these steps succeed is admission saved as `admitted`. Failures can leave some permissions applied; a pending result must not be described as completed or rolled back. Automatic applicants can submit the linked account form again; staff-approved attempts can retry `/deepstate embassy admit member:…`.

### Revocation, reapplication and staff recovery

Revocation confirmation includes the admission revision. A changed admission invalidates an old confirmation; run the revoke command again. Confirmed revocation first saves `revoking`, then explicitly denies the member's embassy participation permissions, saves progress, removes the saved Diplomat role, and saves `revoked` with the latest revocation snapshot. It preserves unrelated permission bits and does not delete the embassy, remove its guest roles, erase the account link or reassign Unverified. Discord Administrator permission can still override channel denies.

If any step fails, retry `/deepstate embassy revoke member:…` and confirm again. A stored `revoking` state blocks automatic and manual re-admission until revocation finishes, including when Discord changes succeeded but the final save did not. Do not clear the state to bypass this safeguard.

After completed revocation, the applicant opens or reuses an open ticket and submits **Link War Era account** again. Deep State restores the verified link, refreshes current citizenship and checks government office. A fresh positive foreign eligibility result, no older than two minutes and with resolved country and office details, permits automatic reapplication to the same country or the applicant's new current country. Freshness is checked again before granting. Stale, future-dated, incomplete, pending or ineligible results do not authorize automatic reapplication. The latest completed revocation is retained; a fresh automatic application does not inherit an earlier staff-approval label.

A member whose saved admission is still active in a different country must have that admission revoked before admission to another embassy. Manual staff approval may admit a verified foreign applicant without office, but still refreshes citizenship and resolves the current country. Saved server/member/player mismatches and changed admission role/channel identities require staff review.

### Kenyan citizen approval and welcome delivery

Reception staff run `/deepstate citizen admit member:…` after ownership verification. Every attempt checks the saved link, fetches the matching current player profile, requires current Kenyan in-game citizenship and confirms a human member of this Discord server. Government office is not required. An existing embassy admission must be resolved to `revoked` first.

Deep State validates the configured citizen role bundle, Unverified role, bot hierarchy and announcement channel before changing membership. It saves intent, assigns every configured citizen role, saves confirmation of that complete bundle, and only then removes Unverified. It saves completion and refreshes an existing open or closed ticket card when possible. It does not require creating another ticket when the verified link already exists. A ticket refresh or staff-log failure does not undo successfully applied membership changes.

Retry the same citizen command after fixing permissions, configuration or storage errors. Earlier roles may already be present and are safely reapplied. Completed admissions can reconcile the current configured role bundle without another welcome announcement; this does not remove unrelated or previously configured roles. A changed saved Unverified role or mismatched account identity requires staff review.

The first admission snapshots its welcome channel/text. `{mention}` and `{player}` are the supported announcement placeholders; blank text uses the built-in Kenyan welcome. The rendered message must fit within 1,800 bytes. Only the admitted member can be pinged.

Announcement progress is separate from role completion. `pending` means no send intent has been saved. Before contacting Discord, the bot saves `sending`; a confirmed response is saved as `sent` with the message ID. Ordinary retries do not resend `sent` or `sending` announcements. A timeout, lost response, crash after saving send intent, or failure saving the receipt can leave delivery uncertain: the message may have been posted, or may never have been posted. Admission can be complete while announcement delivery is unconfirmed. Check the announcement channel and any returned message ID; reconcile manually before considering a manual welcome. There is no automatic exactly-once delivery guarantee or announcement-resend command.

### Appwrite v1.7 setup

Keep existing storage and tables for artwork quotas, join roles, battle access, feed state and military-unit settings. Add the following private tables to the existing TablesDB database **`deep-state`**. The code addresses these exact table IDs; it does not create tables, columns or indexes. Keep public permissions empty. The shared server API key needs `rows.read` and `rows.write` in addition to existing artwork scopes. All four existing `APPWRITE_*` variables, including `APPWRITE_BUCKET_ID`, remain necessary to initialize the shared client. `WARERA_API_KEY` is required for verification and admission. There are no new v1.7 environment variables; reception configuration lives in Appwrite.

| Table ID | Columns and indexes |
| --- | --- |
| `reception-state` | `value`: Varchar/string for JSON, Array off, no default; size 4096 is the working schema size used by bounded embassy/citizen records. Ticket/settings records use the same column and must also fit the chosen capacity. `last_ticket_number`: optional Integer, Array off, used only by the server counter. Leave `value` optional so the counter can omit it, or explicitly supply a harmless JSON value on that row. No custom query index is needed for v1.7 reception reads: records are addressed by row ID. |
| `account-links` | Required scalar strings `guild_id`, `discord_id`, `player_id`, `username`, `country_id`; required Datetime `verified_at`. Recommended capacities: 20 for Discord IDs, 24 for player/country IDs and a suitably sized username column, such as 255. Add composite **unique** indexes on `(guild_id, discord_id)` and `(guild_id, player_id)` before use. Conflict handling relies on per-server uniqueness; row IDs alone do not prevent one player linking to two members. These are direct columns, not JSON inside `value`. |

Column capacities above are setup guidance; the code contains no schema migration that enforces them. Keep settings and serialized ticket/admission data within the table's configured limits. The embassy-state writer explicitly rejects JSON values over 4096 bytes. Do not add feed-style expiry cleanup to reception/account-link records.

Create two setup rows in `reception-state` for each configured server:

- **`settings-<guildID>`**: set `value` to a JSON string containing the fields below. In the Console, enter JSON text in the string column; when using REST, JSON-encode it as the `value` string.
- **`counter-<guildID>`**: set `last_ticket_number` to integer `0` for a new installation. The bot increments this existing row atomically; it does not create it. Preserve an existing counter when updating.

| JSON configuration field | Meaning and requirements |
| --- | --- |
| `reception_channel_id` | Required Reception text channel for the panel. |
| `ticket_category_id` | Required category for private tickets. |
| `staff_role_ids` | Required nonempty array of reception staff roles; excludes `@everyone`. Controls ticket management, manual embassy admission/revocation and citizen approval. |
| `log_channel_id` | Required staff log text channel. |
| `embassy_enabled` | Set `true` to enable embassy setup/admission. |
| `embassy_category_id` | Required embassy category when embassies are enabled. |
| `diplomat_role_id` | Existing ordinary assignable shared Diplomat role; distinct from Unverified, below the bot and without Administrator. |
| `unverified_role_id` | Existing ordinary Unverified role below the bot; required by enabled embassy admission and by citizen setup. |
| `embassy_staff_role_ids` | Nonempty default embassy-access roles when embassies are enabled. Roles must exist and exclude `@everyone` and Diplomat. |
| `citizen_enabled` | Set `true` to enable staff citizen approval. |
| `citizen_role_ids` | Array of one to ten configured role entries; ordinary roles below the bot, without Administrator. Excludes Unverified and Diplomat; duplicates are normalized. |
| `citizen_announcement_channel_id` | Required same-server text channel for enabled citizen admission. |
| `citizen_announcement_text` | Optional welcome template using `{mention}` and `{player}`. Blank uses the default. |

IDs are strings; arrays contain strings. The settings loader checks 17–20 digit Discord IDs for base and enabled embassy fields. Citizen setup performs its additional checks when the command runs. Settings are loaded for operations, so saved reception configuration changes do not require a restart. The welcome panel URL and other existing environment configuration are still read at startup.

The bot creates stable hashed rows for `reception-ticket` (server/member), `embassy-country` (server/country), `embassy-member` (server/member), and `citizen-member` (server/member) in `reception-state`, plus `account-link` rows in `account-links`. Retain these records across restarts. State saves and Discord operations are not one transaction; saved intent, recovery markers and retry checks reduce duplicate work but are not a distributed lock. Per-member/per-country mutexes apply within one process.

### Discord setup and acceptance checks

Give Deep State effective View Channel, Send Messages, Read Message History and Embed Links in Reception, tickets and staff logs; keep Attach Files for existing artwork features. It needs Manage Channels to create/delete channels, Manage Roles for role assignments and permission-overwrite edits, and a highest role above Diplomat, Unverified and every citizen role it must manage. Confirm Server Members Intent remains enabled. Ensure Unverified can see Reception and use the panel; it must not expose all embassies.

Publish the panel once, copy its message link into `DISCORD_VERIFICATION_PANEL_URL`, and restart to update the welcome button destination. Register any existing embassy channels before testing automatic creation. Startup's Benin template log is a validation preview; it does not create a Benin embassy or prove an admission succeeded.

Validation evidence is deliberately separated:

- **Earlier embassy flows:** reported live Discord testing passed for reusing an existing embassy and creating a new embassy.
- **Citizen admission:** automated tests were reported passed; the live Discord citizen test remains pending.
- **v1.7 reapplication checks:** source and test coverage were reviewed at `ee1ea7a`. Tests cover fresh versus stale/incomplete proof, same/new-country admission after completed revocation, revocation blocking and retained history. These tests were not rerun for this documentation update because a compatible Go compiler was unavailable. Latest reapplication live testing is not confirmed; do not treat earlier embassy testing as proof of that change.

Before recording latest reapplication checks as passed, run the following in a compatible Go checkout with the live API key unset:

```bash
env -u WARERA_API_KEY go test -run '^TestEmbassy' -count=1 -v .
env -u WARERA_API_KEY go test ./...
env -u WARERA_API_KEY go vet ./...
```

Then separately exercise completed revocation and linked-account reapplication for the same country and a changed country, plus an interrupted revocation that stays blocked. For citizen live validation, test ownership/citizenship rejection, role failure before Unverified removal, normal approval, ticket refresh and a repeated command without another welcome. Record actual results separately from these acceptance steps.

Source reviewed: [`dev/v1.7` at `ee1ea7a`](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/commit/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7), especially `reception_tickets.go`, `reception_controls.go`, `reception_verification.go`, `reception_accounts.go`, `reception_settings.go`, `reception_store.go`, `reception_eligibility.go`, `reception_embassy_registry.go`, `reception_embassy_admission.go`, `reception_embassy_staff.go`, `reception_embassy_reapplication.go` and `reception_citizen.go`.


## Features

| Feature | Behavior |
| --- | --- |
| Lobby welcome | Welcomes a non-bot member who joins the configured server. The default message mentions the member and includes their ordinal count when available. |
| Welcome artwork | Rotates PNGs and GIFs from the private Appwrite bucket and falls back to bundled `welcome.png`. |
| Artwork administration | Administrators can list, upload, and remove welcome artwork from Discord. |
| Departure notice | Posts in the configured departure channel when a non-bot member leaves. The default notice names the member without pinging them and includes the remaining member count when available. |
| Departure artwork | Attaches an animated GIF. If the file is unavailable, the notice goes out as text. |
| Message templates | Server managers can edit welcome and departure text and count lines from Discord. |
| Get Verified | The welcome post can link to the Deep State Reception panel for private tickets and account verification. |
| Reception and admission | Private numbered tickets, company or optional donation ownership checks, embassy access/opening announcements and staff-approved Kenyan citizen roles. |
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
| `DISCORD_VERIFICATION_PANEL_URL` | No | Full link to the Deep State Reception panel message (or an existing external panel). A blank value hides the verification prompt and button. |
| `DISCORD_VERIFICATION_PROMPT` | No | Text above the verification button. A blank value uses the built-in Reception prompt. |
| `WARERA_API_KEY` | For War Era features | War Era API key. Read at startup; used by battle reports, unit registration/readiness, the country feed, and reception verification/admission. |
| `DISCORD_FEED_CHANNEL_ID` | For the feed | Channel for automatic country-event posts. Unset or empty disables the feed. War Era and Appwrite must also be configured. Read at startup. |
| `DISCORD_UNIT_OFFICER_ROLE_ID` | For readiness | Exact officer role ID required by `/unit readiness`, including administrator requests. Read at startup. |
| `DISCORD_UNIT_CHANNEL_ID` | For readiness | Exact channel ID allowed for `/unit readiness`. Read at startup. |

Set the Appwrite and War Era variables from the sections below before launching to use their features. Enter the optional feed channel ID to enable feed polling. The examples below send departures to the test lobby. Use a different channel ID in the departure assignment to test a separate destination. Paste the test Deep State Reception panel message link at the optional prompt to enable Get Verified.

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

1. Configure the v1.7 Reception tables, settings and Discord permissions described below, then run `/deepstate reception panel` as an administrator.
2. Copy the published panel's message link into `DISCORD_VERIFICATION_PANEL_URL` and restart the bot. Ensure Unverified members can see Reception and its panel.
3. With an unverified test account, click **🎟️ Get Verified** in the lobby, then **Open ticket** on the Reception panel. Use **Link War Era account** inside the private ticket.

The welcome button links to the configured message. Deep State's own panel now manages the ticket flow; an existing external panel URL remains a configurable link destination.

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

Use #server-administration for staff commands. The bot checks Administrator for media commands and does not enforce a channel ID. Give the intended reception staff access to `/deepstate` in Discord Integrations; individual command checks still enforce their permissions. Give Citizen access only to `/battle` in the intended report channel.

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
| `/deepstate` | Manage Server or Administrator | Text requires Manage Server or Administrator. Artwork, join roles, battle settings, feed administration, unit registration, reception panel and embassy registration require Administrator. Admission and revocation allow Administrator or configured reception staff. |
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

Fix implementation is in [registration](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/main.go), [help](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/command_help.go), and [commands](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/battle_commands.go), [access settings](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/battle_access.go), [trend history](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/battle_history.go), [round statistics](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/battle_round_report.go), [finish scenarios](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/battle_round_projection.go), and the [API client](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/warera_api.go).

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

Source: [MU registry](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/unit_registry.go), [readiness and cache](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/unit_readiness.go), [War Era MU/profile/skills decoding](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/warera_unit.go), and [startup registration](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/main.go).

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

Source files include [feed commands](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/feed_commands.go), [polling and saved state](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/warera_feed.go), [event retrieval and formatting](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/warera_events.go), and [startup wiring](https://github.com/innocentHawi/Deep-State-War-Era-Discord-Bot/blob/ee1ea7a44156bf8a523fc0ee721484ea86c1e1a7/main.go).

## Container configuration and checks

The [Dockerfile](Dockerfile) builds with Go 1.27.3 and runs as `65532:65532` in `/app` on Debian Bookworm slim. The image bundles `welcome.png` and `departure.gif`. `/app` is writable for local template saves. Appwrite holds the saved role settings and feed state. Use runtime secrets for both API keys and the bot token.

For readiness, also set both DISCORD_UNIT_* IDs, configure the officer override on /unit, and register the intended MUs.

Run the image checks from the repository root in Ubuntu Bash or Windows PowerShell with Linux containers.

```sh
docker build -t deep-state:v1.7.1 .
docker run --rm --entrypoint test deep-state:v1.7.1 -r /app/welcome.png
docker run --rm --entrypoint test deep-state:v1.7.1 -r /app/departure.gif
docker run --rm --entrypoint test deep-state:v1.7.1 -w /app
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


