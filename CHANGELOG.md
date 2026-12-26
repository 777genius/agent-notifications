# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.51.11] - 2026-12-26

### Changed
- Desktop notification titles no longer put the session name in square brackets: `✅ name`, `📋 Plan · name`. Webhook messages are unchanged.

### Fixed
- Codex Desktop: the MCP server instructions now also tell agents to leave notifications to the app unless you ask for an extra alert.
- A retained Qoder registration no longer blocks recovery of an installation that records missing Codex profiles.
- Windows: clicking a tmux or psmux notification no longer searches past Explorer for the terminal, where a reused process ID could raise an unrelated window.

## [1.51.10] - 2026-12-25

### Added
- Windows: click-to-focus inside tmux and psmux. The toast title names the tmux window, and a click switches the attached client to the originating session, window and pane before raising its terminal window. Outside tmux nothing changes. Known limit: when no attached client shows the originating session, psmux 3.4.0 may switch a different client or none.
- `claude-notifications internal-install-runtime --list-missing-profiles` lists recorded Codex profiles whose files are missing (deleted, or on an unmounted drive) and prints the exact recovery preview command for each one. It is read-only.

### Changed
- Codex Desktop: hooks started by the app no longer show the plugin's own desktop banners, so alerts are not duplicated and clicks stay with the app's native notifications. Configured webhooks still fire, and Codex CLI behavior is unchanged. With a shared app-server the origin is best effort, see [docs/CODEX.md](docs/CODEX.md).
- MCP: the server now tells clients when to use `notify`. Clients that defer tool schemas showed only the tool name, so agents rarely reached for it.

