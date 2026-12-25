[Back to README](../README.md)

# Installation

## Gemini availability

The public installer selects a release from the [platform channels](PLATFORM_RELEASE_CHANNELS.md). Gemini CLI is available on macOS amd64/arm64, Linux amd64/arm64 and Windows amd64. Rerun setup once to adopt a normal Claude marketplace's platform channel.

## Local installer preview (macOS)

From a clean checkout, open a terminal and run:

```bash
make preview-installer
# Optional line prompts and a custom reusable cache:
make preview-installer PREVIEW_ARGS='--plain --state-dir /path/to/private-TEST-cache'
# Show technical preparation and bootstrap diagnostics:
BOOTSTRAP_VERBOSE=1 make preview-installer
# Use an explicitly installed Gemini CLI in the TEST profile:
make preview-installer PREVIEW_ARGS='--gemini-cli /absolute/path/to/gemini'
```

This builds the committed source and its real portable package into a private
reusable TEST cache, then runs the installer with fresh HOME, working directory
and client profiles. It discovers the actual Claude, Codex, OpenCode and Gemini
executables before creating the private PATH. Missing CLIs remain absent;
incompatible CLI capabilities are reported by the real installer. The optional
`--gemini-cli` override selects a real executable for this preview only.
Native Claude installations use a private local copy of the installed executable
to avoid launch delays on external disks. SHA256 and the macOS signature are
verified; logs retain both the installed path and the TEST execution path.
Select the clients, then review and confirm the plan. Use `--plain` for line prompts.

Preparation shows a spinner with the current stage in a capable terminal.
`--plain`, `NO_COLOR` and `TERM=dumb` use concise stage lines. Build output,
source identities, executable paths and snapshot details stay in the retained
TEST profile's `preparation.log`; the final output prints its location even if
preparation fails or is cancelled. Set exactly `BOOTSTRAP_VERBOSE=1` to show
those details and the bootstrap diagnostics. The spinner stops before client
selection begins.

Python 3.9+, Go and macOS signing/sandbox tools are required. `gh` downloads the
latest signed public helper and verifies its published checksum; alternatively
pass `--native-zip /path/to/ClaudeNotifier.app.zip`. `--binary /path/to/binary`
skips the main build only when its supported source provenance matches clean HEAD.
Go still builds optional sound/device utilities from the exact committed source
and builds the portable package from that source and the verified binary.

Real CLI proxies permit only version checks and the installer's exact local
plugin registration/listing commands. They deny CLI network access, Keychain and
host credential/profile reads. Git acquisition of this repository is redirected
to a private bare snapshot of the same commit; finite release downloads resolve
to the candidate binary, native helper, real portable zip, optional utilities
and checksum manifest.
Unexpected downloads and CLI commands fail. The native installer runs outside
the CLI sandbox so it can perform its normal macOS app registration.

This previews installation only. It does not launch an agent/model session or
verify notification delivery or release qualification. Source proof, acquisition
and real CLI command logs remain in the printed TEST directory, along with all
profiles and native app registrations. Keep that directory until its TEST
registration has been inspected and safely removed. No automatic deletion occurs.
Use `--state-dir /path/to/private-TEST-cache` to reuse your own mode-700 cache.

## Prerequisites

