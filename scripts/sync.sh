#!/bin/sh

set -eu

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

if [ -f "$REPO_ROOT/.env" ]; then
    # shellcheck disable=SC1091
    set -a
    . "$REPO_ROOT/.env"
    set +a
fi

HOST="${CSUDK_SSH_HOST:-e2-micro-usw1}"
REMOTE_ROOT="${CSUDK_REMOTE_ROOT:-/var/www/html/csudk}"

BITIFUL_BUCKET="${BITIFUL_BUCKET:-barkure-assets}"
BITIFUL_ENDPOINT="${BITIFUL_ENDPOINT:-https://s3.bitiful.net}"
BITIFUL_REGION="${BITIFUL_REGION:-cn-east-1}"
BITIFUL_PREFIX="${BITIFUL_PREFIX:-csu-dk}"

TARGETS="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/386"

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    else
        shasum -a 256 "$1" | awk '{print $1}'
    fi
}

sync_scripts() {
    ssh "$HOST" "mkdir -p '$REMOTE_ROOT/sh' '$REMOTE_ROOT/pwsh/common'"

    tar_path="$(mktemp "${TMPDIR:-/tmp}/csudk-sync.XXXXXX.tar")"
    # shellcheck disable=SC2064
    trap "rm -f '$tar_path'" EXIT

    (
        cd "$REPO_ROOT"
        tar -cf "$tar_path" \
            sh/install.sh \
            sh/uninstall.sh \
            pwsh/install.ps1 \
            pwsh/uninstall.ps1 \
            pwsh/common/install-main.ps1
    )

    printf '%s\n' "put $HOST:$REMOTE_ROOT/ <- $tar_path"
    scp -q "$tar_path" "$HOST:/tmp/csudk-sync.tar"
    ssh "$HOST" "tar -xf /tmp/csudk-sync.tar -C '$REMOTE_ROOT' && rm -f /tmp/csudk-sync.tar && find '$REMOTE_ROOT' -type f -exec chmod 644 {} +"
    rm -f "$tar_path"
    trap - EXIT

    printf '%s\n' "Synced scripts to https://ssuu.us/csudk/ ($HOST:$REMOTE_ROOT/)"
}

build_and_sync_binaries() {
    if [ -z "${BITIFUL_ACCESS_KEY_ID:-}" ] || [ -z "${BITIFUL_SECRET_ACCESS_KEY:-}" ]; then
        printf '%s\n' "Skip binaries upload: set BITIFUL_ACCESS_KEY_ID and BITIFUL_SECRET_ACCESS_KEY to upload."
        return 0
    fi

    dist_dir="$(mktemp -d "${TMPDIR:-/tmp}/csudk-dist.XXXXXX")"
    # shellcheck disable=SC2064
    trap "rm -rf '$dist_dir'" EXIT

    for target in $TARGETS; do
        goos="${target%/*}"
        goarch="${target#*/}"
        ext=""
        [ "$goos" = "windows" ] && ext=".exe"
        name="csu-dk-${goos}-${goarch}${ext}"
        printf '%s\n' "build $name"
        (
            cd "$REPO_ROOT"
            CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
                go build -trimpath -ldflags="-s -w -buildid=" -o "$dist_dir/$name" ./cmd/csu-dk
        )
    done

    py_cmd="python3"
    if command -v uv >/dev/null 2>&1; then
        py_cmd="uv run --with boto3 python"
    fi

    BITIFUL_BUCKET="$BITIFUL_BUCKET" \
    BITIFUL_ENDPOINT="$BITIFUL_ENDPOINT" \
    BITIFUL_REGION="$BITIFUL_REGION" \
    BITIFUL_PREFIX="$BITIFUL_PREFIX" \
    DIST_DIR="$dist_dir" \
    $py_cmd - <<'PY'
import os
import boto3
from botocore.client import Config

dist_dir = os.environ["DIST_DIR"]
bucket = os.environ["BITIFUL_BUCKET"]
endpoint = os.environ["BITIFUL_ENDPOINT"]
region = os.environ["BITIFUL_REGION"]
prefix = os.environ["BITIFUL_PREFIX"].strip("/")

client = boto3.client(
    "s3",
    aws_access_key_id=os.environ["BITIFUL_ACCESS_KEY_ID"],
    aws_secret_access_key=os.environ["BITIFUL_SECRET_ACCESS_KEY"],
    endpoint_url=endpoint,
    region_name=region,
    config=Config(s3={"addressing_style": "virtual"}),
)

for name in sorted(os.listdir(dist_dir)):
    path = os.path.join(dist_dir, name)
    if not os.path.isfile(path):
        continue
    key = f"{prefix}/{name}"
    ctype = "text/plain; charset=utf-8" if name == "SHA256SUMS" else "application/octet-stream"
    print(f"put s3://{bucket}/{key} <- {path}")
    client.upload_file(path, bucket, key, ExtraArgs={"ContentType": ctype})

print(f"Synced binaries to https://dl.barkure.cn/{prefix}/")
PY

    rm -rf "$dist_dir"
    trap - EXIT
}

sync_scripts
build_and_sync_binaries
