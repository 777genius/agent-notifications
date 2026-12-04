#!/bin/bash
# UserPromptSubmit runs on every prompt. The wrapper must never wait for a
# download or an update on that hook, and must not run the binary off macOS.
set -eu
src=$(cd "$(dirname "$0")" && pwd)
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT

version=9.9.9
log="$root/binary.log"
marker="$root/install-ran"

fixture() {
    local name=$1 binary=$2
    local plugin="$root/$name"
    mkdir -p "$plugin/bin" "$plugin/.claude-plugin"
    cp "$src/hook-wrapper.sh" "$plugin/bin/hook-wrapper.sh"
    printf '{"version":"%s"}\n' "$version" > "$plugin/.claude-plugin/plugin.json"
    printf '#!/bin/sh\n# agent-notifications-managed-writer-protocol-v1\n: > "%s"\n' "$marker" > "$plugin/bin/install.sh"
    chmod 700 "$plugin/bin/install.sh"
    if [ -n "$binary" ]; then
        printf '#!/bin/sh\necho "$*" >> "%s"\ncase "$1" in version) echo "claude-notifications v%s";; esac\n' "$log" "$binary" > "$plugin/bin/claude-notifications"
        chmod 700 "$plugin/bin/claude-notifications"
    fi
    printf '%s' "$plugin"
}

stub_uname() {
    mkdir -p "$root/uname-$1"
    printf '#!/bin/sh\ncase "$1" in -s) echo %s;; -m) echo arm64;; esac\n' "$1" > "$root/uname-$1/uname"
    chmod 700 "$root/uname-$1/uname"
}
stub_uname Darwin
stub_uname Linux

run_hook() {
    local plugin=$1 os=$2
    : > "$log"; rm -f "$marker"
    HOME="$root/home" XDG_CACHE_HOME="$root/cache" CN_PRODUCT=claude \
        PATH="$root/uname-$os:$PATH" /bin/sh "$plugin/bin/hook-wrapper.sh" handle-hook UserPromptSubmit </dev/null >/dev/null 2>&1
}

fail() { echo "FAIL: $*" >&2; exit 1; }

# No binary yet: the hook must not start an install.
plugin=$(fixture missing "")
run_hook "$plugin" Darwin || fail "missing binary: wrapper must exit 0"
[ ! -e "$marker" ] || fail "missing binary: UserPromptSubmit started an install"

# Outdated binary: the hook must not start an update or run the hook on it.
plugin=$(fixture outdated "1.0.0")
run_hook "$plugin" Darwin || fail "outdated binary: wrapper must exit 0"
[ ! -e "$marker" ] || fail "outdated binary: UserPromptSubmit started an update"
! grep -q 'handle-hook' "$log" || fail "outdated binary: hook ran on a stale binary"

# Not macOS: nothing to capture, the binary must not run the hook.
plugin=$(fixture linux "$version")
run_hook "$plugin" Linux || fail "linux: wrapper must exit 0"
! grep -q 'handle-hook' "$log" || fail "linux: hook ran off macOS"

# Control: a current binary on macOS does run the hook.
plugin=$(fixture current "$version")
run_hook "$plugin" Darwin || fail "current binary: wrapper must exit 0"
grep -q 'handle-hook UserPromptSubmit' "$log" || fail "current binary: hook did not run on macOS"

echo "PASS: UserPromptSubmit wrapper guards"
