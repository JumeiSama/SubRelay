# SubRelay 共享控件

Mac 窗口和静态官网用同一套按钮、开关和分段选择器。Vue 管理账号与请求状态，官网使用内存中的示例数据。React 19 只负责控件内部的事件、动画和绘制。Tailwind CSS 4 的工具类限定在 `.relay-glass` 内，以便与控制台原有样式共存。

## 构建

在仓库根目录执行以下命令，生成包含官网内容、控件和开源许可的 `glass/dist/`。

```sh
npm --prefix glass ci
npm --prefix glass run check
npm --prefix glass run build
python3 -m http.server 8088 --bind 127.0.0.1 --directory glass/dist
```

网站部署时把生成目录的内容发布到 Pages 根目录，保留原有的 `CNAME` 和 `.nojekyll`。下载地址、页面版本和结构化数据位于 `website/index.html`。

桌面应用按 [Mac 构建说明](../desktop/mac/README.md) 准备依赖。构建脚本在 Vite 完成后执行 `npm --prefix glass run build -- desktop`，输出到 `backend/internal/web/dist`，再编译本机服务。普通服务器构建无需加载此包。

## 维护

- `src/components/liquid-glass/` 取自 [Liquid Glass UI](https://github.com/bilalgursen/liquid-glass)，保留 MIT 许可。用官方注册表的 [button](https://liquidglass.onemorethink.dev/r/button.json)、[switch](https://liquidglass.onemorethink.dev/r/switch.json) 和 [tabs](https://liquidglass.onemorethink.dev/r/tabs.json) 文件原样安装。升级时应一起更新共享引擎和匹配的 UI SDK 依赖。
- `src/controls.tsx` 管理控件组合。每个宿主只调用一次 `mount`，再用 `update` 传入状态，避免交互中途丢失焦点。卸载时调用 `dispose`。Vue 接入层在 `frontend/src/components/common/RelayControl.vue`。
- 官网使用的模型图标来自应用已有的 LobeHub Icons，许可见 `website/icons-LICENSE.txt`。页面上的折线仅用于交互演示。
