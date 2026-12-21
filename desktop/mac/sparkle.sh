#!/bin/bash
# 构建和发布共用同一份框架与签名工具。固定官方发行包摘要，避免在构建时
# 动态跟随最新版本或执行未经校验的下载。重复构建允许使用离线缓存。
set -eu
version=2.11.0
archive="Sparkle-$version.tar.xz"
sha=34940e60a4f8a0b1c3bcbb8a6ecc15a0708b55d0b667e9a3bfc732df354bb89e
dir="$PWD/work/sparkle-$version"
mkdir -p "$dir"
cd "$dir"
if [[ ! -f "$archive" ]]; then
  curl --fail --location --retry 3 --proto '=https' \
    "https://github.com/sparkle-project/Sparkle/releases/download/$version/$archive" -o "$archive.part"
  mv "$archive.part" "$archive"
fi
echo "$sha  $archive" | shasum -a 256 -c - >&2
tar -xf "$archive"
printf '%s\n' "$dir"
