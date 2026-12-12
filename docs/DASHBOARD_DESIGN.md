# Zyrouter dashboard design reference

Use [One More Think’s Liquid Glass UI](https://liquidglass.onemorethink.dev/) as the preferred visual reference for Zyrouter: translucent material, a clear edge, restrained motion, readable system typography, and related light and dark palettes. In light mode, start from the shared cool-tinted palette rather than pure white surfaces.

Zyrouter’s dashboard is native HTML, CSS, and JavaScript served by Go. Use the kit’s components where their behavior is a good fit. Mount React-only controls as narrow, lazy-loaded islands in the existing frontend rather than migrating the dashboard. Preserve keyboard access, focus styling, labels, and status colors.

- **Card:** share the glass surface on standalone cards. Use a lighter bevel and no extra backdrop filter on nested tiles. Keep data rows and form controls readable.
- **Button and Action Button:** use quiet glass for secondary actions and a tinted primary action. Keep destructive actions distinct.
- **Tabs and Button Group:** group related choices in a single track. Give the selected item a visible tinted fill without making unselected items look disabled.
- **Select and Search:** the Usage Ledger Window and Console Provider filters use the official GlassSelect from `frontend-build/glass-select/`. Give the trigger and input the same material and height in a shared filter row. Keep the menu readable over busy content.
- **Dialog and Toast:** use the same edge treatment with more opaque backing so the message stays legible.

Use a static frosted fallback on smaller screens; stop the ambient motion when reduced motion is requested and use solid surfaces when reduced transparency is requested. Keep the full Geo canvas and its controls visible without adding height to its compact toolbar. Validate new styles in the local demo before pushing or deploying.
