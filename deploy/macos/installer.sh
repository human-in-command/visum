#!/bin/sh
# macOS: copies the launchd agents into ~/Library/LaunchAgents, pointing them at the standalone `visum` binary.
# LOADS NONE OF THEM (same rule as deploy/linux-systemd/installer.sh): enabling is a switch the owner decides. Then, for each:
#     launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.assistant.collecte.plist
#     (then local.assistant.teams.plist, local.assistant.sauvegarde.plist and local.assistant.sante.plist)
# Stop: launchctl bootout gui/$(id -u)/local.assistant.collecte (same for teams, sauvegarde, sante).
# Re-running rewrites the plists (hand-added EnvironmentVariables are lost); a loaded agent needs bootout, then bootstrap.
# No Python is needed. Binary lookup: VISUM_BIN=/path/to/visum sh installer.sh to force one; otherwise
# ~/.local/bin/visum, /usr/local/bin/visum, /opt/homebrew/bin/visum, then `visum` in PATH (the first executable one).
# Install or update the binary with: python3 tools/update_runtime.py --binary
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)

visum=${VISUM_BIN:-}
if [ -z "$visum" ]; then
    for candidate in "$HOME/.local/bin/visum" /usr/local/bin/visum /opt/homebrew/bin/visum "$(command -v visum 2>/dev/null || true)"; do
        if [ -n "$candidate" ] && [ -x "$candidate" ]; then
            visum=$candidate
            break
        fi
    done
fi
if [ -z "$visum" ] || [ ! -x "$visum" ]; then
    echo "visum binary not found: install it (python3 tools/update_runtime.py --binary, or a release binary renamed to visum in ~/.local/bin), or give VISUM_BIN=/path/to/visum" >&2
    exit 1
fi
# launchd cannot resolve a relative path in ProgramArguments
case "$visum" in
    /*) ;;
    *) echo "visum path must be absolute (starting with /), got: $visum (give VISUM_BIN=/path/to/visum)" >&2; exit 1 ;;
esac

state="$HOME/.local/state/assistant"
logs="$state/journaux"
for path in "$visum" "$logs"; do
    case "$path" in
        *'&'*|*'<'*|*'>'*|*'|'*) echo "unsupported path (contains & < > or |): $path" >&2; exit 1 ;;
    esac
done

# configuration and state folders, reserved to the owner (as on Linux)
mkdir -p "$HOME/.config/assistant" "$HOME/.config/m365" "$logs" "$HOME/.local/state/m365"
chmod 700 "$HOME/.config/assistant" "$HOME/.config/m365" "$state" "$logs" "$HOME/.local/state/m365"

target="$HOME/Library/LaunchAgents"
mkdir -p "$target"
existing=
for name in collecte teams sauvegarde sante; do
    if [ -e "$target/local.assistant.$name.plist" ]; then
        existing=1
    fi
done
if [ -n "$existing" ]; then
    echo "warning: existing plists are rewritten: any EnvironmentVariables added by hand (VISUM_CLIENT_KEY for instance) are lost; add them again." >&2
    echo "warning: a loaded agent keeps its old definition until: launchctl bootout gui/$(id -u) <plist>, then launchctl bootstrap gui/$(id -u) <plist>" >&2
fi
for name in collecte teams sauvegarde sante; do
    f="local.assistant.$name.plist"
    sed -e "s|@VISUM@|$visum|g" -e "s|@LOGS@|$logs|g" "$here/$f" > "$target/$f"
    chmod 644 "$target/$f"
    if command -v plutil >/dev/null 2>&1; then
        plutil -lint -s "$target/$f"
    fi
    echo "copied: $target/$f"
done
echo "visum: $visum"
echo "agents copied; nothing is loaded or started (launchctl bootstrap gui/\$(id -u) <plist> to enable)."
