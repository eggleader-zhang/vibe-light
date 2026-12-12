#!/usr/bin/env node
/*
 * Convert the official provider artwork in tools/brand-sources/ into the
 * firmware's LVGL 9 image assets (main/assets/brand_icons.c/.h).
 *
 * Two fixed sizes are emitted per brand - one for the compact list row and one
 * for the focus view - so the UI never scales an image at draw time. Pixels are
 * LV_COLOR_FORMAT_ARGB8888 with the rounded-square corner alpha baked in: no
 * runtime decoder, no filesystem, no per-frame heap allocation.
 *
 * Requires sharp, installed outside the firmware build, e.g.:
 *   npm install --prefix /tmp/brand-icons sharp
 * then run:
 *   NODE_PATH=/tmp/brand-icons/node_modules node tools/generate_brand_icons.js
 *
 * Sources are the providers' own published marks (web app icons / store
 * artwork) kept in their original colors; see tools/brand-sources/SOURCES.md.
 */
const fs = require('fs');
const path = require('path');
const sharp = require('sharp');

const ROOT = path.resolve(__dirname, '..');
const SOURCE_DIR = path.join(ROOT, 'tools', 'brand-sources');
const OUTPUT_C = path.join(ROOT, 'main', 'assets', 'brand_icons.c');
const OUTPUT_H = path.join(ROOT, 'main', 'assets', 'brand_icons.h');

/* Kept in sync with AI_BRAND_ICON_LIST_SIZE / _DETAIL_SIZE in ui_shell.c. */
const SIZES = [
    { suffix: 'list', size: 38, radius: 9 },
    { suffix: 'detail', size: 82, radius: 19 },
];

/*
 * provider_id, asset symbol, and the source file. `backdrop` is composited
 * behind artwork published without an opaque square of its own; marks that are
 * already a finished app icon keep their official background untouched.
 */
const BRANDS = [
    { symbol: 'openai_codex', provider: 'openai.codex', source: 'openai.codex.jpg' },
    { symbol: 'kimi_coding_plan', provider: 'kimi.coding_plan', source: 'kimi.coding_plan.png' },
    { symbol: 'opencode_go', provider: 'opencode.go', source: 'opencode.go.png' },
    { symbol: 'xai_grok', provider: 'xai.grok', source: 'xai.grok.jpg' },
    {
        symbol: 'ollama_cloud',
        provider: 'ollama.cloud',
        source: 'ollama.cloud.png',
        backdrop: { r: 255, g: 255, b: 255, alpha: 1 },
        scale: 0.94,
    },
    { symbol: 'deepseek_api', provider: 'deepseek.api', source: 'deepseek.api.jpg' },
];

function roundedMaskSvg(size, radius) {
    return Buffer.from(
        `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}">` +
        `<rect x="0" y="0" width="${size}" height="${size}" rx="${radius}" ry="${radius}" fill="#ffffff"/>` +
        `</svg>`);
}

async function renderBadge(brand, size, radius) {
    const inset = Math.round(size * (1 - (brand.scale || 1)) / 2);
    const artSize = size - inset * 2;

    const art = await sharp(path.join(SOURCE_DIR, brand.source), { density: 384 })
        .resize(artSize, artSize, {
            fit: 'contain',
            background: { r: 0, g: 0, b: 0, alpha: 0 },
        })
        .png()
        .toBuffer();

    const squared = await sharp({
        create: {
            width: size,
            height: size,
            channels: 4,
            background: brand.backdrop || { r: 0, g: 0, b: 0, alpha: 0 },
        },
    })
        .composite([{ input: art, left: inset, top: inset }])
        .png()
        .toBuffer();

    return sharp(squared)
        .composite([{ input: roundedMaskSvg(size, radius), blend: 'dest-in' }])
        .ensureAlpha()
        .raw()
        .toBuffer();
}

/* LVGL ARGB8888 stores one pixel as B, G, R, A; sharp hands back RGBA. */
function toLvglArgb8888(rgba) {
    const out = Buffer.alloc(rgba.length);
    for (let i = 0; i < rgba.length; i += 4) {
        out[i + 0] = rgba[i + 2];
        out[i + 1] = rgba[i + 1];
        out[i + 2] = rgba[i + 0];
        out[i + 3] = rgba[i + 3];
    }
    return out;
}

function hexBytes(buffer, perLine = 16) {
    const lines = [];
    for (let i = 0; i < buffer.length; i += perLine) {
        const chunk = [];
        for (let j = i; j < Math.min(i + perLine, buffer.length); j++) {
            chunk.push(`0x${buffer[j].toString(16).padStart(2, '0')}`);
        }
        lines.push('    ' + chunk.join(', ') + ',');
    }
    return lines.join('\n');
}

(async () => {
    fs.mkdirSync(path.dirname(OUTPUT_C), { recursive: true });

    const maps = [];
    const descriptors = [];
    let totalBytes = 0;

    for (const brand of BRANDS) {
        for (const { suffix, size, radius } of SIZES) {
            for (const required of ['source']) {
                if (!fs.existsSync(path.join(SOURCE_DIR, brand[required]))) {
                    throw new Error(`missing brand ${required}: ${brand[required]}`);
                }
            }

            const pixels = toLvglArgb8888(await renderBadge(brand, size, radius));
            if (pixels.length !== size * size * 4) {
                throw new Error(`${brand.symbol}: unexpected payload ${pixels.length}`);
            }
            totalBytes += pixels.length;

            const mapName = `brand_${brand.symbol}_${suffix}_map`;
            maps.push(
                `/* ${brand.provider} - ${brand.source}, ${size}x${size}, official colors. */\n` +
                `static const uint8_t ${mapName}[] = {\n` + hexBytes(pixels) + '\n};\n');

            descriptors.push(
                `const lv_image_dsc_t brand_icon_${brand.symbol}_${suffix} = {\n` +
                `    .header.cf = LV_COLOR_FORMAT_ARGB8888,\n` +
                `    .header.w = ${size},\n` +
                `    .header.h = ${size},\n` +
                `    .header.stride = ${size * 4},\n` +
                `    .data_size = sizeof(${mapName}),\n` +
                `    .data = ${mapName},\n};\n`);
        }
    }

    const banner =
        `/*\n * 由 tools/generate_brand_icons.js 自动生成。\n` +
        ` * ${BRANDS.length} 家供应商各有 ${SIZES.length} 种尺寸，` +
        `ARGB8888 像素数据共 ${totalBytes} 字节。\n */\n\n` +
        `#include "brand_icons.h"\n\n`;

    fs.writeFileSync(OUTPUT_C, banner + maps.join('\n') + '\n' + descriptors.join('\n'));

    const header = [
        '#pragma once',
        '',
        '#include "lvgl.h"',
        '',
        '/* Official provider marks in their original colors, stored in flash. */',
        ...BRANDS.flatMap((b) => SIZES.map(
            (s) => `extern const lv_image_dsc_t brand_icon_${b.symbol}_${s.suffix};`)),
        '',
    ].join('\n');
    fs.writeFileSync(OUTPUT_H, header);

    console.log(`wrote ${path.relative(ROOT, OUTPUT_C)} (${totalBytes} bytes of pixel data)`);
    console.log(`wrote ${path.relative(ROOT, OUTPUT_H)}`);
})().catch((error) => {
    console.error(error.message);
    process.exit(1);
});
