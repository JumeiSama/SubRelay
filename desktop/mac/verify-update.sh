#!/bin/bash
# 与发布机分离的验收检查。仅使用仓库中的公钥，CI 和普通用户不需要
# 钥匙串权限。先验证原始字节，再解析 XML，避免信任未经验证的下载地址。
set -eu
cd "$(dirname "$0")/../.."
out=${1:?请提供含 appcast.xml 和 DMG 的目录}
version=$(cat backend/cmd/server/VERSION)
build=$(sed -n 's/^build=\([0-9]*\)$/\1/p' desktop/mac/package.sh)
swift desktop/mac/verify-update.swift "$out" "$version" "$build"