### Fixed
- Windows: fixes installs and updates failing with "managed input exceeds size limit" in 1.51.8 and 1.51.9. Those two releases still carry the old limit, so upgrade to the release that contains this fix. The official Windows executable grew past the installer's 32 MiB per-file limit, so the installer refused it and hooks stayed silent. The limit is now 64 MiB and is shared by the Claude, Gemini, OpenCode, Qoder and Linux callback installers. The release check now installs the real Windows and Linux main binaries before they are published. Older installers cannot replace or recover a file above 32 MiB ([#726](https://github.com/777genius/agent-notifications/issues/726)).
- An installation that still records deleted Codex profiles (for example temporary ones under `/tmp`) can be recovered again. Several deleted profiles no longer block each other's recovery, and retained Gemini and current OpenCode registrations no longer refuse it. Files that still exist, and profiles that are only partly deleted, are still refused.
- MCP `notify` and `notification_status`, `setup-notifications status`, `setup-codex` and a refused bootstrap, install or update now say when a missing profile is the cause and which command to run. A refused install keeps a copy of the new release in the user cache for that command, because the installed release may not have it yet.
- Windows: clicking a notification no longer brings up the desktop when the session was started from Explorer (Run dialog, shortcut) and Windows Terminal took it over as the default terminal. The Windows Terminal window is still found only if its title contains the project folder name. Otherwise the click raises another window with that name in its title, such as an editor, or does nothing ([#701](https://github.com/777genius/agent-notifications/issues/701)).
- Windows: an existing installer lock file that only inherited a foreign write grant from a parent folder (for example a Codex sandbox group granted `Modify` and `DeleteChild` on `%USERPROFILE%\.claude`) no longer blocks an update. When the installer takes the lock for writing, it now restricts that empty lock file to the current user, SYSTEM and Administrators. Foreign write grants set explicitly on the lock are still refused, as are non-empty files, and read-only checks never change the file. The managed control directory itself is still refused while it carries a foreign write grant ([#709](https://github.com/777genius/agent-notifications/pull/709)).

## [1.51.9] - 2026-12-20

### Changed
- Installer: Claude Code's `Status: - Not checked (folder not trusted)` MCP health line (printed outside a trusted folder) no longer fails the whole activation as "output is not recognized"; the install completes and the server is reported as not yet connected.
- Codex: setup now marks the hooks it registers as trusted by asking Codex itself, so the one-time `/hooks` review is no longer needed. Only this plugin's own hooks are trusted and the result is verified after writing. If Codex does not support it, the manual `/hooks` step is shown as before. The installer summary no longer prints the manual `/hooks` hint when the hooks are already trusted.

## [1.51.8] - 2026-12-19

### Changed
- Building from source now requires Go 1.26.12 or newer, because the updated installer library requires it. CI now tests Go 1.26 and Go 1.27. macOS release binaries are still built with Go 1.26 and still support macOS 12.

### Fixed
- Installer: when the installer library verifies or removes the Codex plugin, it now lists only the plugin's own marketplace (`codex plugin list --marketplace`). The unfiltered list also queried unrelated remote marketplaces and could hang for over 60 seconds on signed-in profiles. The setup wizard's own uninstall check and the Codex inventory now use the same marketplace filter ([universal-agent-plugins#1212](https://github.com/777genius/universal-agent-plugins/pull/1212)).
- Installer: a disabled `@skills-dir` copy with an empty install path and a single name-conflict error for a different plugin no longer blocks installing the Claude Code plugin ([universal-agent-plugins#1212](https://github.com/777genius/universal-agent-plugins/pull/1212)).
- Windows: a Cursor Stop with both desktop and webhook enabled now delivers the webhook too. Each installed-state check hashed the whole agent-notify executable twice (once only to confirm it is a regular file) and buffered it in memory, so the desktop toast used up the fixed 4-second hook budget before the webhook was sent. The file check no longer reads the content, and fingerprints are streamed as on macOS and Linux.

## [1.51.7] - 2026-12-18

### Added
- Windows: retained desktop callback generations and the installed cold-callback proof. The route stays disabled (`windowscallback.Qualified` is false) until the installed shipping callback evidence is accepted, so setup refuses the Windows local route and navigation status reports `unsupported_platform`.

### Changed
- Windows: the private installer lock directory (owner-only DACL, no foreign write access) is part of the retained desktop callback and applies only once that callback is qualified. While it is gated off, the installer lock keeps its previous behaviour and existing installations are not refused over their lock directory permissions.
- Windows: `--context-file` is now accepted on Windows (it was unsupported before). This applies independently of the callback gate.

### Fixed
- Installer: Claude Code activation no longer fails with "plugin list output is not recognized" when the plugin list contains an unrelated unloaded `@skills-dir` copy (disabled, empty install path) ([#712](https://github.com/777genius/agent-notifications/pull/712)).

## [1.51.6] - 2026-12-03

### Fixed
- macOS / Ghostty: click-to-focus can now be enabled for most Claude Code notifications. The plugin only focused the exact Ghostty tab when it had captured that tab's terminal ID, and it only tried on plan, question and permission hooks, where it also required "claude" in the tab title. Claude Code now sets topic titles such as "✳ Plan a trip", so most sessions never got an ID and the click did nothing ("Ghostty click disabled: no verified terminal ID"). A new `UserPromptSubmit` hook now captures the frontmost Ghostty terminal when you submit a prompt. The tab title is not checked, but Ghostty must be frontmost and the tab's working directory must match the session's (for `claude -w` worktree sessions, the repository root). The hook never sends a notification, takes no duplicate-detection lock and only stores the terminal ID. It never overwrites an ID that is already stored, skips the AppleScript call unless Ghostty is the frontmost app, and never waits for a binary download or update. It does nothing on Linux, and on Windows it only starts the hook executable. The existing capture on plan, question and permission hooks is unchanged ([#114](https://github.com/777genius/agent-notifications/issues/114)).
- macOS: declare `NSAppleEventsUsageDescription` in the notifier app's `Info.plist`. Without it macOS denies Apple Events from the app without a prompt and without recording the request, so the notifier never appears under Privacy & Security > Automation and Ghostty exact-tab focus falls back to window-level focus ([#113](https://github.com/777genius/agent-notifications/issues/113)).
- Setup: on Btrfs the setup state directory is now identified by its subvolume UUID and ID, so a device renumbering after a reboot no longer makes a setup created by this version look foreign. Setups created by earlier versions have no recorded subvolume and keep the exact `dev:ino` rule. Only a recorded subvolume identity relaxes the device check; legacy markers without one keep the exact `dev:ino` rule, and snapshots are still rejected ([#585](https://github.com/777genius/agent-notifications/issues/585), thanks to [@ViolinKaine](https://github.com/ViolinKaine) in [#693](https://github.com/777genius/agent-notifications/pull/693)).
- Setup wizard: when the Claude profile's `skills/` directory is a symlink (shared dotfiles), the MCP server is now registered directly instead of aborting the whole wizard. Nothing is ever written through the symlink, and uninstall still removes the registration if the profile later becomes a symlink ([#697](https://github.com/777genius/agent-notifications/issues/697), [#699](https://github.com/777genius/agent-notifications/pull/699)).
- Cursor on Linux: source qualification now also covers the Azure kernel `7.0.0-1020`. Its evidence identity is permanent and stored in your Cursor install state.

## [1.51.5] - 2026-11-25

### Added
- Claude Code: add bounded, privacy-preserving tool context to generic permission prompts when the pending tool can be identified safely ([#685](https://github.com/777genius/agent-notifications/pull/685)).
- Claude Code: new option `notifications.notifyOnAgentInitiatedTurns` (default `true`, so nothing changes unless you set it). Set to `false` to skip "Completed" and "Review" notifications for turns you did not start, such as a turn started by a subagent result, a teammate message or a cross-session message. Questions, plans, permission requests, errors, session limits and the `teamMode: "wait-all"` team-done notification are still sent. Legacy transcripts with no nonempty user-input `origin.kind` keep notifying as before. Otherwise, attribution uses the turn-start input batch: a human-origin input in that batch keeps the turn human, while a batch with no origin kind is treated as non-human and its completion is skipped ([#665](https://github.com/777genius/agent-notifications/issues/665)).
- Linux: `notifications.replaceNotificationsPerSession` now works on Linux too ([#663](https://github.com/777genius/agent-notifications/issues/663)). The notification daemon keeps the freedesktop notification id of each session's live notification and passes it as `replaces_id` on that session's next one, so the banner is updated in place instead of stacking. Notifications without a session id stay unique; after a daemon restart, or once the notification is closed, the session's next notification is a new one. With `desktop.clickToFocus: false`, replaceable notifications still go through the daemon, without a click action. The daemon protocol version is unchanged: an older daemon ignores the two new fields and stacks as before. Because an older daemon would also add a click action, the hook first checks that the running daemon advertises the new behaviour; if it doesn't (an older daemon still running right after an upgrade), notifications with `clickToFocus: false` are delivered without replacement until that daemon exits.
- Configurable desktop notification layout: `notifications.desktop.titleTemplate`, `headerTemplate` and `bodyTemplate`, with per-status overrides under `statuses.<name>`, using placeholders such as `{statusTitle}`, `{repo}`, `{branch}`, `{sessionName}` and `{question}` ([#664](https://github.com/777genius/agent-notifications/issues/664)). Empty placeholders collapse with their separator, unknown placeholders are rejected when the configuration is validated, and without templates notifications are unchanged.

### Changed
- Admit official OpenCode releases by range instead of a per-release image hash on every platform: V1 1.18.33 and newer (including the current 1.19.x) and V2 2.0.21 and newer, on Linux, macOS and Windows. Each release resolves onto the reviewed reference release of its generation, so a new official release no longer needs its own table row; on macOS the operating system must also verify the OpenCode publisher, so unsigned or re-signed binaries are refused there (Linux and Windows have no publisher check); other majors and pre-releases are refused on every platform. The runtime clock comparison still fails closed. The new `opencode-range-e2e` workflow checks real delivery on all five platform pairs, including the latest published V1 and V2.

### Fixed
- Claude Code: avoid duplicate permission notifications after interactive tools while preserving unrelated permission requests.
- Isolate Git metadata discovery from inherited repository overrides, and preserve notification delivery time when optional Git probes are slow.
- Recover interrupted agent-notify setup before starting a new initialization ([#585](https://github.com/777genius/agent-notifications/issues/585)).
- Raise the window of the originating session when a notification is clicked on Sway, instead of an arbitrary window of the same terminal. `wlrctl` selects windows by `app_id` and activates every match, so it could not tell several windows of one terminal apart. The hook now records the Sway IPC socket and its own process ancestry, and the click asks Sway (`swaymsg`) for the window owned by the nearest ancestor process. That is exact when each terminal window is its own process; for one process that owns several windows it first tries the exact hook-captured title, then the project folder, then the first. `wlrctl` remains the fallback for other wlroots compositors and for sessions whose ancestry has no Sway window, such as a session inside tmux. The daemon protocol version is unchanged: an older daemon ignores the two new fields, and an older hook leaves them empty.
- OpenCode: on a heavily loaded machine the clock check made at event time could take longer than its bound, which disabled notifications for the rest of the session. It is now measured up to three times within the same deadline; a mismatching clock reading, or a third reading that is still too slow, still disables them as before.

## [1.51.4] - 2026-11-10

### Changed
- Separate native Codex and Claude session title readers ([#638](https://github.com/777genius/agent-notifications/pull/638)).
- Improve Pi macOS installer E2E diagnostic checks and isolate Windows Pi cache tests ([#644](https://github.com/777genius/agent-notifications/pull/644), [#569](https://github.com/777genius/agent-notifications/pull/569)).
- Harden fork pull request routing for Pi macOS E2E ([#579](https://github.com/777genius/agent-notifications/pull/579)).

## [1.51.3] - 2026-11-07

### Added
- Add guarded local Linux/X11 click-to-focus for Qoder, Gemini CLI and Cursor CLI when the originating terminal window can be safely verified ([#629](https://github.com/777genius/agent-notifications/pull/629)).

### Fixed
- Improve provider-free Claude and Codex hook reliability, including notification deduplication and bounded Git discovery ([#636](https://github.com/777genius/agent-notifications/pull/636)).
- Classify Claude `permission_prompt` notifications as permission requests, showing the bounded host-provided message instead of an unrelated question or transcript ([#633](https://github.com/777genius/agent-notifications/pull/633), [#632](https://github.com/777genius/agent-notifications/issues/632)).
- Repair Linux Claude marketplace upgrades between versioned plugin caches by relocating managed ownership through the existing checksum-verified transaction, including symlinked cache ancestors, and refuse offline migration without verified assets ([#634](https://github.com/777genius/agent-notifications/pull/634), [#585](https://github.com/777genius/agent-notifications/issues/585)).
- Preserve unselected live portable integration bindings during group updates and use the verified pinned SDK group-update contract ([#595](https://github.com/777genius/agent-notifications/issues/595), [#630](https://github.com/777genius/agent-notifications/pull/630)).
- Retain committed selected installer targets following a late installation failure, and keep portable group removal tied to its owned lease ([#606](https://github.com/777genius/agent-notifications/pull/606), [#608](https://github.com/777genius/agent-notifications/pull/608)).

### Platform notes
- X11 click-to-focus is limited to safe local sessions; Wayland, remote terminals and unsupported desktop environments are not implied to support it.
- Release publication still requires exact-candidate CI, owner-dispatched macOS signing/notarization, a complete sealed draft and downloaded-asset canaries. CI does not establish a visible banner on the original reporter's machine.

## [1.51.2] - 2026-11-05

### Fixed
- Convert Git Bash-generated intent paths at the Windows native setup-products boundary, restoring one-command OpenCode installation without weakening Windows path validation ([#603](https://github.com/777genius/agent-notifications/pull/603), [#602](https://github.com/777genius/agent-notifications/issues/602)).
- Clarify Claude UAP activation versus MCP delivery status: read-only inspection preserves real activation evidence and does not indefinitely claim unverified delivery after a successful independent notification ([#597](https://github.com/777genius/agent-notifications/pull/597), [#585](https://github.com/777genius/agent-notifications/issues/585)).
- Include an embedded icon and a capability- and consent-gated system sound request for explicit Linux MCP Freedesktop notifications ([#597](https://github.com/777genius/agent-notifications/pull/597)).
- Reject release candidate preflight when the retired tag-triggered release workflow reappears, and prevent its changes from being classified as metadata-only ([#604](https://github.com/777genius/agent-notifications/pull/604), [#607](https://github.com/777genius/agent-notifications/pull/607)).
- Fix Claude Stop transcript append detection across a parse/stat race ([#609](https://github.com/777genius/agent-notifications/issues/609)).
- Prevent setup recovery from suggesting updates to unselected integrations ([#618](https://github.com/777genius/agent-notifications/pull/618), [#595](https://github.com/777genius/agent-notifications/issues/595)).

### Platform notes
- Linux Claude marketplace reinstall recovery from v1.51.0 remains included; the reporter confirmed recovery and removal of the earlier `installed_bundle_required` symptom.
- A successful `notify` handoff does not prove an exact managed Claude UAP plugin activation. Install verification still requires the enabled user-scope `agent-notify@skills-dir` binding; inspections will not fabricate success for another profile or plugin.
- The Linux MCP icon and system sound hint are covered by native D-Bus transport tests. Visible KDE/Wayland banners and audible playback still depend on host desktop capabilities, consent, mute and notification settings; physical KDE observation is not claimed.
- Release qualification uses the owner-approved basic five-platform profile with independently signed and notarized macOS artifacts, downloaded-asset canaries and disposable Codex tests before publication. Full eleven-cell OpenCode, physical desktop visibility and cold-start coverage are not claimed.

## [1.51.0] - 2026-11-03

### Added
- Share the agent-notify notification backend across simultaneous chat sessions while preserving scoped lifecycle and delivery behavior ([#568](https://github.com/777genius/agent-notifications/pull/568)).
- Add bounded opt-in Gemini hook admission diagnostics with guarded collection and negative tests.
- Improve AI-agent discovery resources and refresh installation and agent support guidance ([#581](https://github.com/777genius/agent-notifications/pull/581)).

### Fixed
- Recover exact checksum-verified Linux Claude marketplace cache files after reinstall without overwriting foreign edits, and fail closed when /init cannot validate managed ownership ([#586](https://github.com/777genius/agent-notifications/pull/586), [#585](https://github.com/777genius/agent-notifications/issues/585)).
- Make Pages deployment reruns safe and verify the live website ([#583](https://github.com/777genius/agent-notifications/pull/583)).
- Tighten release source-CI provenance and preserve additional offline Codex hook diagnostics ([#576](https://github.com/777genius/agent-notifications/pull/576), [#584](https://github.com/777genius/agent-notifications/pull/584)).

### Platform notes
- The basic five-platform release profile requires independent same-source signed and notarized macOS artifacts, downloadable canaries and disposable Codex checks before publication. Full eleven-cell OpenCode, native desktop visibility, physical Intel and cold-start qualification are not claimed.


## [1.50.1] - 2026-11-02

### Fixed
- Revalidate Pi's selected profile after shared-runtime preparation so common installer setup no longer stops with `concurrent_change` ([#575](https://github.com/777genius/agent-notifications/pull/575)).
- Explain Pi's selected PATH lookup and the explicit `--pi-executable` recovery option when the installer cannot find Pi ([#575](https://github.com/777genius/agent-notifications/pull/575)).
- Keep public installer renderer cleanup in its owning shell so stopping a download animation cannot remove the parent installer stage ([#575](https://github.com/777genius/agent-notifications/pull/575)).
- Keep MCP notification tools available when multiple chats start concurrently, reuse verified startup snapshots under shared read leases, and preserve bounded startup diagnostics ([#564](https://github.com/777genius/agent-notifications/pull/564)).

### Platform notes
- Uses the basic five-platform artifact profile with separate downloaded macOS/Codex checks. Pi validation covers actual installation, hooks and lifecycle behavior; native desktop banner, audio and click qualification is not claimed.

## [1.50.0] - 2026-11-01

### Added
- Integrate Pi into autodetection, the common multi-agent installer and portable UAP packages. Support final completion, blocking extension UI questions and final errors with independent desktop/webhook consent; maintain update, repair, reload, removal and stale-observer revocation ([#539](https://github.com/777genius/agent-notifications/pull/539), [#538](https://github.com/777genius/agent-notifications/issues/538)).
- Reuse configured sounds and originating local-terminal focus for Pi's local TUI. Print, JSON, RPC and remote sessions support explicitly enabled webhooks.
- Add opt-in native OS-default notification cues for OpenCode, Gemini CLI and Cursor CLI while retaining no-navigation delivery ([#554](https://github.com/777genius/agent-notifications/pull/554), [#555](https://github.com/777genius/agent-notifications/pull/555)).

### Fixed
- Suppress Claude Stop notifications from stale transcripts ([#521](https://github.com/777genius/agent-notifications/pull/521)).
- Respect click opt-out and share native admission across notification consumers ([#550](https://github.com/777genius/agent-notifications/pull/550)).
- Include the Pi observer in sealed portable-package and isolated Codex smoke verification.
- Keep retained Pi notifications working after Cursor-only runtime upgrades, preserve Cursor during Pi-only lifecycle operations, and retain repair of missing owned runtime files ([#560](https://github.com/777genius/agent-notifications/issues/560)).
- Wait for transient Windows configuration sharing conflicts within the original preparation deadline.

### Platform notes
- Pi uses the common notification config. Existing webhook destinations receive Pi events only when Pi webhook consent is enabled. Tested standalone Pi v1.4.0; Windows requires the real standalone pi.exe rather than an npm command shim. Restart Pi or run /reload after installation changes.
- Owner-approved Pi acceptance uses real installed hook/lifecycle checks on all three OSes and Linux native desktop cases. The owner manually observed a Mac completion banner and click back to Terminal at an earlier source. Full macOS/Windows native sound, callback and negative-case qualification remains pending.
- Uses the basic five-platform artifact profile with separate downloaded macOS/Codex checks. Does not claim full native, eleven-cell OpenCode, physical Intel, cold-start or live-provider qualification.

## [1.49.11] - 2026-10-28

### Added
- Install Cursor CLI and Qoder through the common multi-agent installer with shared runtime coordination and explicit channel consent ([#541](https://github.com/777genius/agent-notifications/pull/541)).

### Fixed
- Preserve saved notification channels on updates without channel flags and bind Qoder native lifecycle operations to the selected canonical UAP profile ([#541](https://github.com/777genius/agent-notifications/pull/541)).
- Bind helper capture cleanup to its owning shell so watchdog cleanup cannot remove parent diagnostics ([#542](https://github.com/777genius/agent-notifications/pull/542)).

### Platform notes
- Cursor CLI and Qoder share the common notification configuration; existing webhook destinations also receive events from these integrations when selected. User-edited or unowned native state is preserved and requires explicit reconciliation.
- Uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks. This does not claim full native, eleven-cell OpenCode, visible desktop, cold-start, physical Intel or live-provider qualification.

## [1.49.10] - 2026-10-26

### Added
- Install Qoder from the unified installer with independent desktop/webhook consent. Build the native plugin from the verified release executable, preserve other plugins/settings, and support managed inspection, update and removal.
- Include Qoder in combined installation commands and localized landing guidance.

### Fixed
- Install selected clients concurrently on macOS and Linux, coordinate shared runtime and settings writes, and preserve successful clients when another client fails.
- Use bounded 30-second Claude verification and isolate cleanup-confirmed local timeouts so an unrelated client can finish activating.
- Show each client's current operation and elapsed wait, retaining saved registration and partial-completion facts after failure or cancellation.

### Validation
- Native Qoder lifecycle and real-turn qualification are recorded in `docs/handoffs/qoder-native-e2e.md`; synthetic hook tests do not establish native delivery.

## [1.49.9] - 2026-10-26

### Fixed
- Remove host CLI version admission restrictions for Gemini, OpenCode and Cursor, and remove the Codex inventory version allowlist. Preserve capability, schema, ownership and release-provenance checks; exact versions remain only as reproducible test targets.

## [1.49.8] - 2026-10-26

### Fixed
- Recover exact managed files lost when Claude prunes a versioned plugin cache still used by other integrations. Retain verified recovery copies outside the cache, preserve foreign edits and settings, and keep existing upgrade and transaction recovery paths.
- Fail closed when a Ghostty terminal ID no longer identifies the intended terminal ([#520](https://github.com/777genius/agent-notifications/pull/520)).

### Platform notes
- This release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks. It does not claim visible desktop, full native, eleven-cell OpenCode, cold-start, physical Intel or live-provider qualification.

## [1.49.7] - 2026-10-23

### Fixed
- Bound legacy macOS notifier execution and pipe draining, preserve diagnostics when completion is uncertain, and avoid duplicate fallback notifications ([#507](https://github.com/777genius/agent-notifications/pull/507), [#496](https://github.com/777genius/agent-notifications/pull/496)).
- Preserve native Windows Schannel trust before using a corporate CA fallback; apply explicit CA overrides only to the active Schannel backend and remove temporary CA bundles from staged downloads ([#506](https://github.com/777genius/agent-notifications/pull/506), [#503](https://github.com/777genius/agent-notifications/pull/503)).
- Detect WSL through interop markers when WSL environment variables are missing ([#509](https://github.com/777genius/agent-notifications/pull/509)).
- Use the bundled notification icon in the Linux desktop entry ([#508](https://github.com/777genius/agent-notifications/pull/508)).
- Record detached sound playback outcomes in the debug log and report playback timeouts as errors ([#510](https://github.com/777genius/agent-notifications/pull/510), [#131](https://github.com/777genius/agent-notifications/issues/131)).
- Keep native qualification receipt writes outside the clock comparison span and retry transient GitHub reads within the existing deadline, retaining command failure details.

### Changed
- Include Qoder in the README brand row and landing-page introduction and search descriptions ([#504](https://github.com/777genius/agent-notifications/pull/504), [#505](https://github.com/777genius/agent-notifications/pull/505)).

### Platform notes
- This release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks. It does not claim visible desktop, full native, eleven-cell OpenCode, cold-start, physical Intel or live-provider qualification.

## [1.49.6] - 2026-10-22

### Added
- Full Qoder hook integration in the `agent-notifications-qoder` native package: Stop completion, question and permission-request notifications, default-on TeammateIdle and PreToolUse (ExitPlanMode/AskUserQuestion) hooks, opt-in SubagentStop, all with 40-second timeouts and hook names `agent-notifications-qoder-<lowercased event>` ([#498](https://github.com/777genius/agent-notifications/pull/498)).
- Qoder Stop notifications and a source-buildable native package compatible with UAP 0.1.86, keeping quiet fail-open hook behavior ([commit](https://github.com/777genius/agent-notifications/commit/735562b2)).
- Qoder documented in README and docs/QODER.md and listed in the landing agent matrix across all locales, with full landing browser E2E ([#498](https://github.com/777genius/agent-notifications/pull/498)).

### Changed
- The managed MCP server key is renamed from `agent-notify` to `agent-notifications`. Managed configurations migrate the legacy `agent_notifications` key on update; portable packages declare the canonical key, dual-accept the legacy `agent-notify` key at read and verification points, and reject a package that declares both ([#498](https://github.com/777genius/agent-notifications/pull/498)).
- Repository root cleanup: frozen OpenCode contracts organized under docs/opencode and disposable root artifacts removed ([#497](https://github.com/777genius/agent-notifications/pull/497)).

### Fixed
- Distinct Codex and Qoder prompts, permission requests and subagent completions now deliver while another hook holds the session content lock; Claude session locking is unchanged ([#498](https://github.com/777genius/agent-notifications/pull/498)).
- Cursor installation qualification covers the additional Ubuntu kernel with physical source-contract evidence ([#497](https://github.com/777genius/agent-notifications/pull/497)).

### Platform notes
- This release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks. It does not claim visible desktop, full native, eleven-cell OpenCode, cold-start, physical Intel or live-provider qualification.
- The Qoder wire carries no turn or subagent identity, so identical re-prompts or identical subagent completions within the dedup window collapse to a single notification. Teammate-idle team-completion alerts require a stopped lead; click-to-focus capture is Claude-only and the knob is inert for Qoder.

## [1.49.5] - 2026-10-17

### Fixed
- Declare managed writer protocol versions v3 and v4 for the packaged shell installer, so Codex setup succeeds after the shared installation writer floor reached v4 ([#488](https://github.com/777genius/agent-notifications/pull/488)).
- Route custom notification audio through UserNotifications on macOS so Focus and Do Not Disturb silence it like system notifications; Linux and Windows playback paths are unchanged ([#489](https://github.com/777genius/agent-notifications/pull/489)).
- Stop the removed legacy `agent-notify` skill from resurfacing next to `agent-notifications` after plugin updates: same-version copy-back no longer restores it, the refreshed plugin root is scrubbed to match the package, and the managed runtime ledger retires an owned legacy entry deleted out of band while still refusing installation over user-edited or unowned files ([#491](https://github.com/777genius/agent-notifications/pull/491), [#490](https://github.com/777genius/agent-notifications/issues/490)).

### Platform notes
- This release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks. It does not claim visible desktop, full native, eleven-cell OpenCode, cold-start, physical Intel or live-provider qualification.

## [1.49.4] - 2026-10-14

### Fixed
- Start Windows toast PowerShell without opening a console window, preserving notification delivery ([#482](https://github.com/777genius/agent-notifications/pull/482)).
- Preserve private Windows configuration lock ACLs across lock acquisition and reuse, preventing private configurations from failing subsequent commands ([#483](https://github.com/777genius/agent-notifications/pull/483)).

### Platform notes
- This release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks. It does not claim visible desktop, full native, eleven-cell OpenCode, cold-start, physical Intel or live-provider qualification.

## [1.49.3] - 2026-10-13

### Fixed
- Create the Windows wizard/configure destination and configuration through the native store with protected private ACLs before `config init`, preventing inherited ProgramData access from exposing the file or making subsequent commands reject it. Fresh setups require no manual path change ([#466](https://github.com/777genius/agent-notifications/issues/466)).
- Recover the public installer when its starting working directory has been deleted, before downloads and bootstrap children ([#475](https://github.com/777genius/agent-notifications/pull/475)).

### Platform notes
- Existing unsafe configurations remain rejected and unchanged. Recovery is explicit: preserve the exposed file for review, recreate the private destination, and review settings before importing them; credentials in an exposed file need rotation.
- Configure-first native Windows E2E checks protected directory/file ACLs, subsequent config/status commands, retry/edit preservation and unchanged unsafe inputs under a standard token on Go 1.25 and 1.26.
- This release uses the basic five-platform artifact profile. It does not claim visible desktop delivery, full native, eleven-cell OpenCode, cold-start, physical Intel or live-provider qualification.

## [1.49.2] - 2026-10-13

### Fixed
- Initialize a fresh Windows configuration automatically in a private user-specific ProgramData directory when Codex sandbox write/delete grants make the profile unsafe, without changing sandbox ACLs or requiring administrator access ([#466](https://github.com/777genius/agent-notifications/issues/466), [#471](https://github.com/777genius/agent-notifications/pull/471)).
- Explain Windows configuration permission failures with the rejected folder, trustee SID and access mask; recognize trusted OWNER RIGHTS grants ([#469](https://github.com/777genius/agent-notifications/pull/469), [#470](https://github.com/777genius/agent-notifications/pull/470)).
- Preserve the shared OpenCode managed runtime during cache upgrades ([#468](https://github.com/777genius/agent-notifications/pull/468)).

### Platform notes
- Existing configurations and explicit paths retain precedence. An existing configuration under unsafe profile ancestry still needs explicit recovery; the plugin does not silently migrate or reset it. A profile configuration appearing beside an established private fallback is rejected as a conflict.
- Windows qualification covers fresh initialization, editing, ACL repair, hostile precreation and real Claude/Codex hook webhooks with administrator access and privileges disabled. It does not establish interactive desktop banner visibility or resolve a separate caller/routing policy failure.
- This release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks; it does not claim eleven-cell OpenCode, full native, cold-start, physical Intel or live-provider qualification.

## [1.49.1] - 2026-10-12

### Added
- Cursor CLI notifications through the public UAP hook SDK and managed installer, including disable, update and uninstall with existing hooks preserved ([#400](https://github.com/777genius/agent-notifications/pull/400), [#459](https://github.com/777genius/agent-notifications/pull/459)).
- Cursor Stop desktop delivery and opt-in webhooks on qualified Linux amd64, macOS arm64 and native Windows amd64 configurations.

### Fixed
- Complete fresh Cursor CLI bootstrap through a managed runtime preparation and a separate integration confirmation; initialize the bound global configuration and apply the confirmed consent without losing policy or generation fences.
- Use the stable executable version for the managed macOS notifier bundle ([commit](https://github.com/777genius/agent-notifications/commit/329fc6235f050cfd3e025746e5d1e0ac4979cde0)).

### Platform notes
- The v1.49.0 tag and draft remain unpublished after the fresh-bootstrap check failed; this candidate includes the corrective changes.
- Cursor support is for CLI, not Cursor IDE. Qualified CLI versions are Linux 2026.09.28-64d2043, macOS arm64 2026.09.18-9a7762b and Windows amd64 2026.10.01-e373342. Installation rejects unsupported versions and platform tuples.
- Stop indicates that the agent loop ended; it does not prove task success. Cursor alerts use fixed informational text, without sounds, click-to-focus, question detection or permission-request notifications.
- Linux requires the qualified filesystem identity contract; successful delivery on the CI kernel/filesystem does not establish compatibility with every Linux host. Windows CI proves submission to the Toast API, not interactive banner visibility.
- The release uses the basic five-platform artifact profile with separate downloaded macOS and Codex checks; it does not claim the full native or eleven-cell OpenCode qualification.

## [1.48.7] - 2026-10-11

### Added
- Animated preparation, measured download bytes and per-client installation progress, with owned downloads stopped on early cancellation ([#453](https://github.com/777genius/agent-notifications/pull/453)).

### Changed
- Installation results use concise client summaries and one delivery reminder. Technical paths and compatible-version details are available with `BOOTSTRAP_VERBOSE=1`; unsupported Gemini CLI versions include an update command.
- Release preparation joins candidate, promotion and signing checks concurrently, resumes sealed draft uploads without rebuilding, and verifies public assets, channels, Pages and installer bytes in one read-only step.

### Fixed
- Recover an entirely absent managed installer consumer beside retained legacy OpenCode and portable client registrations, while preserving absence, fingerprint, generation, policy, native and replay ownership checks ([commit](https://github.com/777genius/agent-notifications/commit/01aff56d85b3b0daa9cd627f24b255fc9268b7e2)).
- Preserve each client's saved registration and activation outcome after partial failure, keep completed clients, and show one validated recovery action using the acquired package ([#454](https://github.com/777genius/agent-notifications/pull/454)).
- Failed installer stages show a compact cause and retain bounded private diagnostics on POSIX systems. Logging failures are reported separately; native Windows diagnostic persistence remains unavailable ([#454](https://github.com/777genius/agent-notifications/pull/454)).

### Platform notes
- This release uses the basic five-platform artifact profile with separate macOS and offline Codex checks. Installation success does not establish notification delivery, eleven-cell OpenCode, full native, visible desktop, cold-start, physical Intel or live-provider qualification. OpenCode remains silent and informational, without sound or click-to-focus support.

## [1.48.6] - 2026-10-10

### Fixed
- Safely recover an abandoned managed installer consumer when its owned files are wholly absent, while rejecting partial, replaced or foreign assets and retaining interrupted recovery evidence ([#441](https://github.com/777genius/agent-notifications/pull/441), [#439](https://github.com/777genius/agent-notifications/issues/439), [#440](https://github.com/777genius/agent-notifications/issues/440)).
- Observe held Windows installer locks without introducing a file-sharing conflict during recovery checks.

### Changed
- Release preparation validates version and platform-channel metadata early, runs independent qualification stages in parallel and resumes missing draft uploads from the original sealed artifacts without rebuilding them.

### Platform notes
- This release uses the basic five-platform artifact profile with separate macOS and offline Codex checks. It does not establish eleven-cell OpenCode, full native, visible desktop, cold-start, physical Intel or live-provider qualification. OpenCode remains silent and informational, without sound or click-to-focus support.

## [1.48.5] - 2026-10-10

### Added
- Reusable macOS TEST installer preview with isolated client profiles, exact-source binaries, optional utilities and a retained installation summary. The preview exercises installation without running agents or proving notification delivery.

### Changed
- The guided installer resolves notification channels without a separate selection step. Fresh OpenCode and Gemini installations default to Desktop on and Webhook off; saved per-product preferences and explicit choices remain preserved.
- Installation summaries show selected clients, installed components, notification channels and actionable recovery details. Final confirmation defaults to Yes.

### Fixed
- Partial Claude and Codex CLI registration can recover after interrupted or incomplete marketplace operations while retaining completed installation work.
- Read-only managed installation status explains invalid or missing assets with a diagnostic code, affected path and repair guidance instead of only reporting `installation_invalid`.

### Platform notes
- Scoped artifact, installation and protocol checks do not establish full native qualification, visible desktop delivery or cold click-to-focus behavior. OpenCode remains informational, without sound or click-to-focus support.

## [1.48.4] - 2026-10-08

### Added
- **Replace per-session desktop banners (macOS, opt-in)** — `notifications.replaceNotificationsPerSession` (default `false`) keys `terminal-notifier -group` on the Claude/Codex session id so a session's newest notification replaces its previous banner in place instead of stacking, while other sessions stay separate. Sessions with no id (or `unknown`) stay unique. Conversation grouping in Notification Center is unchanged and still uses the session thread. Useful for hosts that emit many attention events per session, such as Codex "Approve for me" auto-review.

- Inactive Windows SDK callback and release-embedding foundation, with source-bound custody and cold-click contract fixtures ([#421](https://github.com/777genius/agent-notifications/pull/421)).

### Changed
- Unified release source includes the current Linux/Windows fixes and macOS runtime-profile fixes. Platform artifacts must pass checks against this candidate before release promotion.

### Fixed
- OpenCode V2 Intel macOS profiling accepts the stock Mach-O LIB64 subtype while preserving the closed architecture allowlist and live image continuity ([#301](https://github.com/777genius/agent-notifications/issues/301), [#302](https://github.com/777genius/agent-notifications/issues/302)).
- OpenCode version probes use private HOME, XDG, configuration and temporary directories. Bounded cold startup gets a 30-second probe budget, with 35 seconds for the Go operation and 38 seconds for the profile handoff; earlier caller deadlines still shorten execution and child closure remains required ([#301](https://github.com/777genius/agent-notifications/issues/301), [#302](https://github.com/777genius/agent-notifications/issues/302)).
- Windows callback census excludes positively identified foreign images before checking owned files ([#422](https://github.com/777genius/agent-notifications/pull/422)).

### Platform notes
- The Windows callback foundation remains inactive. Its contract and embedding checks do not qualify installed setup, runtime readiness, notification delivery or real click execution.
- Historical platform checks do not qualify these new release bytes. OpenCode remains silent and informational, with no sound or click-to-focus support; the Windows V1 delayed-event limitation remains unchanged.

## [1.48.1] - 2026-10-06

### Added
- One OpenCode plugin supports V1 `server` and V2 `setup`, with compatibility targeting 1.18.33, 1.18.34 and 2.0.21. V2 notifications verify native ownership and settled execution, suppress child sessions, and recover after temporary ownership failures ([#294](https://github.com/777genius/agent-notifications/pull/294)). The self-contained bundle incorporates SDK 0.3.0 built from the reviewed vendored tarball; separate SDK publication remains pending.
- Interactive agent selection in the public installer, with separate installation scope and notification consent for each selected product. Cancellation performs no installation; partial failures retain completed installations and show recovery guidance ([#296](https://github.com/777genius/agent-notifications/pull/296)).
- The `licenses` command and third-party license notices in portable packages and release assets.
- Explicit Cursor setup selection, per-channel consent and managed installed Stop-event delivery, with selected-profile checks, repeat setup, revocation and recovery contracts ([#342](https://github.com/777genius/agent-notifications/pull/342), [#344](https://github.com/777genius/agent-notifications/pull/344), [#356](https://github.com/777genius/agent-notifications/pull/356), [#364](https://github.com/777genius/agent-notifications/pull/364)). Desktop delivery and exact-chat navigation require separate qualification.

### Changed
- OpenCode V1 now consumes the 0.3.0 observer instead of 0.1.0: failed assistant steps produce terminal errors at idle, context overflow waits for recovery, and observed user association filters replayed completions. The V1 entry point remains supported.
- OpenCode notifications include session titles and the current question or permission context ([#326](https://github.com/777genius/agent-notifications/pull/326)).
- Claude CLI hooks now use the SDK-backed event source while preserving command invocation and notification handling ([#264](https://github.com/777genius/agent-notifications/pull/264), [#266](https://github.com/777genius/agent-notifications/pull/266)).
- The source includes fresh macOS Codex and combined bootstrap installs that enable chat navigation by default when the registered official Codex Desktop app passes signature verification. Existing navigation policy and explicit choices remain preserved. If the verified app is unavailable, bootstrap reports its fallback to informational notifications without navigation.

### Fixed
- Preserve valid four-second notification budgets when repeated Windows clock readings cross a floating-point boundary.
- Managed macOS installations recover after APFS device numbers change across a reboot, while preserving inode, physical parent, content and volume ownership checks. Install, update, reselection, purge and interrupted recovery accept valid persisted identities without adopting replacement assets ([#301](https://github.com/777genius/agent-notifications/issues/301)).
- Failed lazy hook installations wait 300 seconds before retrying the same product, release and runtime root, prevent concurrent duplicate attempts, and continue dispatching an available previous binary. Manual repair and a different release bypass the matching cooldown ([#302](https://github.com/777genius/agent-notifications/issues/302)).
- macOS LaunchServices registration uses committed durable native generations instead of temporary downloaded apps. Failed and disposable acquisitions do not register; successful commits reconcile obsolete conventional registrations owned by this product while retaining active, previous and published native generations. Foreign registrations remain untouched ([#302](https://github.com/777genius/agent-notifications/issues/302)).
- Interrupted policy enable/admission refuses changed or missing active native assets before publication, while explicit notification revocation remains possible with damaged assets. No-op native refresh reports the verified retained generation when path output is requested.
- Managed notification helpers take priority over old concrete helper bundles, so notification clicks reach the originating Codex chat instead of being handled by an obsolete helper. Installation reconciles known obsolete macOS registrations while retaining bundle files and published callback generations, and warns if macOS still selects a different helper.
- The setup wizard displays nonfatal Codex native registration warnings in its summary and JSON output without failing successfully committed hooks.
- Native helper updates select the supplied release before falling back to an installed helper.
- Codex desktop callbacks allow a bounded 30 seconds for application verification and opening, while legacy callbacks retain their 10-second budget. Safe system-log phase diagnostics make failed clicks traceable after the helper is relaunched by macOS.
- Codex setup safely adopts owner-owned legacy locks with read-only group/world permissions, preserving inode and contents while keeping foreign files and unsafe permissions rejected ([#290](https://github.com/777genius/agent-notifications/pull/290)).
- Installation preserves existing merged Claude hooks instead of applying legacy cleanup to user settings ([#265](https://github.com/777genius/agent-notifications/pull/265)).
- Unchanged managed legacy skills migrate to the canonical `agent-notifications` skill without replacing user edits ([#306](https://github.com/777genius/agent-notifications/pull/306)).

### Platform notes
- v1.48.1 publishes only Linux amd64/arm64 and Windows amd64 artifacts. macOS source changes listed above are not shipped to the macOS channel, which remains at v1.46.1; GitHub global Latest also remains v1.46.1.
- Navigation callback lifetime, resource ownership, Linux portal restart and Wayland token-forwarding contracts have new source-bound checks ([#345](https://github.com/777genius/agent-notifications/pull/345), [#349](https://github.com/777genius/agent-notifications/pull/349), [#354](https://github.com/777genius/agent-notifications/pull/354), [#355](https://github.com/777genius/agent-notifications/pull/355), [#357](https://github.com/777genius/agent-notifications/pull/357)). Selected installed-client focus/chat navigation and Windows interactive toast/cold callback qualification remain incomplete. Artifact and protocol checks do not establish visible desktop delivery.
- Persistent OpenCode TUI/serve hosts are supported; one-shot `opencode run` delivery remains best effort during host shutdown.
- Stock Windows OpenCode V1 1.18.33 retains the accepted delayed-event limitation: a delayed completion can notify once and recur after the 24-hour claim lifetime.
- Gemini availability remains qualified on Linux amd64/arm64 and Windows amd64.

## [1.46.1] - 2026-10-01

### Changed
- Public bootstrap and Claude `/init` now use the portable UAP installer wizard, preserving selected profiles, explicit channel consent, opt-outs and recovery ([#270](https://github.com/777genius/agent-notifications/pull/270), [#105](https://github.com/777genius/agent-notifications/issues/105)).

### Fixed
- Failed hook installations keep a private log for each attempt and show Claude a short, ANSI-free error with the log path. Codex hooks remain silent, successful attempts delete their own logs, and unavailable logging does not prevent installation.
- Updating between versioned Claude plugin caches no longer fails with `managed fingerprint changed without transaction` when the retired cache has been restored to the marketplace checkout's contents, whose skill file mode and launcher link differ from what the installer wrote. Files under the cache being retired are de-owned whatever changed in them; a cache still shared with a portable binding keeps the strict check ([#278](https://github.com/777genius/agent-notifications/issues/278)).
- The hook wrapper retires a version's `install-failed` stamp once it has established that the version's binary is in place (after a successful install, a version probe, or a version-cache hit), so a later failure of the same version is reported again instead of staying silent ([#278](https://github.com/777genius/agent-notifications/issues/278)).

## [1.46.0] - 2026-09-30

### Added
- **OpenCode notifications** for root-session completion, questions, permission requests and terminal errors through the published, pinned UAP OpenCode events adapter 0.1.0 ([#267](https://github.com/777genius/agent-notifications/pull/267)).
- Managed OpenCode install, update and removal with explicit desktop and webhook consent. Removal revokes delivery even from an already-loaded plugin ([#268](https://github.com/777genius/agent-notifications/pull/268), [#269](https://github.com/777genius/agent-notifications/pull/269)).
- OpenCode selection and channel consent in the guided installer, official OpenCode branding, and setup guidance across the landing's 12 languages, README and documentation.
- OpenCode support on macOS arm64/amd64, Linux arm64/amd64 and Windows amd64, qualified with OpenCode 1.18.33. Native lifecycle checks cover completion webhook delivery, update and revocation on all five targets.

### Platform notes
- OpenCode sends generic notifications. Plan and review events, sound and click-to-focus/navigation are not part of this integration; delivery when the OpenCode process exits is best effort.
- Desktop banners were observed on macOS arm64 and Linux X11 with dunst. Visual delivery on the remaining native CI targets has not been observed.

## [1.45.18] - 2026-09-27

### Added
- Linux: `notifyOnlyWhenUnfocused` works in JetBrains IDE terminals. The notification is skipped while this session's project window is active (KDE Plasma with `kdotool`, X11 with `xdotool`).
- Linux: JetBrains notifications show the IDE's name and icon, including Toolbox installs.

### Fixed
- Linux JetBrains click-to-focus: with several open projects of the same name, raise this session's window. Within one IDE process JetBrains adds each project's path to its title, which the plugin matches; across processes of the same IDE (titles without a path), the IDE's process ID decides.
- Linux: click-to-focus notifications show the configured `appIcon`. Only the fallback path without click-to-focus used it.

## [1.45.17] - 2026-09-26

### Added
- Linux click-to-focus for JetBrains IDE terminals (IntelliJ IDEA, PhpStorm, WebStorm, PyCharm, GoLand, …). A click raises the IDE, and on KDE and X11 the window of the session's project. KDE Plasma needs `kdotool`.
- **Mute sound while the display is asleep (macOS)** - `respectDisplaySleep` skips the plugin's own sound while every attached display is asleep, detected via the public Quartz Display Services API. The banner is still delivered. Independent of `respectDoNotDisturb`; Linux and Windows are not detected yet. See [docs/CONFIGURATION.md](docs/CONFIGURATION.md#mute-sound-while-display-is-asleep).

### Fixed
- Linux X11: when several windows of the terminal are open, activate the top-most one whose title names the project, not a non-matching window.

## [1.45.16] - 2026-09-24

### Added
- **Do Not Disturb aware notifications on Linux** - `respectDoNotDisturb` supports `off`, `silent`, and `suppress` modes using the desktop's available DND state. When state cannot be read, notifications fail open as before. macOS Focus modes and Windows Focus Assist are not detected. Webhooks are unaffected. See [docs/DO_NOT_DISTURB.md](docs/DO_NOT_DISTURB.md) ([#248](https://github.com/777genius/agent-notifications/pull/248)).

### Fixed
- Recover portable bindings left behind by an interrupted legacy uninstall without changing unrelated or foreign registrations ([#215](https://github.com/777genius/agent-notifications/issues/215), [#246](https://github.com/777genius/agent-notifications/pull/246)).
- Deliver Claude Stop notifications from the host's final assistant message before transcript flush, while keeping a bounded transcript fallback for older hosts. Same-turn replays and duplicate hooks are suppressed, and identical answers from separate turns remain distinct ([#111](https://github.com/777genius/agent-notifications/issues/111), [#249](https://github.com/777genius/agent-notifications/pull/249)).

## [1.45.15] - 2026-09-24

### Fixed
- Allow a macOS installer retry after a temporarily unavailable notifier asset to recognize an untouched cache template from the same release. Edited and older configurations still require explicit import. Installer errors no longer claim a legacy fallback that cannot complete ([#243](https://github.com/777genius/agent-notifications/issues/243), [#244](https://github.com/777genius/agent-notifications/pull/244)).

## [1.45.14] - 2026-09-24

### Fixed
- Start the Codex portable MCP server from its UAP-owned locator even when Codex CLI replaces `PLUGIN_DATA` with its own plugin-data directory. Claude MCP and notification hooks keep their existing launch paths ([#225](https://github.com/777genius/agent-notifications/issues/225), [#226](https://github.com/777genius/agent-notifications/pull/226)).
- Make the short bootstrap installer update owned agent-notify bindings before adding missing selected clients, including retained-data reinstalls. Pending recovery and unselected siblings remain manual rather than being mutated implicitly ([#228](https://github.com/777genius/agent-notifications/issues/228), [#229](https://github.com/777genius/agent-notifications/pull/229)).
- Preflight the extracted portable release zip and recheck both selected clients after each upgrade phase, preventing partial two-client upgrades from reporting success ([#228](https://github.com/777genius/agent-notifications/issues/228), [#231](https://github.com/777genius/agent-notifications/pull/231)).
- Read the same selected global configuration in setup status, prepare, and enable that configure writes. A fresh two-client installation no longer reports `configuration_required` immediately after successful configuration ([#234](https://github.com/777genius/agent-notifications/pull/234)).
- Relocate Claude hook ownership between sibling versioned plugin caches during updates. When existing portable bindings still point to the old cache, atomically refresh their primary binary with the verified new release so MCP does not remain on the old runtime. Other consumers never move implicitly ([#228](https://github.com/777genius/agent-notifications/issues/228), [#236](https://github.com/777genius/agent-notifications/pull/236), [#238](https://github.com/777genius/agent-notifications/pull/238)).
- Clear and republish confirmed setup intents after the last portable binding leaves an older cache, while preserving the relocated Claude hook consumer and retained installation data ([#228](https://github.com/777genius/agent-notifications/issues/228), [#240](https://github.com/777genius/agent-notifications/pull/240)).
- Allow read-only discovery inspection after the sole Claude hook consumer moves to a newer versioned cache, so retained-data reinstall can safely rebind both clients without relaxing mutation ownership ([#228](https://github.com/777genius/agent-notifications/issues/228), [#242](https://github.com/777genius/agent-notifications/pull/242)).

## [1.45.7] - 2026-09-23

### Added
- The guided installer lets users select Claude Code, Codex CLI, or both directly. The README and website share one short install command ([#204](https://github.com/777genius/agent-notifications/pull/204), [#205](https://github.com/777genius/agent-notifications/pull/205)).

### Fixed
- Normalize managed bundle file modes during staging, so a cooperative `umask 002` cannot produce a group-writable runtime that portable setup rejects.
- Qualify Codex CLI 0.155.1 installed-plugin inventory for repeat setup and updates. Unsupported client versions still fail closed.
- Activate the native Codex plugin through the full installer lifecycle, finish combined removal safely, and launch MCP through the exact managed binary ([#207](https://github.com/777genius/agent-notifications/pull/207), [#209](https://github.com/777genius/agent-notifications/pull/209), [#211](https://github.com/777genius/agent-notifications/pull/211)).
- Resolve the canonical configuration path before publishing a fresh portable binding. Repair and update migrate historical bindings and retire old locator identities without changing intentional custom paths ([#213](https://github.com/777genius/agent-notifications/pull/213), [#214](https://github.com/777genius/agent-notifications/pull/214)).
- Include the iTerm2 exact-focus helper in the Codex runtime bundle ([#206](https://github.com/777genius/agent-notifications/pull/206)).
- Allow a bounded cold start of the signed macOS native helper during Codex setup and report probe deadlines explicitly ([#217](https://github.com/777genius/agent-notifications/issues/217)).
- Restore retained-data reinstall after the final runtime consumer is removed, with a narrowly scoped private handoff intent ([#218](https://github.com/777genius/agent-notifications/pull/218)).
- Allow repeated setup after a completed portable reservation. The current installer understands writer floor 2; older writers still fail closed instead of mutating newer state.
- Resolve the release commit through GitHub's raw SHA response when `bootstrap.sh` is run directly without a supplied SHA. The short website loader already used this interpreter-free response.

### Platform notes
- An uninstall interrupted on an older release after its portable consumer was removed can require manual recovery; the installer fails closed rather than guessing its historical path ([#215](https://github.com/777genius/agent-notifications/issues/215)).
- Python remains optional only for exact iTerm2 tab and pane targeting. Windows uses Git Bash for installation; Windows arm64 and a standalone PowerShell installer are not included.

## [1.44.1] - 2026-09-22

### Fixed
- **macOS installs and updates accept the signed Agent Notifications helper again** - native verification now matches the rebranded `com.777genius.agent-notifications` bundle identity, so v1.44.0 no longer rejects the notarized helper and rolls back the candidate. Existing working installations remained intact because the failed candidate was never committed ([#201](https://github.com/777genius/agent-notifications/issues/201), [#202](https://github.com/777genius/agent-notifications/pull/202)).

## [1.44.0] - 2026-09-21

### Added
- **Standalone universal installer and guided setup** - install, update, repair, remove and inspect Claude Code, Codex CLI or both through one recoverable wizard. The base installer no longer requires Python, Node.js or Go; Python remains optional only for exact iTerm2 tab and pane targeting ([#182](https://github.com/777genius/agent-notifications/pull/182), [UAP #328](https://github.com/777genius/universal-agent-plugins/pull/328)).
- **Managed agent notification runtime** - durable Claude and Codex registration, version-bound portable packages, generation fencing, recovery, rollback and native notification delivery on the qualified macOS, Linux and Windows targets ([#177](https://github.com/777genius/agent-notifications/pull/177), [#182](https://github.com/777genius/agent-notifications/pull/182)).

### Changed
- Claude Code and Codex CLI now share the selected Agent Notifications configuration. Existing webhook settings therefore also receive Codex notifications unless an agent-specific override disables them.
- Setup reports permission, restart and desktop-banner readiness separately from an installation commit, and emits shell-specific recovery commands for Bash and PowerShell.

### Fixed
- Preserve existing configuration during bootstrap and migration, including custom Claude profiles and Windows `USERPROFILE` discovery.
- Harden installer acquisition, lock ownership, stale recovery, Windows Git Bash quoting, native asset promotion and macOS deployment-target verification ([#182](https://github.com/777genius/agent-notifications/pull/182)).

### Platform notes
- Release artifacts cover macOS amd64/arm64, Linux amd64/arm64 and Windows amd64. Windows arm64 and a separate PowerShell installer are not included.
- Exact-chat navigation remains separately qualified; navigation-none desktop delivery is the portable baseline.

## [1.43.1] - 2026-09-16

### Changed
- Installer metadata and checksum validation accept **Node.js** (`node`) when `python3` is not on PATH. Python remains preferred when both are present. iTerm2 click-to-focus still needs a real Python interpreter for its optional venv ([#192](https://github.com/777genius/agent-notifications/pull/192)).
- Pin the documented one-line installer to the setup loader that probes `python3`/`node` and falls back from Windows Store/WSL stubs ([#192](https://github.com/777genius/agent-notifications/pull/192)).

### Fixed
- Node-only installer paths now isolate registry JSON parses from `NODE_OPTIONS`/`NODE_PATH`, resolve staging TMPDIR by walking symlink components then `..` the same way Python `os.path.realpath` does (including keeping Windows root-relative symlink targets on the symlink's drive), and treat malformed config diagnostics as a protocol failure so a capable helper can still be staged ([#192](https://github.com/777genius/agent-notifications/pull/192)).
- Generated cache `hook-wrapper` shims now inline isolated `node`/`python3` via quoted `-e`/`-c` scripts instead of calling `run_isolated_node` (which exists only in `bootstrap.sh`) or using heredocs inside `$(...)`, which bash treats as unquoted ([#192](https://github.com/777genius/agent-notifications/pull/192)).
- Installer runtime selection now probes `python3` and `node` with an isolated JSON parse before using them, so Windows Store/WSL `python3` stubs fall back to Node instead of failing the install ([#192](https://github.com/777genius/agent-notifications/pull/192)).

## [1.43.0] - 2026-09-11

### Added
- **Warp: exact pane/chat click-to-focus** — notification clicks open Warp's session deep link (`WARP_FOCUS_URL` / `warp://session/<uuid>`) so the originating window, tab, and pane (including the agent chat in that pane) come to the front. Falls back to the previous AXTitle `focus-window` path when the URL is absent or Warp cannot resolve it. Also works on Linux (`xdg-open`) and Windows (toast protocol), and composes with tmux/zellij inside Warp ([#175](https://github.com/777genius/agent-notifications/pull/175)).
- **Webhook agent identity** — custom JSON payloads include `schema_version`, `notification_type`, and `agent_source` (`claude`/`codex`); Slack, Discord, Telegram, and Lark show the agent name; custom templates can use `${{agent_source}}` ([#170](https://github.com/777genius/agent-notifications/pull/170)).
- **Landing: flag images in the language switcher** ([#173](https://github.com/777genius/agent-notifications/pull/173)).

### Changed
- Document the frozen `claude-notifications-go` Claude Code plugin identity ([#166](https://github.com/777genius/agent-notifications/pull/166)).
- Add Uninstall instructions to the README ([#167](https://github.com/777genius/agent-notifications/pull/167)).

### Fixed
- Ignore inherited `WARP_FOCUS_URL` in Cursor/VS Code launched from Warp so notification clicks stay on the editor instead of stealing focus back to Warp ([#175](https://github.com/777genius/agent-notifications/pull/175)).
- Drop the garbage `[unknown .]` prefix when a notification has no usable session name or folder ([#172](https://github.com/777genius/agent-notifications/pull/172)).
- Self-heal a marketplace still declared under the retired GitHub repo name so bootstrap and updates work after the rename to `agent-notifications` ([#174](https://github.com/777genius/agent-notifications/pull/174)).
- Clarify the bootstrap version gate and silence the shared-config baseline traceback ([#171](https://github.com/777genius/agent-notifications/pull/171)).
- Prefix landing flag image paths with the app base URL so they load on GitHub Pages ([#173](https://github.com/777genius/agent-notifications/pull/173)).

## [1.42.0] - 2026-09-11

### Added
- **Universal configuration** - agent-neutral config location for fresh installs, schema 2 per-agent overrides, and the `agent-notifications` CLI alias. Existing Claude config files remain selected without automatic migration; schema 1 remains supported.
- **One-command setup** - choose Claude Code, Codex CLI or both, with automatic hook registration.
- **Codex CLI support (beta)** - register Stop, PermissionRequest, experimental question hooks, and opt-in SubagentStop with `setup-codex`. Review and trust the entries in Codex `/hooks` once. Claude Code is not required.
- **Safe Codex setup and updates** - install a stable runtime copy, preserve unrelated hooks and existing settings, save backups, and retain hook trust when registration is unchanged.
- **`permission_request` notification status** - sound, webhook formatting, and time-sensitive desktop delivery. Approval notifications require Codex to actually request approval.
- **Richer Codex notifications** - classify short failure messages; optionally notify on subagent completion. Question-tool hook firing remains experimental and is not guaranteed in every mode.

### Changed
- **Product and repository rebrand** - renamed the public product to Agent Notifications and the repository to `agent-notifications`; existing plugin IDs, commands, binary and release asset names, environment variables, OS integration IDs, remain unchanged for compatibility. Existing configuration paths are retained; fresh installs use an agent-neutral path.
- **Minimum Go version is now 1.22** (was 1.21), required by the typed hook SDK.
- **Source-neutral event pipeline** - Claude and Codex use separate decoders with a shared notification pipeline. Both products share the selected config file, with optional per-agent overrides; existing webhooks also receive Codex notifications unless overridden.

### Fixed
- Deliver macOS notifications whose text or title is `-help` or `--help` instead of interpreting their content as a CLI help request.
- Preserve the Windows GUI focus helper when installing the stable Codex runtime.
- Keep Codex update stamps separate from Claude, preserve distinct concurrent Codex notifications, reject destructive destination symlinks, and skip Claude iTerm2 setup during Codex installation and updates.

## [1.41.0] - 2026-08-31

### Added
- **Optional session label in notification titles** - new `desktop.showSessionLabel` setting (default `true`) keeps existing behavior; set it to `false` to drop the `[name id]` session label from titles so the branch/folder subtitle gets the space ([#134](https://github.com/777genius/agent-notifications/pull/134))
- **Linux: Alacritty click-to-focus detection** - terminal detection now recognizes `ALACRITTY_WINDOW_ID` (Alacritty deliberately sets no `TERM_PROGRAM`), so notification clicks can raise Alacritty windows instead of doing nothing ([#121](https://github.com/777genius/agent-notifications/pull/121))

### Fixed
- **Ghostty: cwd fallback no longer switches to an arbitrary same-directory tab** - click-to-focus selects a terminal by working directory only when exactly one tab matches, leaving ambiguous sessions to the existing window-level fallback instead ([#115](https://github.com/777genius/agent-notifications/issues/115)).
- **Windows: toast clicks no longer flash a console window and raise the right window across projects** - protocol activation now targets a GUI-subsystem `-focus.exe` sibling binary (no console auto-allocation, with fallback to the main binary on older installs), and window selection prefers the window whose title contains the project folder when one process owns several windows ([#118](https://github.com/777genius/agent-notifications/issues/118), [#120](https://github.com/777genius/agent-notifications/pull/120))
- **Bootstrap: unknown registry versions no longer trigger reinstall loops** - when Claude Code records the installed plugin version as `unknown` or empty, bootstrap verifies the manifest at the recorded install path instead of treating the placeholder as a mismatch; explicit version mismatches and stale or missing manifests still fail closed ([#132](https://github.com/777genius/agent-notifications/issues/132), [#133](https://github.com/777genius/agent-notifications/pull/133))

## [1.40.1] - 2026-07-17

### Changed
- **CI/CD now tests the supported Go range and release artifacts before publishing** - workflows use Go 1.21 and 1.26, run Swift notifier tests, pin current GitHub Actions, validate release metadata, and smoke-test every platform artifact before creating a release.
- **Audio documentation now matches the actual playback backend** - platform and format guidance reflects the current cross-platform audio implementation.

### Fixed
- **Plugin paths resolve without an ambient `CLAUDE_PLUGIN_ROOT`** - configuration defaults use the executable-derived plugin root, preserve literal dollar signs in paths, retain omitted fields in partial status overrides, and keep explicit empty sound settings ([#107](https://github.com/777genius/agent-notifications/issues/107), [#109](https://github.com/777genius/agent-notifications/pull/109)).
- **macOS release binaries retain compatibility with macOS 12 and later** - Darwin builds now set and verify a 12.0 deployment target instead of inheriting the runner OS version.
- **Windows installer guidance consistently points users to Git Bash** - bootstrap and download failures no longer suggest unsupported shell paths.
- **Windows terminal bell fallback handles cyclic process snapshots** - ancestor discovery no longer returns or retries duplicate process IDs.

## [1.40.0] - 2026-06-22

### Added
- **Windows: notification click-to-focus and terminal bell support** - Windows notifications can now bring the originating terminal session back into focus, and terminal bell delivery can ring the originating Windows Terminal tab when supported ([#36](https://github.com/777genius/agent-notifications/issues/36), [#94](https://github.com/777genius/agent-notifications/pull/94))
- **Focus-aware and delayed desktop notifications** - two independent, composable options let notifications model where your attention is. `notifyOnlyWhenUnfocused` (default `false`) skips the desktop notification only when the focused terminal window can be matched to the current Claude Code session; `notifyDelaySeconds` (default `0`, capped at 25s by the hook timeout) waits before delivering and, when paired with `notifyOnlyWhenUnfocused`, re-checks focus after the wait. Focus detection is best-effort per platform (Ghostty/session or title-matched macOS windows, exact X11 window IDs, Windows foreground ancestry plus project-title match) and degrades safely to delivering the notification when focus can't be determined. Both apply to desktop notifications only; webhook delivery is unaffected ([#93](https://github.com/777genius/agent-notifications/issues/93))

### Fixed
- **Windows: bootstrap no longer silently installs Linux binaries from WSL** - the bootstrap and binary installer now detect WSL, stop before touching plugin/download state, and tell Windows users to rerun from Git Bash; intentional WSL installs can opt in with `CLAUDE_NOTIFICATIONS_ALLOW_WSL=1` ([#98](https://github.com/777genius/agent-notifications/issues/98))
- **Hooks: subagent stops are detected from the hook event** - focus-aware notification handling now uses the Claude hook event type instead of inferring subagent stops from `transcript_path`, avoiding unsafe misclassification in edge cases ([#97](https://github.com/777genius/agent-notifications/issues/97))

## [1.39.4] - 2026-06-13

### Fixed
- **Windows: notification sounds now survive toast false-positive errors** - sound playback is independent from `beeep.Notify`, so Windows `doc.LoadXml(tmpl)` false positives no longer drop the audio cue while the toast is delivered ([#90](https://github.com/777genius/agent-notifications/issues/90), [#91](https://github.com/777genius/agent-notifications/pull/91))
- **Windows: toast delivery is more resilient to go-toast COM fallback noise** - Windows beeep calls now pin the OS thread around WinRT/COM notification delivery and downgrade successful PowerShell fallback `doc.LoadXml(tmpl)` errors to warnings instead of failed desktop notifications ([#90](https://github.com/777genius/agent-notifications/issues/90))
- **Linux: Konsole click-to-focus now detects KDE terminal sessions** - terminal detection recognizes `KONSOLE_VERSION` and `KONSOLE_DBUS_SESSION`, allowing KDE/Wayland focus helpers to search for the correct `konsole` window class ([#92](https://github.com/777genius/agent-notifications/pull/92))

## [1.39.3] - 2026-05-28

### Fixed
- **Linux: GNOME click-to-focus now recognizes Wayland-native terminal WM classes** - GNOME focusing now uses reverse-domain WM class/app IDs for terminals such as Ghostty and WezTerm, so notification clicks can raise the correct window on Wayland sessions ([#89](https://github.com/777genius/agent-notifications/pull/89))
- **Linux: WezTerm notification clicks can target the exact pane safely** - the daemon now carries WezTerm pane/socket hints from the hook process, raises the matching WezTerm window before switching panes, and ignores inherited `WEZTERM_*` variables when the focus target is not actually WezTerm ([#89](https://github.com/777genius/agent-notifications/pull/89))

## [1.39.2] - 2026-05-27

### Fixed
- **Windows: Stop hooks no longer corrupt non-ASCII JSON payloads** - Windows hook generation now uses direct exec-form `.exe` hooks with `args` instead of routing stdin through PowerShell/Git Bash shell pipelines, preventing locale-dependent JSON parse failures such as `invalid character '\r' in string literal` and `invalid character 'b' after object key:value pair` ([#87](https://github.com/777genius/agent-notifications/issues/87))
- **Plugin hooks use argument-vector execution by default** - bundled hook configuration now passes wrapper arguments via `args`, and installer validation rejects Windows hook configs that still route through shell commands, wrappers, `.bat`/`.cmd` shims, or `$input` pipes

## [1.39.1] - 2026-05-10

### Fixed
- **macOS: notification delivery no longer steals focus** - `ClaudeNotifier.app` now launches through `open -g`, so banner delivery does not briefly bring the notifier app to the foreground before any notification click ([#82](https://github.com/777genius/agent-notifications/issues/82))
- **Plugin setup commands stay out of model context** - setup/config slash commands remain manually available from the slash menu while opting out of model invocation metadata to reduce prompt overhead after setup ([#83](https://github.com/777genius/agent-notifications/issues/83))

## [1.39.0] - 2026-05-06

### Added
- **Discord webhooks now render native embeds** - Discord notifications use structured embed author, field, and footer data instead of relying only on plain-text webhook content
- **Windows PowerShell hook generation** - `claude-notifications windows-hooks` can generate PowerShell-native Claude hook configuration for Windows installs

### Changed
- **Status config cleanup** - removed the legacy Ghostty `keywords` field from generated status configuration and aligned architecture documentation

### Fixed
- **Windows: native hooks no longer depend on Git Bash script execution** - installer now rewrites PreToolUse, Notification, Stop, SubagentStop, and TeammateIdle hooks to call the native Windows `.exe` through PowerShell with an absolute path, avoiding silent `hook-wrapper.sh` launch failures on Windows 10/11 ([#79](https://github.com/777genius/agent-notifications/issues/79), [#80](https://github.com/777genius/agent-notifications/pull/80))
- **Discord embed robustness** - webhook rendering now skips empty Discord embed fields and clamps overlong author names before sending payloads

## [1.38.0] - 2026-04-18

### Added
- **Per-channel status overrides for desktop and webhook notifications** - each `statuses.<name>` entry can now define `desktop.enabled` and `webhook.enabled` independently, so you can disable webhook delivery for specific statuses while keeping desktop notifications on, or do the reverse ([#74](https://github.com/777genius/agent-notifications/issues/74))

### Fixed
- **CI stability for async webhook tests** - relaxed an overly strict `SendAsync` timing assertion under race-enabled CI, removing a macOS false negative without weakening the async behavior guarantee

## [1.37.0] - 2026-04-15

### Added
- **Webhook payload templates now expose richer runtime fields** - custom webhook bodies can now reference structured notification/runtime data such as session metadata, git context, cwd-derived values, and rendered message fields, making integrations like Lark/Slack/custom endpoints much easier to shape without patching the plugin

### Fixed
- **Installer: release download verification is stricter and safer** - release asset validation now rejects suspicious or incomplete downloads more defensively before replacing installed binaries, reducing the chance of ending up with a corrupted update
- **Ghostty: click-to-focus can now switch to the correct tab, not just the window** - `focus-window` now tries Ghostty's AppleScript terminal focus first and falls back to the previous `AXDocument` window-level path if Automation is unavailable or the exact terminal cannot be resolved ([#72](https://github.com/777genius/agent-notifications/issues/72))

## [1.36.7] - 2026-04-10

### Fixed
- **macOS: click-to-focus now restores minimized terminal windows before focusing them** - notification clicks no longer silently activate the app while leaving the matched window minimized in the Dock; the window is restored first and then raised on the follow-up retry, covering both the Ghostty `AXDocument` path and the generic `AXTitle` matcher ([#67](https://github.com/777genius/agent-notifications/issues/67), [#68](https://github.com/777genius/agent-notifications/pull/68))
- **macOS: minimized-window restore now gets a guaranteed post-animation retry** - the internal retry loop now handles the edge case where the restore happens on the last normal attempt, ensuring the final raise still runs after the Dock animation completes

## [1.36.6] - 2026-04-07

### Fixed
- **iTerm2: degraded click-to-focus no longer drops into misleading Screen Recording prompts** — when the iTerm2 Python API helper is unavailable, notification clicks now fall back to plain iTerm activation instead of the generic window-title matcher, which keeps the degraded path predictable and avoids prompting for the wrong permission
- **iTerm2: clearer setup guidance in both bootstrap and runtime prompts** — bootstrap now visibly points iTerm2 users to `Settings → General → Magic → Python API`, and the runtime one-time warning also covers the common “helper cannot reconnect after toggling Python API” case

## [1.36.5] - 2026-04-07

### Fixed
- **macOS: ClaudeNotifier notification clicks work again on iTerm2** — removed the accessory-app bundle setting that caused Notification Center click callbacks to relaunch `ClaudeNotifier` incorrectly and drop the click action before it reached the app
- **iTerm2: exact tab targeting now matches real `ITERM_SESSION_ID` values** — the helper now normalizes the `wXtYpZ:UUID` environment format to the `wXtYpZ.UUID` format exposed by the iTerm2 Python API, so exact tab selection no longer falls back to ambiguous `cwd` matching when multiple tabs share the same directory

## [1.36.4] - 2026-04-07

### Fixed
- **iTerm2: notification clicks now reliably bring iTerm2 to the foreground before selecting the exact tab or split pane** — the helper now explicitly activates the iTerm2 app before activating the target tab/session, fixing the post-`1.36.3` case where the right tab could be selected internally but the iTerm2 window stayed behind another app when the notification was clicked

## [1.36.3] - 2026-04-07

### Fixed
- **iTerm2: exact click-to-focus for tabs and split panes** — plain iTerm2 notifications now target the exact tab or split pane via the existing Python helper instead of only doing window-level focus by `cwd`; the tmux+iTerm2 path also safely targets the correct client/tab in multi-tab setups, avoiding cross-tab focus jumps and preserving fallbacks when the helper is unavailable ([#63](https://github.com/777genius/agent-notifications/issues/63), [#66](https://github.com/777genius/agent-notifications/pull/66))
- **iTerm2: clearer setup remediation when Python API is disabled** — the notifier now runs a preflight healthcheck for the iTerm2 Python API and shows a throttled one-time notification telling the user to enable it in iTerm2 settings, instead of silently degrading exact targeting
- **macOS: notification permission remediation is more robust** — native notifier permission problems now surface cleaner remediation/fallback behavior, with cross-platform tests updated to keep CI stable ([#64](https://github.com/777genius/agent-notifications/pull/64))

## [1.36.2] - 2026-04-02

### Fixed
- **GNOME/Wayland: notification click no longer leaves a long loading cursor** — on Ubuntu 24.04 GNOME/Wayland, notification clicks now use a hidden `claude-notifications.desktop` entry with `StartupNotify=false`, avoiding an unconsumed activation token while preserving click-to-focus behavior and the earlier Nautilus fallback fix ([#61](https://github.com/777genius/agent-notifications/issues/61))

## [1.36.1] - 2026-04-02

### Fixed
- **macOS: ClaudeNotifier notifications use native app attribution again** — the notifier now launches through LaunchServices instead of executing the app binary directly, preventing `UNUserNotificationCenter` from degrading into Script Editor attribution on recent macOS releases ([#59](https://github.com/777genius/agent-notifications/issues/59))
- **macOS: ClaudeNotifier release artifacts are signed and notarized again** — CI restored Developer ID signing, hardened runtime, notarization, and stapling for `ClaudeNotifier.app` release assets, while preserving local ad-hoc builds for development
- **macOS: delivery fallback remains available** — native ClaudeNotifier delivery is preferred, but macOS notification fallback behavior remains available if the bundled notifier cannot be used

## [1.36.0] - 2026-03-28

### Added
- **Team mode support** — smart notification handling for Claude Code teams ([#48](https://github.com/777genius/agent-notifications/issues/48)). New `teamMode` config option with three modes:
  - `always` (default) — notifications work as usual, no suppression
  - `wait-all` — suppresses lead's Stop notification, waits until all teammates go idle, then sends a single consolidated notification
  - `never` — completely silent in team mode
- **TeammateIdle hook** — new hook event for tracking when team members finish their work
- **Install script promo** — shows link to [Agent Teams AI](https://github.com/777genius/agent-teams-ai) after installation

### Removed
- **OSC terminal notifications** — removed the `internal/osc` package (OSC escape sequences for SSH/tmux). Feature proved unreliable across terminal emulators
- **Platform-specific toast helpers** — removed Windows toast and cross-platform toast abstractions in favor of simpler direct notification calls

### Changed
- Simplified ClaudeNotifier.app build pipeline and entitlements
- Streamlined notifier and hook handler internals

## [1.34.1] - 2026-03-26

### Fixed
- **tmux: click-to-focus in multi-session setups** — notification click now correctly switches to the right tmux session before selecting the window/pane. Previously, `select-window` only searched within the current session, so clicking a notification in a multi-session setup (e.g. one session per git worktree) would stay on whichever session was last active ([#54](https://github.com/777genius/agent-notifications/issues/54))

## [1.34.0] - 2026-03-25

### Fixed
- **macOS: JetBrains IDE click-to-focus** — added en-dash (`–`, U+2013) separator support to window title matching. JetBrains IDEs (PhpStorm, IntelliJ, WebStorm, etc.) use en-dash in window titles (`file.go – project – PhpStorm`), which was not recognized by the existing em-dash/hyphen matching. Now correctly finds and raises the right JetBrains window on notification click ([#50](https://github.com/777genius/agent-notifications/issues/50))

## [1.33.0] - 2026-03-15

### Fixed
- **macOS Tahoe: click-to-focus for all terminals** — replaced AppleScript-based window activation with the `focus-window` binary subcommand (AXTitle + CGS APIs) for regular terminals (iTerm2, Terminal.app, Alacritty, Warp, Hyper, etc.). macOS Tahoe (26.x) broke Automation permission prompts for notification click handlers, causing osascript to fail silently. The new approach uses Accessibility + Screen Recording instead of Automation, with graceful fallback to app-level activation when permissions are not granted ([#47](https://github.com/777genius/agent-notifications/issues/47))
- **macOS: app always activates on click** — when window title doesn't match the project folder name, the terminal app now still gets activated (app-level focus) instead of doing nothing
- **Symlink resolution** — `focus-window` now resolves symlinks via `filepath.EvalSymlinks` for more robust binary path handling

### Changed
- **CI: real-network E2E tests non-blocking** — marked real-network install E2E tests as `continue-on-error` across all platforms to prevent flaky network timeouts from failing CI jobs

## [1.32.0] - 2026-03-07

### Added
- **Local plugin development tooling** — new scripts (`dev-local-plugin.sh`, `dev-real-plugin.sh`, `e2e-real-claude.sh`) and Makefile targets for isolated and real-Claude plugin workflows, so contributors can reproduce plugin updates and click-to-focus issues with less setup
- **Linux focus diagnostics** — `linux-focus-debug.sh` script for troubleshooting click-to-focus issues on Linux
- **Developer documentation** — `docs/LOCAL_DEVELOPMENT.md` guide, expanded `CONTRIBUTING.md`, `docs/CLICK_TO_FOCUS.md`, and `docs/troubleshooting.md`

### Fixed
- **Linux: exact window targeting for click-to-focus** — notification clicks now capture exact window hints (X11 window ID, WM class, PID) from the hook process and use them before falling back to generic terminal title matching, significantly improving reliability on multi-window setups
- **Bootstrap plugin updates** — hardened marketplace checkout and installed plugin version verification during bootstrap, so one-line installs recover cleanly when Claude leaves an older cached plugin version in place

## [1.31.0] - 2026-03-07

### Added
- **Linux: X11 window ID for click-to-focus** — notifications now pass the terminal's X11 window ID (`$WINDOWID`) to the daemon, enabling direct `xdotool windowactivate` targeting instead of unreliable title-based matching. Includes `TryFocusWithWindowID` priority path and automatic fallback to existing methods
- **tmux pane target fallback** — `GetTmuxPaneTarget` now uses the resolved tmux binary and explicit socket path for better compatibility across environments (e.g., when `TMUX_PANE` is not set)

### Fixed
- **Notification suppression default** — changed default `SuppressQuestionAfterAnyNotificationSeconds` from 0 to 7 seconds, preventing repeated "question" notifications immediately after other notifications

### Changed
- Improved installation instructions and error handling in `install.sh` — better diagnostic messages for curl/transport failures, especially for Windows users behind corporate proxies
- Clarified README and `setup.sh` to specify commands should be run inside Claude Code

## [1.30.0] - 2026-03-03

### Added
- **macOS: iTerm2 + tmux -CC (control mode) click-to-focus** — when using iTerm2's tmux integration (`tmux -CC`), clicking a notification now switches to the correct iTerm2 tab via the iTerm2 Python API. Standard `tmux select-window` doesn't work in control mode; the plugin auto-detects -CC mode and falls back gracefully if the Python API is unavailable ([#41](https://github.com/777genius/agent-notifications/issues/41))
- **Automatic iTerm2 Python venv setup** — `bootstrap.sh` and `install.sh` now create a Python venv with the `iterm2` module for tmux -CC support (macOS only, when iTerm2 and tmux are detected)

## [1.29.2] - 2026-03-03

### Fixed
- **Linux: click-to-focus reliability** — focus methods (`activate-window-by-title`, GNOME `FocusApp`, `xdotool`) now properly validate activation results instead of silently succeeding when no window was actually focused. `xdotool windowactivate` uses `--sync` to ensure the activation request completes ([#44](https://github.com/777genius/agent-notifications/issues/44))
- **Linux: terminal detection in hook process** — focus target is now detected in the hook process instead of the daemon, since the daemon may have been started from a different environment where terminal-specific env vars (e.g. `TERMINATOR_UUID`) are not available ([#44](https://github.com/777genius/agent-notifications/issues/44))
- **"Updated to" message shown repeatedly** — the `[claude-notifications] Updated to vX.Y.Z` system message is now shown only once per version, using a stamp file to prevent duplicates across hook invocations

### Changed
- **bootstrap.sh: shim directories replace symlinks** — old cached version paths now use a lightweight shim `hook-wrapper.sh` that forwards to the current install, instead of symlinks (which are unreliable on Windows)

## [1.29.1] - 2026-03-02

### Fixed
- **Linux: click-to-focus for Terminator** — Terminator does not set `TERM_PROGRAM`, causing the daemon to fall back to generic `"Terminal"` and fail to find any Terminator window. Now detects Terminator via its `TERMINATOR_UUID` environment variable, which it always sets ([#44](https://github.com/777genius/agent-notifications/issues/44))

## [1.29.0] - 2026-03-02

### Added
- **macOS: click-to-focus support for Cursor IDE** — Cursor (VS Code fork) is now recognized as an Electron-based editor, using the binary `focus-window` subcommand instead of AppleScript (which fails on Electron apps with error -1708). Bundle ID `com.todesktop.230313mzl4w4u92` is auto-detected via `__CFBundleIdentifier` ([#39](https://github.com/777genius/agent-notifications/issues/39))

### Changed
- Renamed internal `isVSCodeBundleID` → `isElectronEditorBundleID` and `buildVSCodeFocusScript` → `buildElectronEditorFocusScript` to better reflect that the logic applies to all Electron-based editors, not just VS Code

## [1.28.0] - 2026-03-02

### Added
- **Linux: desktop-entry notification hint** — GNOME now correctly identifies the source app when clicking notifications, focusing the terminal/VS Code instead of opening Nautilus. Also adds `suppress-sound` hint to prevent duplicate notification sounds ([#42](https://github.com/777genius/agent-notifications/pull/42)) — contributed by [@ductrantrong](https://github.com/ductrantrong)

### Fixed
- **tmux: click-to-focus targets wrong pane** — `GetTmuxPaneTarget()` now reads `$TMUX_PANE` env var (stable, per-process) instead of `tmux display-message` (returns whichever pane is active). Fixes click-to-focus switching to the wrong tmux tab when the user has navigated away ([#41](https://github.com/777genius/agent-notifications/issues/41))
- **bootstrap.sh: respect `CLAUDE_CONFIG_DIR`** — bootstrap now checks `CLAUDE_CONFIG_DIR` (official Claude Code env var) before `CLAUDE_HOME` when locating the plugins directory ([#43](https://github.com/777genius/agent-notifications/issues/43))

## [1.27.0] - 2026-02-27

### Added
- **Configurable suppress filters** — new `suppressFilters` config array lets users suppress notifications matching specific conditions (status, git branch, folder name). All specified fields in a rule must match (AND logic); omitted fields act as wildcards. Contributed by [@ekain-fr](https://github.com/ekain-fr) ([#40](https://github.com/777genius/agent-notifications/pull/40))

### Fixed
- **Suppress filter check before dedup lock** — moved `ShouldFilter()` before `AcquireLock()` in hook handler to prevent filtered events from consuming dedup lock slots and blocking subsequent legitimate notifications

## [1.26.0] - 2026-02-24

### Added
- **Suppress notifications for subagents** — new `suppressForSubagents` config option (default: `true`) detects subagent sessions by `/subagents/` in `transcript_path` and suppresses notifications from both Stop and SubagentStop hooks. Covers in-process subagents, teammates, and Task tool completions

### Fixed
- **Cooldown `0` was impossible to set** — `ApplyDefaults()` could not distinguish "not configured" from explicit `0`, silently overwriting it with `12`. Changed `suppressQuestionAfterTaskCompleteSeconds` and `suppressQuestionAfterAnyNotificationSeconds` from `int` to `*int` so `null` = default, `0` = disabled ([#37](https://github.com/777genius/agent-notifications/issues/37))
- **`permission_prompt` notifications never fired** — `suppressQuestionAfterAnyNotificationSeconds` default of `12` was too aggressive, suppressing mid-task question notifications. Changed default to `0` (disabled). `suppressQuestionAfterTaskCompleteSeconds` (`12s`) remains sufficient for duplicate protection
- **Validate both cooldown fields** — `Validate()` now checks `suppressQuestionAfterAnyNotificationSeconds` for negative values (previously only checked `suppressQuestionAfterTaskCompleteSeconds`)

## [1.25.2] - 2026-02-21

### Fixed
- **Windows: remove redundant `sh` prefix from hook commands** — Claude Code already spawns a shell for hooks; the extra `sh` was misinterpreted as a script filename on some Windows environments, causing "cannot execute binary file" ([#35](https://github.com/777genius/agent-notifications/pull/35))

## [1.25.1] - 2026-02-21

### Fixed
- **Windows: "cannot execute binary file" in non-MSYS shells** — added fallback Windows detection via `$OS` environment variable (set to `Windows_NT` on all Windows), fixing hook failures when `uname -s` doesn't return `MINGW`/`MSYS`/`CYGWIN`
- **Git text-symlink detection** — `hook-wrapper.sh` now detects when `bin/claude-notifications` is a Git text-symlink stub (plain text file containing a target path) instead of a real symlink, and resolves or invalidates it to prevent "cannot execute binary file" errors
- **Windows: re-detect binary after auto-install** — after `run_install` on Windows, `hook-wrapper.sh` re-runs `detect_windows_binary` to prefer the freshly downloaded `.exe` over the `.bat` wrapper

## [1.25.0] - 2026-02-21

### Fixed
- **Windows: "cannot execute binary file" on Stop hook** — Git Bash (MINGW) cannot `exec` `.bat` files directly; they require `cmd.exe` for interpretation. Added `detect_windows_binary` to prefer the native `.exe` over the `.bat` wrapper, and `run_windows_bat` to route `.bat` execution through `cmd.exe /c call`
- **CI race condition** — real-network E2E tests now skip gracefully when the latest release binary isn't yet available (happens when CI and Release workflow run in parallel)

## [1.24.0] - 2026-02-21

### Added
- **Session ID prefix in notification titles** — notifications now show `[bold 06ddb8f7]` instead of just `[bold]`, making it easy to distinguish sessions even when Claude Code assigns different session IDs within the same conversation (e.g. plan mode → implementation)
- **Duration and actions for all notification types** — question, plan, review, and session limit notifications now consistently show tool counts and elapsed time (e.g. `📝 2 new  ⏱ 45s`), not just task_complete

### Changed
- Refactored summary generation: extracted `getActionsString()` and `appendActions()` helpers to eliminate duplicated duration/tool-count logic across all status types

## [1.23.0] - 2026-02-21

### Added
- **Ghostty click-to-focus** — clicking a notification focuses the correct Ghostty window via AXDocument (OSC 7 CWD file:// URL) ([#34](https://github.com/777genius/agent-notifications/pull/34))
  - `raiseWindowByAXDocument` C function matches windows by AXDocument attribute
  - `cwdToFileURL` converts CWD to RFC-3986-compliant file:// URL via `net/url`
  - One-time Accessibility permission prompt on first use
- **Retry with backoff for AX window focus** — both Ghostty and non-Ghostty paths now retry up to 3 times (150/250/400ms) instead of a single fixed sleep
  - Best case: 150ms (was 800ms for Ghostty, 600ms for others)
  - 3 chances to find the window instead of 1

### Fixed
- `raiseWindowByAXTitle` now checks `AXIsProcessTrusted()` and returns -1 on missing Accessibility permission instead of silently failing with "window not found"
- `cwdToFileURL` strips trailing slash to avoid double-slash in file:// URLs

### Changed
- Split `raiseWindowByTitle` into `findSwitchAndActivate` (one-shot) + `raiseWindowByAXTitle` (retriable)
- Updated documentation: README, Click-to-Focus guide, added Plugin Compatibility doc

## [1.22.0] - 2026-02-20

### Added
- **Zellij click-to-focus support** — clicking a notification switches to the correct zellij tab ([#33](https://github.com/777genius/agent-notifications/issues/33))
  - Detects `$ZELLIJ` / `$ZELLIJ_SESSION_NAME` environment variables
  - Parses active tab name from `zellij action dump-layout` (KDL format)
  - Executes `zellij -s <session> action go-to-tab-name <tab>` on notification click
- **Multiplexer registry architecture** — extensible system for terminal multiplexer integrations
  - Adding a new multiplexer = one file + one line in the registry
  - `notifier.go` no longer needs changes when adding multiplexer support
  - Priority order: tmux (first), zellij (second) — first detected wins
- **E2E tests for zellij** — full end-to-end tests with real zellij sessions via `creack/pty`

### Changed
- **Refactored tmux integration** — tmux click-to-focus now uses the shared multiplexer registry instead of hardcoded `if IsTmux()` checks

## [1.21.0] - 2026-02-20

### Added
- **Window-specific click-to-focus** — clicking a notification now focuses the exact project window instead of just activating the app ([#31](https://github.com/777genius/agent-notifications/pull/31))
  - macOS VS Code: CGo AXUIElement API via `focus-window` subcommand with cross-Space support (private CGS APIs)
  - macOS other terminals: AppleScript title search by folder name with `exit repeat` fix
  - Linux: folder name threaded through daemon IPC to xdotool/wlrctl/gdbus focus methods
- **Screen Recording permission prompt** — one-time notification when Screen Recording access is needed, with click-to-open System Settings
- **`SendQuickNotification()`** — standalone function for one-off notifications without a Notifier instance
- **Emoji-based compact notification format** — shorter, more readable notification messages

### Fixed
- **Window title matching** — replaced substring matching with component-based matching (split by " — " / " - ") to prevent false positives (e.g., folder `app` no longer matches `my-app`)
- **AppleScript escaping** — `sanitizeForAppleScript` now properly escapes `"`, `\`, and `'` instead of stripping them
- **Double punctuation** — notification messages no longer end with duplicate periods
- **Timestamp-filtered summaries** — task and review summaries now use only recent messages

### Changed
- **`SendDesktop` signature** — now accepts `cwd` for window-specific focus: `SendDesktop(status, message, sessionID, cwd)`

## [1.20.0] - 2026-02-19

### Added
- **ClaudeNotifier.app Swift rewrite** — full rewrite of the macOS notifier as a Swift package with UNUserNotificationCenter, hybrid fallback to osascript, and click-to-focus via NSWorkspace
- **Notification subtitle** — git branch and folder name shown as native subtitle (`main · my-project`) instead of being crammed into the title
- **Notification actions** — "Open" and "Dismiss" buttons on long-press/swipe via UNNotificationCategory
- **Thread grouping** — notifications grouped by session ID via `threadIdentifier`, no longer replacing each other
- **Time-sensitive notifications** — API errors and session limits break through Focus Mode via `interruptionLevel = .timeSensitive` (macOS 12+)
- **`-nosound` flag** — suppresses Swift notification sound so Go audio player is the single sound source (fixes double sound)
- **tmux click-to-focus** — clicking a notification in tmux switches to the correct window and pane via `-execute`
- **tmux E2E tests** — comprehensive integration tests for tmux pane detection, args building, and socket path extraction
- **install.sh ClaudeNotifier.app support** — downloads signed+notarized ClaudeNotifier.app.zip from GitHub Releases

### Fixed
- **tmux shell quoting** — tmux path and socket path properly quoted with single quotes in `-execute` commands
- **ARC delegate lifetime** — `withExtendedLifetime(appDelegate)` prevents premature deallocation in callback mode
- **AppleScript newline escaping** — newlines and carriage returns stripped from title/message/subtitle before passing to osascript
- **build-app.sh codesign** — `CODESIGN_FLAGS` converted from string to bash array to handle spaces in entitlements path
- **Flaky CI connectivity check** — `SKIP_CONNECTIVITY_CHECK` env var for E2E tests to avoid flaky `curl https://github.com` timeouts on macOS runners

### Changed
- **`SendDesktop` signature** — now accepts `sessionID` for thread grouping: `SendDesktop(status, message, sessionID)`
- **Notification title** — cleaned up to show only status emoji + session name, metadata moved to subtitle

## [1.19.0] - 2026-02-17

### Fixed
- **Config survives plugin updates** — config.json moved to `~/.claude/claude-notifications-go/config.json` outside the plugin cache, so settings are no longer lost when bootstrap.sh clears the cache during updates ([#30](https://github.com/777genius/agent-notifications/issues/30))
- **Automatic migration** — existing config is auto-migrated from the old location on first run (atomic write with temp file + rename)
- **Resilient fallback chain** — corrupted config never crashes the plugin; falls back to legacy path or defaults with stderr warnings
- **Cross-platform test isolation** — `setTestHome` helper correctly sets both HOME and USERPROFILE for Windows compatibility
- **Lint errcheck** — fixed unchecked `os.Chmod` return value in test cleanup

### Changed
- **Settings wizard** — now writes config to both stable and legacy paths for backward compatibility with older binary versions
- **Documentation** — all config path references updated across README, webhook guides, and architecture docs

## [1.18.0] - 2026-02-16

### Added
- **ntfy.sh webhook documentation** — custom webhook example for push notifications via ntfy.sh ([#29](https://github.com/777genius/agent-notifications/pull/29))

### Fixed
- **Bootstrap: version symlinks** — after update, creates symlinks from old version dirs to the new one so running Claude Code sessions don't break before restart
- **Bootstrap: Bash 3.2 compatibility** — fixed empty array handling for macOS default bash

### Changed
- **Updating section in README** — simplified to use the same bootstrap command as installation
- **Bootstrap success message** — clarifies that update command is same as install

## [1.17.0] - 2026-02-16

### Added
- **One-command bootstrap installer** — `curl -fsSL .../bootstrap.sh | bash` handles marketplace setup, plugin install, and binary download in a single command
- **`error.mp3` sound** — dedicated error alert sound for API errors and session limit notifications (replaces reused `question.mp3`)

### Changed
- **Session names** — simplified from two-word `bold-cat` to single-word `cat` format for cleaner notification titles
- **Notification title format** — session ID moved after branch name: `✅ Completed main [cat]` instead of `✅ Completed [bold-cat] main`
- **README installation section** — bootstrap method is now primary, manual install moved to collapsible fallback

## [1.16.0] - 2026-02-16

### Added
- **Terminal bell for tab indicators** 🔔 ([#28](https://github.com/777genius/agent-notifications/pull/28), thanks @retr0h!)
  - Sends BEL character (`\a`) to trigger terminal tab indicators (Ghostty tab highlight, tmux window bell flag)
  - Works independently of desktop notifications — bell fires even when desktop notifications are disabled
  - New `terminalBell` config option (default: `true`)
  - Cross-platform: `/dev/tty` on Unix, `os.Stdout` on Windows
  - Graceful degradation: silently skipped if TTY unavailable (Docker, CI, piped environments)
- **`list-sounds` CLI utility** — lists all available notification sound files ([#23](https://github.com/777genius/agent-notifications/issues/23))
- **`/sounds` skill command** — interactive sound browser with preview from Claude Code

### Changed
- Updated notification sound files for plan readiness and review completion statuses

## [1.15.1] - 2026-02-15

### Added
- **GNOME Terminal detection** — detect GNOME Terminal via `GNOME_TERMINAL_SCREEN` / `GNOME_TERMINAL_SERVICE` env vars for click-to-focus support on Linux ([#22](https://github.com/777genius/agent-notifications/pull/22), thanks @ductrantrong)

### Fixed
- **Windows checksum verification** — strip leading backslash from `sha256sum` output on Windows (MSYS2/Git Bash/Cygwin) which caused checksum mismatch ([#26](https://github.com/777genius/agent-notifications/issues/26))

## [1.15.0] - 2026-02-07

### Changed
- **Unified API Error notifications** — merged `api_error` (401) and `api_error_overloaded` into a single API Error type in documentation
- **Updating section** — documented auto-update mechanism via `hook-wrapper.sh` with manual fallback
- **Release checklist** — added [docs/RELEASE.md](docs/RELEASE.md) with version bump locations, auto-update explanation, and full release steps

### Fixed
- **install.sh** — `install_gnome_activate_window_extension()` now returns failure code when GNOME shell/extensions not found or extension couldn't be enabled ([#19](https://github.com/777genius/agent-notifications/pull/19))

## [1.14.0] - 2026-01-16

### Added
- **Per-status notification control** 🎛️ ([#16](https://github.com/777genius/agent-notifications/issues/16))
  - Disable individual notification types (e.g., disable only `task_complete` while keeping others)
  - New `enabled` field in status config: `"enabled": false` to disable a specific type
  - Backward compatible: missing `enabled` field defaults to `true`
  - Updated `/notifications-settings` wizard with Step 4.5 for selecting notification types
  - Example config to disable task_complete:
    ```json
    {
      "statuses": {
        "task_complete": { "enabled": false, "title": "...", "sound": "..." }
      }
    }
    ```

### Technical
- Added `Enabled *bool` field to `StatusInfo` struct (pointer for nil = true default)
- New methods: `IsStatusEnabled()`, `IsStatusDesktopEnabled()`, `IsStatusWebhookEnabled()`
- Updated `sendNotifications()` to check per-status enabled
- 14 new tests for per-status enabled functionality

## [1.13.0] - 2026-01-11

### Added
- **Console notification on plugin update** - shows warning message in Claude Code console when binary is installed or updated
  - First install: `[claude-notifications] Installed v1.13.0`
  - Update: `[claude-notifications] Updated to v1.13.0`
  - Uses `systemMessage` JSON format for Claude Code hook response

### Technical
- Added `systemMessage` output to `hook-wrapper.sh` for user-visible notifications
- New E2E test for systemMessage output

## [1.12.0] - 2026-01-11

### Added
- **Automatic version-aware updates** - wrapper now checks if binary version matches plugin version
  - After Claude auto-updates plugin files, binary is automatically updated on next hook call
  - Compares `claude-notifications version` output with `plugin.json` version
  - Uses `--force` flag to replace outdated binaries
  - Fallback: if version check fails, still works based on file existence

### Technical
- Added version comparison logic to `hook-wrapper.sh`
- 4 new E2E tests for version checking (mismatch triggers update, match skips update, etc.)

## [1.11.0] - 2026-01-11

### Added
- **Auto-download after plugin auto-update** - binaries now download automatically when hook is first called
  - Previously: after Claude auto-updated the plugin, binary was missing and hooks failed
  - Now: `hook-wrapper.sh` detects missing binary and triggers download on first use
  - Zero downtime: if download fails, hooks exit gracefully without blocking Claude
  - POSIX-compatible wrapper works on macOS, Linux, and Windows (Git Bash)

### Technical
- New `bin/hook-wrapper.sh` - lazy binary download wrapper
- Updated `hooks/hooks.json` - all hooks now use wrapper
- 17 new E2E tests for hook-wrapper covering offline, mock, and real network scenarios

## [1.10.0] - 2026-01-10

### Added
- **`notifyOnTextResponse` config option** - notifications now arrive for text-only responses (e.g., extended thinking "Baked for 32s")
  - Default: `true` (enabled)
  - Set to `false` in config to disable notifications when Claude responds without using tools

### Fixed
- Fixed test flakiness on Go 1.25+ by cleaning up stale state files between test runs

## [1.9.0] - 2026-01-10

### Added
- **Windows CI tests** - install.sh now tested on all 3 platforms (macOS, Linux, Windows)
- **Binary execution verification** - installer now verifies downloaded binary actually runs (`--version` check)
- **Network error diagnostics** - detailed hints for DNS, SSL, timeout, and firewall issues
- **Graceful offline mode** - if GitHub is unreachable but binary exists, uses existing installation

### Improved
- **Cross-platform compatibility** for install.sh:
  - Windows-compatible `ping` syntax (`-n/-w` instead of `-c/-W`)
  - Portable temp directory (`${TMPDIR:-${TEMP:-/tmp}}`)
  - Proper `.bat` wrapper creation on Windows
  - Extended regex with `grep -E` for portability
- **E2E test coverage** - 35+ tests covering offline, mock server, and real network scenarios
- **Utility downloads are now non-blocking** - if sound-preview or list-devices fail, main install continues

### Fixed
- Fixed installer hanging when optional utility downloads fail
- Fixed checksum verification for cross-platform builds

## [1.8.0] - 2026-01-10

### Added
- **double-shot-latte compatibility** 🤝
  - Notifications are now automatically suppressed when running in background judge mode
  - Detects `CLAUDE_HOOK_JUDGE_MODE=true` environment variable set by [double-shot-latte](https://github.com/obra/double-shot-latte) plugin
  - Zero configuration required - just update the plugin and it works automatically
  - Other plugin developers can use the same mechanism to suppress notifications in background Claude instances

### Documentation
- Added **🤝 Plugin Compatibility** section to README
- Documented how other plugins can suppress notifications using `CLAUDE_HOOK_JUDGE_MODE=true`

## [1.7.2] - 2026-01-10

### Improved
- **Auto-update now always works** - `/claude-notifications-go:notifications-init` reliably updates binaries even from old cached plugins
  - Downloads latest `install.sh` directly from GitHub before running
  - Uses `--force` flag to replace existing binaries
  - Cross-platform temp directory (`$TMPDIR`, `$TEMP`, `/tmp` fallback)
  - Fixes: old cached plugins used outdated installer without utility download support

## [1.7.1] - 2026-01-10

### Fixed
- **Installer now downloads utility binaries** ([#14](https://github.com/777genius/agent-notifications/issues/14))
  - `sound-preview` and `list-devices` were missing after `/claude-notifications-go:notifications-init`
  - Installer script now downloads all three binaries
  - Creates proper symlinks for all utilities

## [1.7.0] - 2026-01-10

### Added
- **Audio device selection support** 🔊 (thanks @tkaufmann!)
  - Route notification sounds to a specific audio output device
  - New `audioDevice` config option in `notifications.desktop` section
  - New `list-devices` CLI tool to enumerate available audio devices
  - New `--device` flag for `sound-preview` utility

### Changed
- **Audio backend replacement** - Replaced `oto/v3` (beep/speaker) with `malgo` (miniaudio bindings)
  - Better cross-platform audio support
  - Native device enumeration and selection
  - More reliable playback on all platforms

### Fixed
- **Windows CI test failures** - Fixed `.exe` extension handling in cross-platform tests
- **Memory safety** - DeviceID now properly copied instead of storing pointer to freed memory
- **Player state check** - Play() now returns error if player is already closed
- **WaitGroup race condition** - Added `closing` flag to prevent race between Close() and playSoundAsync()
- **CI test resilience** - Audio tests now skip gracefully in CI environments without audio backend

## [1.6.6] - 2026-01-10

### Fixed
- **Ghost notifications after 60 seconds** 👻 ([#11](https://github.com/777genius/agent-notifications/issues/11))
  - `idle_prompt` hook was firing 60 seconds after `PreToolUse(AskUserQuestion)`
  - This caused duplicate "Question" notifications with delay
  - Now Notification hook only responds to `permission_prompt`, ignoring `idle_prompt`
  - `AskUserQuestion` is already covered by PreToolUse hook (instant notification)

## [1.6.5] - 2025-12-31

### Fixed
- **Proper Unicode handling for multibyte characters** 🌍 (thanks @patrick-fu!)
  - Text truncation now uses rune count instead of byte count
  - Emoji, CJK, Cyrillic and other multibyte characters no longer get cut mid-character
  - `truncateText` and `extractFirstSentence` work correctly with international text

## [1.6.4] - 2025-12-31

### Fixed
- **CI tests now pass in GitHub Actions** 🧪
  - `TestGetGitBranch_RealRepo` failed in CI due to detached HEAD from PR checkout
  - Now uses isolated temporary git repository with known branch name
  - Added `TestGetGitBranch_DetachedHead` to verify empty string for detached HEAD

## [1.6.3] - 2025-12-26

### Fixed
- **Fixed fallback logic in content lock** 🔒
  - v1.6.2 had a bug: when lock was busy, code still proceeded without lock
  - Now correctly exits when another process holds the lock
  - Only uses fallback on actual errors (e.g., /tmp unavailable)

## [1.6.2] - 2025-12-26

### Fixed
- **Race condition in content-based deduplication** 🔒
  - Stop and Notification hooks were running simultaneously, both passing duplicate check
  - Added shared content lock to serialize duplicate check and state update
  - Now only one hook can check and save notification state at a time
  - Prevents duplicate notifications when different hooks fire near-simultaneously

## [1.6.1] - 2025-12-26

### Fixed
- **Version numbers no longer break sentence extraction** 🔧
  - Text like "Бинарник v1.6.0 установлен!" was incorrectly cut at "v1."
  - Now correctly handles version numbers, decimals, IP addresses
  - Dots after digits are no longer treated as sentence endings

## [1.6.0] - 2025-12-26

### Added
- **Folder name in notification titles** 📁
  - Notification titles now show the project folder name
  - Format: `✅ Completed [session-name] main my-project`
  - Helps identify which project the notification is from

- **Content-based duplicate detection** 🔇
  - Prevents duplicate notifications with similar text within 3 minutes
  - Normalizes messages (ignores trailing dots, case differences)
  - Example: "Completed" and "Question" with same text won't both show
  - Fixes issue where different hooks sent near-identical notifications

## [1.5.0] - 2025-12-25

### Added
- **Git branch name in notifications** 🌿
  - Notification titles now show the current git branch
  - Format: `✅ Completed [session-name] main`
  - Only shown when working in a git repository

## [1.4.2] - 2025-12-24

### Fixed
- **Click-to-focus now works on macOS Sequoia (15.x)** 🎯
  - Removed `-sender` option that was conflicting with `-activate`
  - Trade-off: notifications no longer show custom Claude icon
  - Click-to-focus now reliably activates terminal window

## [1.4.1] - 2025-12-24

### Fixed
- Skip terminal-notifier integration test in CI (no NotificationCenter available)

## [1.4.0] - 2025-12-24

### Added
- **Click-to-focus notifications on macOS** 🎯
  - Clicking a notification activates your terminal window
  - Auto-detects terminal app (Warp, iTerm, Terminal, kitty, Alacritty, etc.)
  - Uses `terminal-notifier` under the hood
  - Enable with `"clickToFocus": true` in desktop config (enabled by default)
  - Manual override: `"terminalBundleID": "com.your.terminal"`

- **Claude icon in notifications** 🤖 *(removed in 1.4.2 due to macOS Sequoia conflict)*
  - Custom Claude icon displayed on the left side of macOS notifications
  - Auto-creates `ClaudeNotifications.app` on first notification
  - ⚠️ Removed in v1.4.2: `-sender` option conflicted with click-to-focus on macOS 15.x

### Changed
- **Shorter notification titles**
  - `✅ Task Completed` → `✅ Completed`
  - `🔍 Review Completed` → `🔍 Review`
  - `❓ Claude Has Questions` → `❓ Question`
  - `📋 Plan Ready for Review` → `📋 Plan`

### Technical
- Terminal bundle ID detection via `__CFBundleIdentifier` and `TERM_PROGRAM`
- ~~Uses `-sender com.claude.notifications` for reliable icon display~~ (removed in 1.4.2)

## [1.3.0] - 2025-12-24

### Added
- **Lark/Feishu webhook support** - New webhook preset for Lark (飞书) notifications
  - Interactive card format with colored headers based on notification status
  - Supports all notification types (Task Complete, Review Complete, Question, Plan Ready)
  - Wide screen mode for better readability
  - Session ID included in notifications
  - Add `"preset": "lark"` to webhook configuration to enable

## [1.2.1] - 2025-12-14

### Fixed
- **Webhook notifications never sent** ([#6](https://github.com/777genius/agent-notifications/issues/6))
  - `Shutdown()` now waits for in-flight HTTP requests to complete before exit
  - Added `defer webhookSvc.Shutdown(5s)` to `HandleHook()` for graceful shutdown
  - Previously: `cancel()` was called immediately, interrupting HTTP requests
  - Now: `cancel()` is only called after completion or on timeout

### Added
- E2E test `TestE2E_WebhookGracefulShutdown` - deterministic graceful shutdown verification
- Unit tests for `Shutdown()` + `SendAsync()` combination
- Updated `webhookInterface` to include `Shutdown(timeout)` method

## [1.2.0] - 2025-11-03

### Added
- **Subagent notification control** - New config option `notifyOnSubagentStop`
  - Prevents premature "Completed" notifications when Task agents (subagents) finish
  - Main Claude session continues working without distracting notifications
  - Default: `false` (notifications disabled for subagents)
  - Users can enable via `"notifyOnSubagentStop": true` in config if desired
  - Fixes issue where Plan/Explore agents triggered completion notifications while Claude was still thinking

### Changed
- SubagentStop hook now checks config before sending notifications
- Split SubagentStop and Stop hook handling for better control

### Technical Details
- Added `NotifyOnSubagentStop` boolean field to `NotificationsConfig` struct
- Updated hook handler in `internal/hooks/hooks.go` to respect config setting
- Added comprehensive tests for both enabled and disabled states
- All existing tests pass with new functionality

## [1.1.2] - 2025-10-25

### Fixed
- **Volume control on macOS** 🔊
  - Replaced `effects.Volume` with `effects.Gain` for reliable volume control
  - Volume settings (e.g., 30%) now work correctly on macOS
  - Simplified volume conversion logic (linear instead of logarithmic)
  - Affects both notification sounds and `sound-preview` utility
  - All tests passing with new implementation
- **GitHub Actions build step** - Windows builds now work correctly
  - Added `shell: bash` to build step for all platforms
  - Resolved PowerShell syntax error preventing Windows builds from completing

### Changed
- Simplified `volumeToGain()` function - removed complex logarithmic calculations
- Updated documentation in code to reflect linear gain formula: `output = input * (1 + Gain)`

## [1.1.1] - 2025-10-25

### Fixed
- **Missing sound-preview binary** - fixes `/notifications-settings` sound preview
  - Added `sound-preview` utility to build system
  - Now built for all platforms (darwin, linux, windows)
  - Included in GitHub Releases
  - Supports interactive sound preview during settings configuration
  - Handles MP3, WAV, FLAC, OGG, AIFF formats

## [1.1.0] - 2025-10-25

### Added
- **New notification type: API Error 401** 🔴
  - Detects authentication errors when OAuth token expires
  - Shows "🔴 API Error: 401" with message "Please run /login"
  - Triggered when both "API Error: 401" and "Please run /login" appear in assistant messages
  - Priority detection (checks before tool-based detection)
  - Added comprehensive tests for API error detection

### Improved
- **Binary size optimization** - 30% smaller release binaries
  - Production builds now use `-ldflags="-s -w" -trimpath` flags
  - Binary size reduced from ~10 MB to ~7 MB per platform
  - Faster download times for users (5 seconds instead of 8 seconds)
  - Better privacy (no developer paths in binaries)
  - Deterministic builds across different machines
  - Development builds unchanged (still include debug symbols)

### Changed
- Updated notification count from 5 to 6 types in README
- All tests passing with new features

## [1.0.3] - 2025-10-24

### Fixed
- Critical bug in duration calculation ("Took" time in notifications)
  - User text messages were not being detected in transcript parsing
  - `GetLastUserTimestamp` now correctly parses string content format
  - Duration now shows accurate time (e.g., "Took 5m" instead of "Took 2h 30m")
  - Tool counting now accurate (prevents showing inflated counts like "Edited 32 files")
- Added custom JSON marshaling/unmarshaling for `MessageContent` to handle both string and array content formats

### Technical Details
- Fixed `pkg/jsonl/jsonl.go`: Added `ContentString` field and custom `UnmarshalJSON`/`MarshalJSON` methods
- User messages with `"content": "text"` format now properly parsed (previously only array format worked)
- All existing tests pass + added new tests for string content parsing

## [1.0.2] - 2025-10-23

### Added
- Linux ARM64 support for Raspberry Pi and other ARM64 Linux systems (#2)
  - Native ARM64 runner (`ubuntu-24.04-arm`) for reliable builds
  - Full audio and notification support via CGO
  - Automatic binary download via `/claude-notifications-go:notifications-init` command

### Fixed
- Webhook configuration validation now only runs when webhooks are enabled (#1)
  - Previously caused "invalid webhook preset: none" error even with webhooks disabled
  - Preset and format validation now conditional on `webhook.enabled` flag

### Changed
- Documentation updates for clarity and platform-specific instructions

## [1.0.1] - 2025-10-22

### Added
- Windows ARM64 binary support
- Windows CMD and PowerShell compatibility improvements

### Fixed
- Plugin installation and hook integration issues
- Plugin manifest command paths
- POSIX-compliant OS detection for better cross-platform support

## [1.0.0] - 2025-10-20

### Added
- Initial release of Claude Notifications plugin
- Cross-platform desktop notifications (macOS, Linux, Windows)
- Smart notification system with 5 types:
  - Task Complete
  - Review Complete
  - Question
  - Plan Ready
  - Session Limit Reached
- State machine analysis for accurate notification detection
- Webhook integrations (Slack, Discord, Telegram, Custom)
- Enterprise-grade webhook features:
  - Retry logic with exponential backoff
  - Circuit breaker for fault tolerance
  - Rate limiting with token bucket algorithm
- Audio notification support (MP3, WAV, FLAC, OGG, AIFF)
- Volume control (0-100%)
- Interactive setup wizards
- Two-phase lock deduplication system
- Friendly session names
- Pre-built binaries for all platforms
- GitHub Releases distribution

### Fixed
- Error handling improvements across webhook and notifier packages
- Data race in error handler
- Question notification cooldown system
- Cross-platform path normalization

[1.0.2]: https://github.com/777genius/agent-notifications/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/777genius/agent-notifications/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/777genius/agent-notifications/releases/tag/v1.0.0
