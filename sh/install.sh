#!/bin/sh

set -eu

BASE_URL="${CSUDK_BASE_URL:-https://ssuu.us/csudk}"
DL_BASE="${CSUDK_DL_BASE:-https://dl.barkure.cn/csu-dk}"
HOME_DIR="${HOME:?HOME is not set}"

BIN_DIR="$HOME_DIR/.local/bin"
CONFIG_DIR="$HOME_DIR/.config/csu-dk"
DATA_DIR="$HOME_DIR/.local/share/csu-dk"
BIN_DST="$BIN_DIR/csu-dk"
RUNNER_DST="$BIN_DIR/csu-dk-run"
CONFIG_DST="$CONFIG_DIR/config.conf"
LOG_FILE="$DATA_DIR/csu-dk.log"

PROMPT_INPUT="/dev/stdin"
if [ ! -t 0 ] && [ -r /dev/tty ]; then
    PROMPT_INPUT="/dev/tty"
fi

if ! command -v curl >/dev/null 2>&1; then
    printf '%s\n' "curl not found." >&2
    exit 1
fi

detect_os() {
    case "$(uname -s)" in
        Darwin) printf '%s' "darwin" ;;
        Linux)  printf '%s' "linux" ;;
        *)
            printf '%s\n' "Unsupported OS: $(uname -s)" >&2
            exit 1
            ;;
    esac
}

detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64)   printf '%s' "amd64" ;;
        arm64|aarch64)  printf '%s' "arm64" ;;
        *)
            printf '%s\n' "Unsupported architecture: $(uname -m)" >&2
            exit 1
            ;;
    esac
}

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print $1}'
    else
        printf '%s\n' "Neither sha256sum nor shasum found." >&2
        exit 1
    fi
}

shell_quote() {
    printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"
}

USERNAME=""
PASSWORD=""
RUN_TIME="20:05"

if [ -f "$CONFIG_DST" ]; then
    # shellcheck disable=SC1090
    . "$CONFIG_DST" || true
fi

prompt_value() {
    prompt="$1"
    default_val="$2"
    if [ -n "$default_val" ]; then
        printf '%s [%s]: ' "$prompt" "$default_val" >&2
    else
        printf '%s: ' "$prompt" >&2
    fi
    IFS= read -r val < "$PROMPT_INPUT" || true
    if [ -z "$val" ]; then
        printf '%s' "$default_val"
    else
        printf '%s' "$val"
    fi
}

prompt_password() {
    default_val="$1"
    if [ -n "$default_val" ]; then
        printf '%s' "密码（留空保持不变）: " >&2
    else
        printf '%s' "密码: " >&2
    fi
    IFS= read -r val < "$PROMPT_INPUT" || true
    if [ -z "$val" ]; then
        printf '%s' "$default_val"
    else
        printf '%s' "$val"
    fi
}

validate_time() {
    case "$1" in
        [01][0-9]:[0-5][0-9]|2[0-3]:[0-5][0-9]) return 0 ;;
        *) return 1 ;;
    esac
}

collect_config() {
    while :; do
        USERNAME="$(prompt_value "学号" "$USERNAME")"
        [ -n "$USERNAME" ] && break
        printf '%s\n' "学号不能为空。" >&2
    done

    while :; do
        PASSWORD="$(prompt_password "$PASSWORD")"
        [ -n "$PASSWORD" ] && break
        printf '%s\n' "密码不能为空。" >&2
    done

    while :; do
        RUN_TIME="$(prompt_value "每日打卡时间 (HH:MM)" "$RUN_TIME")"
        if validate_time "$RUN_TIME"; then
            break
        fi
        printf '%s\n' "时间格式无效，请输入 24 小时制 HH:MM（例如 20:05）。" >&2
        RUN_TIME="20:05"
    done
}

install_binary() {
    os="$1"
    arch="$2"
    asset="csu-dk-${os}-${arch}"
    tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/csu-dk-install.XXXXXX")"
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp_dir'" EXIT

    printf '%s\n' "Downloading $asset..."
    curl -fsSL "$DL_BASE/$asset" -o "$tmp_dir/$asset"

    mkdir -p "$BIN_DIR" "$CONFIG_DIR" "$DATA_DIR"
    chmod 700 "$CONFIG_DIR"
    mv "$tmp_dir/$asset" "$BIN_DST"
    chmod 755 "$BIN_DST"

    rm -rf "$tmp_dir"
    trap - EXIT
}

