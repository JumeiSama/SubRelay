#!/bin/bash
# 在发布机上单独执行，开发者构建不需要持有签名私钥。每个正式 Release
# 只带自己的清单，latest 切换时清单与 DMG 同时生效，预发布不影响稳定版。
set -eu
cd "$(dirname "$0")/../.."
out=${1:?请提供构建输出目录}
notes=${2:?请提供纯文本更新说明文件}
version=$(cat backend/cmd/server/VERSION)
dmg="SubRelay-$version-macOS-arm64.dmg"
account=com.jumeisama.sub2api
tools="$(bash desktop/mac/sparkle.sh)/bin"
[[ "$("$tools/generate_keys" --account "$account" -p)" == "$(cat desktop/mac/sparkle.pub)" ]] || {
  echo "钥匙串中的更新签名密钥与应用公钥不匹配" >&2
  exit 1
}
(cd "$out" && shasum -a 256 -c "$dmg.sha256")
# 在空目录中读取镜像内的实际版本、架构和系统要求。避免复用之前打包的
# 同版本记录，或将发布机上其他文件意外纳入签名范围。
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp "$out/$dmg" "$stage/"
cp "$notes" "$stage/${dmg%.dmg}.txt"
"$tools/generate_appcast" --account "$account" --embed-release-notes \
  --download-url-prefix "https://github.com/JumeiSama/SubRelay/releases/download/subrelay-mac-$version/" "$stage"
bash desktop/mac/verify-update.sh "$stage"
cp "$stage/appcast.xml" "$out/appcast.xml"
