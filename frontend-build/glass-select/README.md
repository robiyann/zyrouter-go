# Zyrouter GlassSelect bridge

The unmodified source files were obtained from One More Think’s public [GlassSelect registry](https://liquidglass.onemorethink.dev/r/select.json). See the [component documentation](https://liquidglass.onemorethink.dev/docs/select) and [upstream repository](https://github.com/bilalgursen/liquid-glass). The source license is in `upstream/LICENSE`. Dependency licenses are in `licenses/`.

From this directory run `npm ci --ignore-scripts` and `npm run build` to update the browser bundle in `frontend/vendor`. Node is only needed to rebuild the bundle. The usual Go dashboard serves the checked-in bundle locally; it makes no runtime CDN request for the kit. The retained native select still supplies values and change events to Zyrouter. If the bundle fails to load, Zyrouter uses its existing dropdown.