write_config_and_runner() {
    umask 077
    cat > "$CONFIG_DST" <<EOF
USERNAME=$(shell_quote "$USERNAME")
PASSWORD=$(shell_quote "$PASSWORD")
RUN_TIME=$(shell_quote "$RUN_TIME")
EOF
    chmod 600 "$CONFIG_DST"

    umask 022
    cat > "$RUNNER_DST" <<'EOF'
#!/bin/sh
set -u
HOME_DIR="${HOME:?HOME is not set}"
CONFIG_FILE="$HOME_DIR/.config/csu-dk/config.conf"
LOG_FILE="$HOME_DIR/.local/share/csu-dk/csu-dk.log"
BIN_PATH="$HOME_DIR/.local/bin/csu-dk"

if [ ! -f "$CONFIG_FILE" ]; then
    printf '%s\n' "Config not found: $CONFIG_FILE" >&2
    exit 1
fi
# shellcheck disable=SC1090
. "$CONFIG_FILE"

mkdir -p "$(dirname "$LOG_FILE")"
printf '=== %s ===\n' "$(date '+%Y-%m-%d %H:%M:%S')" >> "$LOG_FILE"
"$BIN_PATH" -u "$USERNAME" -p "$PASSWORD" "$@" >> "$LOG_FILE" 2>&1
EOF
    chmod 755 "$RUNNER_DST"
}

calc_retry_time() {
    hour="$(printf '%s' "$1" | cut -d: -f1)"
    min="$(printf '%s' "$1" | cut -d: -f2)"
    h=$((${hour#0}))
    m=$((${min#0} + 30))
    if [ "$m" -ge 60 ]; then
        m=$((m - 60))
        h=$(((h + 1) % 24))
    fi
    printf '%02d:%02d' "$h" "$m"
}

install_macos() {
    h1_raw="$(printf '%s' "$RUN_TIME" | cut -d: -f1)"
    m1_raw="$(printf '%s' "$RUN_TIME" | cut -d: -f2)"
    h1=$((${h1_raw#0}))
    m1=$((${m1_raw#0}))
    retry="$(calc_retry_time "$RUN_TIME")"
    h2_raw="$(printf '%s' "$retry" | cut -d: -f1)"
    m2_raw="$(printf '%s' "$retry" | cut -d: -f2)"
    h2=$((${h2_raw#0}))
    m2=$((${m2_raw#0}))

    LAUNCH_AGENTS_DIR="$HOME_DIR/Library/LaunchAgents"
    PLIST_DST="$LAUNCH_AGENTS_DIR/com.barkure.csu-dk.plist"
    mkdir -p "$LAUNCH_AGENTS_DIR"

    cat > "$PLIST_DST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>com.barkure.csu-dk</string>

    <key>ProgramArguments</key>
    <array>
        <string>$RUNNER_DST</string>
    </array>

    <key>StartCalendarInterval</key>
    <array>
        <dict>
            <key>Hour</key>
            <integer>$h1</integer>
            <key>Minute</key>
            <integer>$m1</integer>
        </dict>
        <dict>
            <key>Hour</key>
            <integer>$h2</integer>
            <key>Minute</key>
            <integer>$m2</integer>
        </dict>
    </array>

    <key>StandardOutPath</key>
    <string>$LOG_FILE</string>

    <key>StandardErrorPath</key>
    <string>$LOG_FILE</string>
</dict>
</plist>
EOF

    launchctl unload "$PLIST_DST" >/dev/null 2>&1 || true
    launchctl load "$PLIST_DST"
    printf '%s\n' "Installed launchd agent: $PLIST_DST (daily at $RUN_TIME and $retry)"
}

install_linux() {
    retry="$(calc_retry_time "$RUN_TIME")"
    SYSTEMD_DIR="$HOME_DIR/.config/systemd/user"
    SERVICE_DST="$SYSTEMD_DIR/csu-dk.service"
    TIMER_DST="$SYSTEMD_DIR/csu-dk.timer"
    mkdir -p "$SYSTEMD_DIR"

    cat > "$SERVICE_DST" <<EOF
[Unit]
Description=csu-dk scheduled run
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=%h/.local/bin/csu-dk-run
EOF

    cat > "$TIMER_DST" <<EOF
[Unit]
Description=csu-dk daily timer

[Timer]
OnCalendar=*-*-* $RUN_TIME:00
OnCalendar=*-*-* $retry:00
Persistent=true

[Install]
WantedBy=timers.target
EOF

    systemctl --user daemon-reload
    systemctl --user enable --now csu-dk.timer
    printf '%s\n' "Installed systemd timer: $TIMER_DST (daily at $RUN_TIME and $retry)"
}

OS="$(detect_os)"
ARCH="$(detect_arch)"

collect_config
install_binary "$OS" "$ARCH"
write_config_and_runner

case "$OS" in
    darwin) install_macos ;;
    linux)  install_linux ;;
esac

printf '%s\n' "Verifying credentials..."
rc=0
"$BIN_DST" -u "$USERNAME" -p "$PASSWORD" --status || rc=$?
if [ "$rc" -eq 0 ] || [ "$rc" -eq 2 ]; then
    printf '%s\n' "账号验证成功！安装完成，将于每日 $RUN_TIME 自动打卡。"
else
    printf '%s\n' "账号验证失败（退出码 $rc），请检查学号密码或网络后重新执行安装命令。" >&2
fi

printf '%s\n' "Installed binary: $BIN_DST"
printf '%s\n' "Installed config: $CONFIG_DST"
printf '%s\n' "Log file: $LOG_FILE"
