# Provider brand sources

These are the providers' own published marks, kept in their original colors.
`tools/generate_brand_icons.js` resamples them into the LVGL assets in
`main/assets/brand_icons.c`; nothing here is redrawn or recolored.

| Provider id | File | Origin |
| --- | --- | --- |
| `openai.codex` | `openai.codex.jpg` | ChatGPT app icon, OpenAI (App Store artwork) |
| `kimi.coding_plan` | `kimi.coding_plan.png` | Kimi web app icon `<https://www.kimi.com/pwa-512.png>` |
| `opencode.go` | `opencode.go.png` | OpenCode web app manifest icon `<https://opencode.ai/web-app-manifest-512x512.png>` |
| `xai.grok` | `xai.grok.jpg` | Grok app icon, X Corp. (App Store artwork) |
| `ollama.cloud` | `ollama.cloud.png` | Ollama site icon `<https://ollama.com/public/apple-touch-icon.png>` |
| `deepseek.api` | `deepseek.api.jpg` | DeepSeek app icon, Hangzhou DeepSeek (App Store artwork) |

## Regenerating

```
npm install --prefix /tmp/brand-icons sharp
NODE_PATH=/tmp/brand-icons/node_modules node tools/generate_brand_icons.js
```

Sharp is deliberately not a firmware dependency: it runs only when the artwork
changes, and the committed `.c`/`.h` are what the ESP-IDF build compiles.

## Licensing

These marks belong to their respective owners and are used here to identify the
subscription each card reports. The fallback sparkle is used for any provider
without an entry above, so adding a brand is a data change, not a code change.