- Install the selected agent CLIs first. The installer does not impose CLI version minimums, maximums or exact-version allowlists. Tested versions and platform limitations are documented separately in the [OpenCode guide](opencode-notifications.md) and [Gemini guide](gemini-notifications.md).
- `curl`, Bash, and a working `python3` or `node` on `PATH` for installer metadata and checksum validation. A Windows Store Python stub is not sufficient.
- Git for Claude marketplace setup, `tar` for Codex bundles, and `unzip` for the macOS desktop helper.
- **Windows users:** Git Bash (included with [Git for Windows](https://git-scm.com/download/win)). Do not use WSL for a native Windows installation.
- Python is additionally needed for optional iTerm2 exact tab/pane targeting; Node.js can satisfy the installer requirement but cannot replace the iTerm2 Python API.

### Quick Install (Recommended)

Prefer a guided setup? [Open the installation guide](https://777genius.github.io/agent-notifications/#install) to choose your agents, OS and task.

The short setup loader handles release lookup and validation internally, then downloads the installer from its qualified immutable source snapshot. Run it and choose Claude, Codex, OpenCode, Gemini CLI, Qoder, Cursor CLI, Pi, or a combination:

```bash
(set -o pipefail; curl -fsSL https://agent-notifications.com/install.sh | bash)
```

> Windows users: open Git Bash from the Start menu and run this command there. Do not run the `curl ... | bash` command from PowerShell or Windows Terminal if `bash` opens WSL, because that targets Linux paths and binaries instead of Windows.

For automation or terminals without a controlling TTY, choose explicitly and preserve download failures in the exit status:

```bash
(set -o pipefail; curl -fsSL https://agent-notifications.com/install.sh | bash -s -- --product codex)
```

Use `claude`, `codex`, or `both` for Claude/Codex. The other product IDs are `opencode`, `gemini`, `qoder`, `cursor` and `pi`. The selected host CLI must already be on `PATH`; this installs notifications only. Cursor uses the agent CLI launcher, and supports qualified Linux amd64, macOS arm64 and Windows amd64 hosts; [profile authority and filesystem requirements](cursor-notifications.md) still apply.

The common Cursor/Qoder/Pi flow is available in [platform release v1.50.0](PLATFORM_RELEASE_CHANNELS.md). The public loader selects the published channel for the target OS and architecture; editing or copying a command does not upgrade an older channel's capabilities.

Select agents together in the guided setup, or pass one comma-separated list to the common loader:

```bash
(set -o pipefail; curl -fsSL https://agent-notifications.com/install.sh | bash -s -- --products codex,qoder,cursor --desktop)
```

The loader downloads and validates one installer, then applies each selected integration through its own lifecycle. UAP manages Qoder's native package and Cursor's qualified Stop observer; shared settings and runtime writes remain coordinated. Cursor keeps its selected CLI and physical profile authority throughout its operation. A client failure can leave successful clients installed; the overall command reports incomplete setup. Follow the saved recovery command for failed activation instead of reinstalling successful clients.

`--desktop` and `--webhook` apply to each selected OpenCode/Gemini/Qoder/Cursor/Pi integration, with consent saved independently. `--desktop` selects desktop only, `--webhook` selects webhooks only, and both select both channels. Configure webhook URLs separately. Fresh installs default to desktop on and webhooks off. Updates without channel flags preserve each selected agent's complete saved decision, including both channels off. Use `--desktop=false --webhook=false` to disable those channels explicitly while retaining the integration. `--skip-agent-notify` skips notification-tool setup for selected Claude/Codex clients and skips the selected Cursor integration for this run. Existing registrations and consent remain unchanged; Qoder, OpenCode, Gemini and Pi are unaffected. Single-agent commands and `--product both` remain supported.

Add `,pi` or use `--product pi --desktop` for Pi. Install its official standalone
CLI first; Windows npm shims are not supported. Pi uses the same common installer,
with separate desktop/webhook consent and local-TUI sound/click behavior.
[Pi installation, configuration and lifecycle](pi-notifications.md).

The installer shows recent safe checkpoints for each selected client above its live
status, including its current operation and elapsed waiting time. Saved registration remains distinct from completed setup; a timeout or
failed activation keeps that distinction visible. The bottom status shows the
current stage and observed client counts. Resizing reduces history first; very
small terminals switch to plain output.

Use `--activity compact` (the default), `--activity expanded` to also print the
bounded session history at completion, or `--activity off` to hide history.
`--activity-limit 1` through `16` controls visible checkpoints per client when
space permits. These options require an installer with presentation support;
an older pinned release reports a compatibility error before installation.
`--ui plain`, `NO_COLOR`, `TERM=dumb`, redirected output and `BOOTSTRAP_VERBOSE=1`
use append-only text. Activity contains fixed checkpoint labels; detailed stage
output stays in the private diagnostic log. Observers stop before a prompt reads
input, and setup success does not verify notification delivery.

After installation:

- **Claude:** restart Claude. Optionally run `/claude-notifications-go:settings` to configure sounds.
- **Codex:** start Codex, run `/hooks`, then review and trust the installed hooks. The installer registers them automatically; no JSON editing or manual registration command is needed. Trust approval remains yours.
- **Both:** complete both steps above.
- **Qoder:** install the Qoder CLI and make `qoder` or `qodercli` available on `PATH`, then restart Qoder after installation. [Native setup and limits](QODER.md).
- **Cursor CLI:** restart the selected agent CLI to load its Stop observer. Cursor IDE is outside this integration. [Qualified hosts and limits](cursor-notifications.md).
- **Gemini CLI:** restart Gemini to reload its hooks. [Setup and limits](gemini-notifications.md).
- **Pi:** restart Pi or run `/reload` to load the native extension. [Modes, sound and terminal focus](pi-notifications.md).
- **OpenCode:** restart OpenCode to load its global plugin. On Mac, explicitly grant notification permission. OpenCode bootstrap requires release v1.46.0 or newer; see [OpenCode setup, channels and limits](opencode-notifications.md).

When the selected release supports the portable wizard, the installer also registers the
`agent-notifications` MCP server and `agent-notifications` skill for the selected Claude/Codex clients. Restart each selected client
and open a new session before checking its MCP tools. The agent can call `notify` during a
task, not only after a Stop hook. Check the read-only `notification_status` first:
when `navigation.capability` is `eligible`, prefer `navigation: "required"` to keep
the configured return to the chat, including for informational notifications.
Eligibility uses this call's client context and configuration; it does not verify
that the app, profile or chat can actually open. Use `navigation: "none"` only for
an alert that does not need a return to the chat, including setups without a desktop
route. Never silently downgrade a request that requires a return to the chat.
`notify` returns `submitted` when the OS accepted the request, which does not prove
that a banner was visible or the chat opened.
Desktop notification permission and a visible test send must be checked separately.

The installer distinguishes saved registration, failed activation and activation
that was not started. If setup fails, keep the selected profile and the private
log if `Diagnostics` reports a path. Native Windows persistence is currently
unavailable; logging failures are reported separately.
Follow its single next action after resolving the
cause; a saved activation command uses the acquired package. `--skip-agent-notify`
is an explicit hooks-only choice and does not remove an existing MCP installation.
Automatic setup keeps absent MCP clients off when an existing managed portable installation or MCP binding is detected. Skipping setup alone does not record a permanent per-client opt-out.
Use an explicit `--agent-notify` request to add that client later.
An interrupted installation made by an older UAP release may have a schema 3 directory
journal without ownership proof. A newer installer stops with `recovery_required` and
preserves its files for manual inspection; do not delete that journal to force a retry.

Codex requires a published stable plugin release v1.42.0 or newer. The installer downloads matching source and binaries, respects `CODEX_HOME`, and keeps a permanent runtime copy there. It reports an error if no supported release is published yet.

> If installation fails, use [manual Claude installation](#manual-install) or [manual Codex registration](CODEX.md#manual-codex-registration), depending on the product.

### Manual Install

<details>
<summary>Step-by-step installation inside Claude (if bootstrap doesn't work)</summary>

Run these slash commands in the Claude chat, not in your system terminal:

```text
# 1) Add marketplace
/plugin marketplace add 777genius/agent-notifications
# 2) Install plugin
/plugin install claude-notifications-go@claude-notifications-go
# 3) Restart Claude
# 4) Download binary
/claude-notifications-go:init
# 5) (Optional) Configure sounds and settings
/claude-notifications-go:settings
```

> **Compatibility:** `claude-notifications-go` is the frozen Claude marketplace,
> plugin, and command namespace. The public product is **Agent Notifications**, but changing
> these technical identifiers breaks existing installations and updates. See
> [Claude plugin identity compatibility](CLAUDE_PLUGIN_IDENTITY.md).

</details>

> Having issues with installation? See [Troubleshooting](troubleshooting.md).

### Updating

Run the [secure install command](#quick-install-recommended) again and choose the product(s) you want to update.

For OpenCode, rerun with explicitly chosen desktop/webhook flags; the idempotent install action updates the registered runtime. Restart OpenCode. For Claude, restart Claude. For Codex, restart Codex and inspect `/hooks`; changed hook definitions may need trust approval again. The installer refreshes the Codex runtime and registration automatically. Existing foreign hooks and shared settings in the file selected by `config path` are preserved.

<details>
<summary>Manual Claude update (if bootstrap didn't work)</summary>

Claude also periodically checks for plugin updates automatically. Binaries are updated on the next hook invocation when a version mismatch is detected.

To update manually via Claude UI:

1. Run `/plugin`, select **Marketplaces**, choose `claude-notifications-go`, then select **Update marketplace**
2. Select **Installed**, choose `claude-notifications-go`, then select **Update now**

If the binary auto-update didn't work (e.g. no internet at the time), run `/claude-notifications-go:init` to download it manually. If hook definitions changed in the new version, restart Claude to apply them.

</details>

### Uninstalling

**OpenCode:** use the installer's printed **Remove** command, then restart OpenCode. On Windows it runs a temporary executable copy so the managed `.exe` can be deleted; on macOS/Linux it invokes the installed executable directly. Removal revokes its consent before deleting owned files and preserves other consumers. [Detailed removal/recovery commands](opencode-notifications.md#change-channels-remove-or-recover).

**Claude:**

```text
/plugin uninstall claude-notifications-go@claude-notifications-go
```

Optionally also remove the marketplace registration: `/plugin marketplace remove claude-notifications-go`.

**Codex:** remove the hooks and runtime registered by this installer manually. Use the same Codex home selected during setup: the explicit `--codex-home` path, otherwise `CODEX_HOME`, otherwise `~/.codex` (`%USERPROFILE%\.codex` on Windows). In that directory, delete only this installer's entries from `hooks.json`, then remove the `claude-notifications-go` directory. Preserve hooks registered for other tools.

**Configuration:** uninstalling does not delete your saved settings. Run `agent-notifications config path` to find the active file, and remove it yourself if you no longer want it.

### Reading the installation result

The installer ends with a summary for the selected agents. Installed means that
registration succeeded; it does not confirm notification delivery. Restart the
agents, review and trust Codex entries with `/hooks`, and send a test notification.
If a notification does not arrive, check OS permissions and notification settings.
Skipped agent-notify setup is reported separately from installed automatic hooks.
Failed stages show a compact cause and retain earlier stage output in a private
durable log outside `TMPDIR` on POSIX systems. The default
`agent-notifications-installer-diagnostics` directory sits beside the managed
control root, allowing fresh installation to provision its own transaction state.
Its parent directory has mode 0700
and the log has mode 0600. Native Windows diagnostic persistence is currently
unavailable because this adapter does not verify private Windows ACLs; it reports
that limitation without saving raw output or advertising a log path. Each retained
stream holds at most 64 KiB, with an explicit truncation marker;
the session log is bounded to 2 MiB. Read the existing log for details without
running installation again. `BOOTSTRAP_VERBOSE=1` displays printable diagnostic
details at the end of a requested install. If logging fails, the installer reports
that limitation and keeps raw command output out of the default display.

### Restore a pruned Claude cache

The bootstrap installer checks for managed files lost when Claude prunes an old
versioned plugin cache. If exact recovery is possible, interactive setup offers
to restore those files before preparing the normal installation plan. Declining
leaves the installation unchanged. Explicit noninteractive installation performs
the same repair automatically. Existing files with changed content or permissions remain conflicts, except
for the exact Linux/amd64 Claude marketplace reinstall signature: a missing
owned Linux executable together with the shipped macOS placeholder launcher;
a byte-identical plugin SKILL.md that was reset from private 0600 to 0644 may
also be restored. Only ledger-owned files in a versioned Claude cache are
eligible, with verified recovery bytes and transactional checks. All other
changes remain conflicts; repair never resets configuration.
If the read-only repair preview cannot complete, bootstrap leaves the decision
to the normal installer's existing validation, reinstall and journal recovery.
Failures after repair starts stop setup instead of being ignored.

Recovery uses matching owned copies or verified payloads retained outside the
Claude cache by newer installers. The payloads are optional support, not another
installation or a policy source. Native application links require the recorded
native generation to remain intact. An older installation without an exact copy
or retained payload still requires recovery from a trusted matching package;
the installer does not bypass its fingerprint check.

To run only this repair, using an installed helper that supports it:

```sh
claude-notifications setup-products repair-cache
# Explicit unattended repair, with the same identity checks:
claude-notifications setup-products repair-cache --yes
```

This restores the existing integrations. Removing a fully abandoned consumer is
a separate operation described below.

### Recover an entirely absent installer consumer

Ordinary install and removal remain strict about every managed asset. For an
abandoned secondary runtime, use the exact consumer ID, physical runtime root,
installation ID and positive generation from that installation's ownership
record. A missing registration alone does not establish an orphan. Keep retained
assets intact and preview first.

If a Codex profile folder was deleted (for example a temporary `CODEX_HOME` under
`/tmp`), let the installer find it and print the exact preview command:

```sh
claude-notifications internal-install-runtime --list-missing-profiles
```

The list is read-only and accepts only `--control-root ABS` and `--json`. It shows
Codex profiles whose runtime folder and registration are both missing. A profile on
an unmounted drive looks the same: reconnect the drive instead of recovering it.
Several missing profiles do not block each other, but each one is recovered
separately: run the printed preview, repeat it without `--dry-run`, then list
again, because every recovery changes the generation. The installation works again
after the last one.
On Windows the printed commands use PowerShell syntax.

When you upgrade from a release without this command, the refused installer prints
it with the full path of a saved copy of the new release (in the user cache, under
`agent-notifications/recovery`). Rerun the installer after recovering; the copy can
then be deleted.

If a recovery was interrupted and another missing profile has partly reappeared
since, `--recover-pending` refuses with that profile's path. Move the reappeared
folder aside, run `--recover-pending` again, then list the remaining profiles.

A direct MCP registration whose `config.toml` was in a deleted folder does not
break the installation and is not listed. Once the installation is healthy, remove
it with `setup-notifications remove`, passing the recorded config path, runtime
root, command and current generation. This recreates the config's parent folder
with an empty lock file, which you can delete afterwards. If a skill copy was
registered together with that config, `remove` refuses because the recorded copy
is gone too; the leftover record is harmless and can stay.

The full form of the command is:

```sh
claude-notifications internal-install-runtime --recover-orphan-consumer \
  --consumer 'codex:/absolute/TEST/codex/hooks.json' \
  --runtime-root /absolute/TEST/codex/claude-notifications-go \
  --control-root /absolute/TEST/config/agent-notifications \
  --expected-installation-id INSTALLATION_ID --expected-generation 18 \
  --dry-run --json
```

After inspecting the bounded result, repeat the same command without `--dry-run`.
The transaction removes only that consumer's absent runtime file ownership; it
preserves retained consumers and policy, and never deletes or recreates payload
or the separately recorded sibling registration. Any surviving registration,
changed retained asset, stale generation or unsupported ownership is a conflict.
Use `setup-notifications status --control-root ABS --json` before and after.
Preview and status are read-only and do not execute native qualification probes.
Recovery has a three-minute deadline and cannot combine with ordinary installer
flags, native purge, refresh or relocation. There is no force/hash bypass.

An interrupted transaction is a separate explicit operation:

```sh
claude-notifications internal-install-runtime --recover-pending --control-root ABS --json
claude-notifications internal-install-runtime --rollback-pending --control-root ABS --json
```

Select one pending operation; do not add orphan selection, stage or target flags.
Pending modes require an existing private managed control root, valid ownership
and an existing transaction journal and permanent locks. An installation with no
pending journal is refused without creating locks or changing its generation.
The durable journal supplies its own before/after fences, so these modes do not
accept an orphan generation or consumer. Rollback restores ownership metadata,
not missing payload, and can leave status invalid. If replay detects reappearance
or retained corruption, preserve the marker and inspect the conflict; never
remove the marker manually or combine pending replay with a new orphan decision.
