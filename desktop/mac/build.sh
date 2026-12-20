#!/bin/bash
# 从同一份源码构建窗口、控制台与 API，避免误打包以前留下的完整版 Web 资源。
set -eu
cd "$(dirname "$0")/../.."
mkdir -p work/trial
(cd frontend && node_modules/.bin/vite build --config vite.config.ts --mode desktop)
npm --prefix glass run build -- desktop
cp desktop/mac/SubRelay.svg backend/internal/web/dist/subrelay.svg
(cd backend && CGO_ENABLED=0 go build -trimpath -tags=embed -ldflags="-s -w" -o ../work/trial/sub2api ./cmd/server)
bash desktop/mac/package.sh
