#!/bin/sh

set -eu

HOME_DIR="${HOME:?HOME is not set}"
BIN_DIR="$HOME_DIR/.local/bin"
CONFIG_DIR="$HOME_DIR/.config/csu-dk"
DATA_DIR="$HOME_DIR/.local/share/csu-dk"
STATE_DIR="$HOME_DIR/.csu_dk"

case "$(uname -s)" in
    Darwin)
        PLIST="$HOME_DIR/Library/LaunchAgents/com.barkure.csu-dk.plist"
        if [ -f "$PLIST" ]; then
            launchctl unload "$PLIST" >/dev/null 2>&1 || true
            rm -f "$PLIST"
            printf '%s\n' "Removed launchd agent: $PLIST"
        fi
        ;;
    Linux)
        if command -v systemctl >/dev/null 2>&1; then
            systemctl --user disable --now csu-dk.timer >/dev/null 2>&1 || true
            rm -f "$HOME_DIR/.config/systemd/user/csu-dk.timer" \
                  "$HOME_DIR/.config/systemd/user/csu-dk.service"
            systemctl --user daemon-reload >/dev/null 2>&1 || true
            printf '%s\n' "Removed systemd user timer and service."
        fi
        ;;
esac

rm -f "$BIN_DIR/csu-dk" "$BIN_DIR/csu-dk-run"
rm -rf "$CONFIG_DIR" "$DATA_DIR" "$STATE_DIR"
printf '%s\n' "Uninstalled csu-dk."
